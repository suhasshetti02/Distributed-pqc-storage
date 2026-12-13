package main

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
)

type ProvisioningMode string

const (
	ProvisioningThin  ProvisioningMode = "thin"
	ProvisioningThick ProvisioningMode = "thick"
)

type StoragePool struct {
	ID                string           `json:"id"`
	Name              string           `json:"name"`
	LogicalCapacity   int64            `json:"logicalCapacity"`   // Max virtual provisionable capacity
	PhysicalCapacity  int64            `json:"physicalCapacity"`  // Total raw physical capacity backing pool
	AllocatedCapacity int64            `json:"allocatedCapacity"` // Total logically reserved/allocated capacity
	ConsumedCapacity  int64            `json:"consumedCapacity"`  // Actual physical storage consumed by written shards
	AvailableCapacity int64            `json:"availableCapacity"` // Remaining usable physical capacity
	ProtectionPolicy  string           `json:"protectionPolicy"`  // e.g. "rs-3-2"
	ProvisioningMode  ProvisioningMode `json:"provisioningMode"`  // "thin" | "thick"
	Tier              string           `json:"tier"`              // "hot", "warm", "cold"
	Quota             int64            `json:"quota"`             // Hard tenant quota in bytes (0 = unlimited up to capacity)
	OvercommitRatio   float64          `json:"overcommitRatio"`   // Max logical/physical ratio for thin provisioning (e.g. 2.0)
	CreatedAt         time.Time        `json:"createdAt"`
	UpdatedAt         time.Time        `json:"updatedAt"`
}

type PoolManager struct {
	mu    sync.RWMutex
	meta  *MetadataStore
	pools map[string]*StoragePool
}

func NewPoolManager(meta *MetadataStore) (*PoolManager, error) {
	pm := &PoolManager{
		meta:  meta,
		pools: make(map[string]*StoragePool),
	}

	// Load existing pools from DB or initialize default pool
	if err := pm.initDefaultPools(); err != nil {
		return nil, err
	}

	return pm, nil
}

func (pm *PoolManager) initDefaultPools() error {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	loaded, err := pm.meta.ListPools()
	if err != nil {
		return err
	}

	if len(loaded) == 0 {
		// Initialize standard default storage pool (100 GB logical, 50 GB physical, RS 3+2)
		now := time.Now().UTC()
		defaultPool := &StoragePool{
			ID:                "default",
			Name:              "Default Hybrid Pool",
			LogicalCapacity:   100 * 1024 * 1024 * 1024,
			PhysicalCapacity:  50 * 1024 * 1024 * 1024,
			AllocatedCapacity: 0,
			ConsumedCapacity:  0,
			AvailableCapacity: 50 * 1024 * 1024 * 1024,
			ProtectionPolicy:  "rs-3-2",
			ProvisioningMode:  ProvisioningThin,
			Tier:              "hot",
			Quota:             50 * 1024 * 1024 * 1024,
			OvercommitRatio:   2.0,
			CreatedAt:         now,
			UpdatedAt:         now,
		}
		if err := pm.meta.SavePool(defaultPool); err != nil {
			return err
		}
		pm.pools[defaultPool.ID] = defaultPool
	} else {
		for _, p := range loaded {
			poolCopy := p
			pm.pools[p.ID] = &poolCopy
		}
	}

	return nil
}

func (pm *PoolManager) GetPool(id string) (*StoragePool, error) {
	pm.mu.RLock()
	defer pm.mu.RUnlock()

	p, ok := pm.pools[id]
	if !ok {
		return nil, fmt.Errorf("storage pool %q not found", id)
	}
	cp := *p
	return &cp, nil
}

func (pm *PoolManager) ListPools() []*StoragePool {
	pm.mu.RLock()
	defer pm.mu.RUnlock()

	list := make([]*StoragePool, 0, len(pm.pools))
	for _, p := range pm.pools {
		cp := *p
		list = append(list, &cp)
	}
	return list
}

func (pm *PoolManager) CreatePool(p StoragePool) error {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	if p.ID == "" {
		return errors.New("pool ID cannot be empty")
	}
	if _, exists := pm.pools[p.ID]; exists {
		return fmt.Errorf("pool %q already exists", p.ID)
	}

	if p.PhysicalCapacity <= 0 {
		return errors.New("physical capacity must be greater than 0")
	}
	if p.LogicalCapacity <= 0 {
		p.LogicalCapacity = p.PhysicalCapacity
	}
	if p.OvercommitRatio <= 0 {
		p.OvercommitRatio = 1.5
	}
	if p.ProvisioningMode == "" {
		p.ProvisioningMode = ProvisioningThin
	}
	if p.ProtectionPolicy == "" {
		p.ProtectionPolicy = "rs-3-2"
	}
	if p.Tier == "" {
		p.Tier = "hot"
	}

	if p.ProvisioningMode != ProvisioningThin && p.ProvisioningMode != ProvisioningThick {
		return errors.New("invalid provisioning mode")
	}
	if _, err := GetProtectionPolicy(p.ProtectionPolicy); err != nil {
		return err
	}
	if p.Quota < 0 || p.OvercommitRatio < 1 {
		return errors.New("invalid quota or overcommit ratio")
	}
	p.ConsumedCapacity = 0
	p.AllocatedCapacity = 0
	p.AvailableCapacity = p.PhysicalCapacity
	now := time.Now().UTC()
	p.CreatedAt = now
	p.UpdatedAt = now

	if p.ProvisioningMode == ProvisioningThick {
		p.OvercommitRatio = 1
		p.LogicalCapacity = min(p.PhysicalCapacity, p.LogicalCapacity)
		if err := pm.reservePool(p); err != nil {
			return err
		}
	}
	if err := pm.meta.SavePool(&p); err != nil {
		if p.ProvisioningMode == ProvisioningThick {
			_ = reserveSpace(os.Getenv("DFS_RESERVATION_DIR"), p.ID, 0)
		}
		return err
	}

	pm.pools[p.ID] = &p
	return nil
}

