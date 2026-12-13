package main

import (
	"fmt"
	"os"
	"strconv"
)

// Charge live placements once per pool. Backups and retained history are separate.
func usage(files []FileRecord, pool, excludedKey string) (int64, int64) {
	var logical, physical int64
	seen := map[string]bool{}
	for _, file := range files {
		if file.Key == excludedKey || (pool != "" && file.PoolID != pool) {
			continue
		}
		logical += file.OriginalSize
		policy, err := GetProtectionPolicy(file.Policy)
		if err != nil {
			policy = DefaultProtectionPolicy()
		}
		for _, shard := range file.Shards {
			placement := shard.NodeID + ":" + shard.CID
			if seen[placement] {
				continue
			}
			seen[placement] = true
			size := shard.StripeBytes
			if size == 0 {
				size = file.OriginalSize
			}
			physical += (size+int64(policy.DataShards)-1)/int64(policy.DataShards) + 28
		}
	}
	return logical, physical
}

func (pm *PoolManager) refresh() error {
	files, err := pm.meta.GetAll()
	if err != nil {
		return err
	}
	pm.mu.Lock()
	defer pm.mu.Unlock()
	for _, pool := range pm.pools {
		pool.AllocatedCapacity, pool.ConsumedCapacity = usage(files, pool.ID, "")
		pool.AvailableCapacity = max(0, pool.PhysicalCapacity-pool.ConsumedCapacity)
	}
	return nil
}

func (pm *PoolManager) admitObject(key, cid, poolID, tier string, size int64, policy ProtectionPolicy) error {
	pool, err := pm.GetPool(poolID)
	if err != nil {
		return err
	}
	files, err := pm.meta.GetAll()
	if err != nil {
		return err
	}
	pool.AllocatedCapacity, pool.ConsumedCapacity = usage(files, poolID, key)
	needed := protectedBytes(policy, size)
	if existing, err := pm.meta.GetByCID(cid); err == nil && existing != nil && existing.Key != key && existing.Policy == policy.Name && existing.PoolID == poolID && existing.Tier == tier {
		needed = 0
	}
	if err := checkCapacity(pool, size, needed); err != nil {
		return err
	}
	if pool.ProvisioningMode == ProvisioningThick && os.Getenv("DFS_RESERVATION_DIR") != "" {
		return reserveSpace(os.Getenv("DFS_RESERVATION_DIR"), pool.ID, pool.PhysicalCapacity-pool.ConsumedCapacity-needed)
	}
	return nil
}

func (pm *PoolManager) deleteEmpty(id string) error {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	if id == "default" || pm.pools[id] == nil {
		return fmt.Errorf("unknown or protected pool")
	}
	var count int
	err := pm.meta.db.QueryRow(`SELECT
 (SELECT count(*) FROM files WHERE pool_id=? AND deleted=0)+
 (SELECT count(*) FROM object_versions WHERE pool_id=?)+
 (SELECT count(*) FROM snapshots,json_each(manifest_json) AS item WHERE json_extract(item.value,'$.poolId')=?)`, id, id, id).Scan(&count)
	if err != nil {
		return err
	}
	if count != 0 {
		return fmt.Errorf("pool is still referenced")
	}
	if _, err := pm.meta.db.Exec("DELETE FROM storage_pools WHERE id=?", id); err != nil {
		return err
	}
	thick := pm.pools[id].ProvisioningMode == ProvisioningThick
	delete(pm.pools, id)
	if dir := os.Getenv("DFS_RESERVATION_DIR"); dir != "" && thick {
		return reserveSpace(dir, id, 0)
	}
	return nil
}

func (pm *PoolManager) reservePool(pool StoragePool) error {
	dir := os.Getenv("DFS_RESERVATION_DIR")
	if dir == "" {
		return fmt.Errorf("set DFS_RESERVATION_DIR on the shared Linux storage gateway to create thick pools")
	}
	remaining, err := strconv.ParseInt(getEnv("DFS_RESERVATION_LIMIT", "134217728"), 10, 64)
	if err != nil || remaining < 1 {
		return fmt.Errorf("invalid reservation limit")
	}
	for _, p := range pm.pools {
		if p.ProvisioningMode == ProvisioningThick {
			remaining -= p.PhysicalCapacity
		}
	}
	if pool.PhysicalCapacity > remaining {
		return fmt.Errorf("shared thick pool budget exceeded, %d bytes remain", max(0, remaining))
	}
	return reserveSpace(dir, pool.ID, pool.PhysicalCapacity)
}

// Called under the gateway operation lock, including after rejected or aborted writes.
func (pm *PoolManager) reconcileReservations() error {
	dir := os.Getenv("DFS_RESERVATION_DIR")
	if dir == "" {
		return nil
	}
	pools := pm.ListPools()
	var files []FileRecord
	for _, p := range pools {
		if p.ProvisioningMode != ProvisioningThick {
			continue
		}
		if files == nil {
			var err error
			files, err = pm.meta.GetAll()
			if err != nil {
				return err
			}
		}
		_, used := usage(files, p.ID, "")
		if err := reserveSpace(dir, p.ID, max(0, p.PhysicalCapacity-used)); err != nil {
			return err
		}
	}
	return nil
}
