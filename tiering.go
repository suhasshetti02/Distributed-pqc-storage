package main

import (
	"bytes"
	"fmt"
	"sync"
	"time"
)

type StorageTier string

const (
	TierHot  StorageTier = "hot"  // High performance, fast access (NVMe / SSD simulation)
	TierWarm StorageTier = "warm" // Standard performance (General storage)
	TierCold StorageTier = "cold" // Archive / deep storage (Compressed / High latency simulation)
)

type TierNodeConfig struct {
	NodeID    string      `json:"nodeId"`
	Tier      StorageTier `json:"tier"`
	UpdatedAt time.Time   `json:"updatedAt"`
}

type TierManager struct {
	mu        sync.RWMutex
	meta      *MetadataStore
	fs        *FileServer
	nodeTiers map[string]StorageTier
}

func NewTierManager(meta *MetadataStore, fs *FileServer) *TierManager {
	tm := &TierManager{
		meta:      meta,
		fs:        fs,
		nodeTiers: make(map[string]StorageTier),
	}

	// Initialize default node tier assignments
	// node1, node2 = hot; node3, node4 = warm; node5, node6 = cold
	tm.nodeTiers["node1"] = TierHot
	tm.nodeTiers["node2"] = TierHot
	tm.nodeTiers["node3"] = TierWarm
	tm.nodeTiers["node4"] = TierWarm
	tm.nodeTiers["node5"] = TierCold
	tm.nodeTiers["node6"] = TierCold

	// Load custom tier mappings from metadata store if available
	if mappings, err := meta.ListNodeTiers(); err == nil && len(mappings) > 0 {
		for _, m := range mappings {
			tm.nodeTiers[m.NodeID] = m.Tier
		}
	}

	return tm
}

func (tm *TierManager) GetNodeTier(nodeID string) StorageTier {
	tm.mu.RLock()
	defer tm.mu.RUnlock()
	if t, ok := tm.nodeTiers[nodeID]; ok {
		return t
	}
	return TierWarm
}

func (tm *TierManager) SetNodeTier(nodeID string, tier StorageTier) error {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	switch tier {
	case TierHot, TierWarm, TierCold:
	default:
		return fmt.Errorf("invalid storage tier %q (must be hot, warm, or cold)", tier)
	}

	tm.nodeTiers[nodeID] = tier
	return tm.meta.SaveNodeTier(nodeID, tier)
}

func (tm *TierManager) ListNodeTiers() []TierNodeConfig {
	tm.mu.RLock()
	defer tm.mu.RUnlock()

	var list []TierNodeConfig
	for nodeID, tier := range tm.nodeTiers {
		list = append(list, TierNodeConfig{
			NodeID:    nodeID,
			Tier:      tier,
			UpdatedAt: time.Now().UTC(),
		})
	}
	return list
}

// SelectNodesForTier picks eligible active nodes prioritizing nodes assigned to the target tier.
func (tm *TierManager) SelectNodesForTier(targetTier StorageTier, activeNodes []string, requiredCount int) ([]string, error) {
	tm.mu.RLock()
	defer tm.mu.RUnlock()

	var matchingTier []string
	var otherNodes []string

	for _, node := range activeNodes {
		if tm.nodeTiers[node] == targetTier {
			matchingTier = append(matchingTier, node)
		} else {
			otherNodes = append(otherNodes, node)
		}
	}

	selected := append([]string{}, matchingTier...)
	if len(selected) < requiredCount {
		for _, node := range otherNodes {
			selected = append(selected, node)
			if len(selected) >= requiredCount {
				break
			}
		}
	}

	if len(selected) < requiredCount {
		return nil, fmt.Errorf("insufficient nodes for tier %s: need %d, have %d", targetTier, requiredCount, len(selected))
	}

	return selected[:requiredCount], nil
}

// MigrateFileTier migrates a file's logical tier and relocates its shards to nodes in the target tier.
func (tm *TierManager) MigrateFileTier(key string, targetTier StorageTier) error {
	if tm.fs.lab != nil && (tm.fs.demoWaiting() || len(tm.fs.Peers()) < 5) {
		return fmt.Errorf("restore demo peers before tier migration")
	}
	rec, err := tm.meta.GetByKey(key)
	if err != nil {
		return fmt.Errorf("file %q not found: %w", key, err)
	}

	if StorageTier(rec.Tier) == targetTier {
		return nil // already in desired tier
	}

	activePeers := tm.fs.Peers()
	if targetTier != TierHot && targetTier != TierWarm && targetTier != TierCold {
		return fmt.Errorf("invalid tier")
	}
	var aliveNodes []string
	for _, id := range append([]string{tm.fs.ID}, activePeers...) {
		if !tm.fs.recovery.IsStandbySpare(id) {
			aliveNodes = append(aliveNodes, id)
		}
	}

	policy, err := GetProtectionPolicy(rec.Policy)
	if err != nil {
		policy = DefaultProtectionPolicy()
	}

	targetNodes, err := tm.SelectNodesForTier(targetTier, aliveNodes, policy.TotalShards)
	if err != nil {
		return fmt.Errorf("cannot migrate to tier %s: %w", targetTier, err)
	}

	// Update metadata tier
	rec.Tier = string(targetTier)
	rec.Version++
	rec.UpdatedAt = time.Now().UTC()

	// Update shard locations if node placement changed
	for i := range rec.Shards {
		shardIndex := rec.Shards[i].Index
		if shardIndex >= 0 && shardIndex < len(targetNodes) && rec.Shards[i].NodeID != targetNodes[shardIndex] {
			shard := rec.Shards[i]
			data, err := tm.fs.GetShard(shard.NodeID, shard.CID)
			if err != nil || hashKey(string(data)) != shard.CID {
				return fmt.Errorf("cannot verify source shard %d", i)
			}
			encrypted, err := EncryptData(tm.fs.EncKey, data)
			if err != nil {
				return err
			}
			if err := tm.fs.StoreShard(targetNodes[shardIndex], shard.CID, bytes.NewReader(encrypted)); err != nil {
				return err
			}
			rec.Shards[i].NodeID = targetNodes[shardIndex]
		}
	}

	if _, err := tm.meta.UpsertRecord(rec); err != nil {
		return fmt.Errorf("failed to update file tier metadata: %w", err)
	}

	go tm.fs.BroadcastMetadata(rec)
	return nil
}

// EvaluateLifecycleRule suggests or applies tier promotion/demotion based on access pattern.
func (tm *TierManager) EvaluateLifecycleRule(rec *FileRecord) StorageTier {
	now := time.Now().UTC()
	daysSinceAccess := now.Sub(rec.LastAccessedAt).Hours() / 24

	if rec.AccessCount > 50 || daysSinceAccess < 2 {
		return TierHot
	} else if daysSinceAccess > 30 {
		return TierCold
	}
	return TierWarm
}

func (tm *TierManager) RecordFileAccess(key string) {
	_ = tm.meta.IncrementAccessCount(key)
}

func (tm *TierManager) ListTiers() []map[string]any {
	return []map[string]any{
		{"tier": "hot", "description": "High performance low latency NVMe/SSD simulated tier for frequent access", "targetNodes": []string{"node1", "node2"}},
		{"tier": "warm", "description": "Balanced storage tier for general operational data", "targetNodes": []string{"node3", "node4"}},
		{"tier": "cold", "description": "Cost-optimized archive tier for infrequently accessed data", "targetNodes": []string{"node5", "node6"}},
	}
}