// AdmitWrite verifies that the pool has sufficient capacity and quota before accepting an upload.
func (pm *PoolManager) AdmitWrite(poolID string, dataBytes int64, policy ProtectionPolicy) error {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	p, ok := pm.pools[poolID]
	if !ok {
		return fmt.Errorf("storage pool %q not found", poolID)
	}

	return checkCapacity(p, dataBytes, protectedBytes(policy, dataBytes))
}
func checkCapacity(p *StoragePool, dataBytes, physicalNeeded int64) error {
	if p.AllocatedCapacity+dataBytes > p.LogicalCapacity {
		return errors.New("logical capacity exceeded")
	}

	// Quota check
	if p.Quota > 0 && (p.ConsumedCapacity+physicalNeeded > p.Quota) {
		return fmt.Errorf("storage quota exceeded: upload requires %d bytes physical, but pool quota has only %d bytes remaining",
			physicalNeeded, p.Quota-p.ConsumedCapacity)
	}

	// Thin provisioning check (physical capacity + overcommit limit)
	if p.ProvisioningMode == ProvisioningThin {
		maxLogicalAllowed := int64(float64(p.PhysicalCapacity) * p.OvercommitRatio)
		if p.AllocatedCapacity+dataBytes > maxLogicalAllowed {
			return fmt.Errorf("overcommitment safeguard triggered: allocated capacity %d exceeds max allowed thin capacity %d",
				p.AllocatedCapacity+dataBytes, maxLogicalAllowed)
		}
		if p.ConsumedCapacity+physicalNeeded > p.PhysicalCapacity {
			return fmt.Errorf("insufficient physical capacity: need %d bytes, available %d bytes",
				physicalNeeded, p.PhysicalCapacity-p.ConsumedCapacity)
		}
	} else {
		// Thick provisioning check (must have strict unreserved physical capacity)
		if p.ConsumedCapacity+physicalNeeded > p.PhysicalCapacity {
			return fmt.Errorf("insufficient thick reservation capacity: pool physical limit %d exceeded", p.PhysicalCapacity)
		}
	}

	return nil
}

// RecordWriteCommit updates pool consumed and allocated metrics after a successful write.
func (pm *PoolManager) RecordWriteCommit(poolID string, logicalBytes, physicalBytes int64) {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	p, ok := pm.pools[poolID]
	if !ok {
		return
	}

	p.AllocatedCapacity += logicalBytes
	p.ConsumedCapacity += physicalBytes
	p.AvailableCapacity = p.PhysicalCapacity - p.ConsumedCapacity
	if p.AvailableCapacity < 0 {
		p.AvailableCapacity = 0
	}
	p.UpdatedAt = time.Now().UTC()

	_ = pm.meta.SavePool(p)
}

// RecordDeleteRelease releases allocated and consumed space from a pool.
func (pm *PoolManager) RecordDeleteRelease(poolID string, logicalBytes, physicalBytes int64) {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	p, ok := pm.pools[poolID]
	if !ok {
		return
	}

	p.AllocatedCapacity -= logicalBytes
	if p.AllocatedCapacity < 0 {
		p.AllocatedCapacity = 0
	}
	p.ConsumedCapacity -= physicalBytes
	if p.ConsumedCapacity < 0 {
		p.ConsumedCapacity = 0
	}
	p.AvailableCapacity = p.PhysicalCapacity - p.ConsumedCapacity
	p.UpdatedAt = time.Now().UTC()

	_ = pm.meta.SavePool(p)
}

func protectedBytes(policy ProtectionPolicy, size int64) int64 {
	if policy.DataShards < 1 {
		return 0
	}
	if size < 0 || size > 1<<50 {
		return 1 << 62
	}
	full := size / DefaultChunkSize
	width := int64(policy.DataShards)
	total := full * ((DefaultChunkSize+width-1)/width + 28) * int64(policy.TotalShards)
	size %= DefaultChunkSize
	for size > 0 {
		n := min(size, DefaultChunkSize)
		total += ((n+int64(policy.DataShards)-1)/int64(policy.DataShards) + 28) * int64(policy.TotalShards)
		size -= n
	}
	return total
}
