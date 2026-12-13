package main

import (
	"fmt"
	"log"
	"sync"
	"time"
)

type ProtectionMigrator struct {
	mu           sync.Mutex
	fs           *FileServer
	meta         *MetadataStore
	lastMigrated map[string]time.Time // key -> last migration timestamp for cooldown
	cooldown     time.Duration
}

func NewProtectionMigrator(fs *FileServer, meta *MetadataStore) *ProtectionMigrator {
	return &ProtectionMigrator{
		fs:           fs,
		meta:         meta,
		lastMigrated: make(map[string]time.Time),
		cooldown:     5 * time.Minute, // 5 minute cooldown per file
	}
}

func (pm *ProtectionMigrator) MigrateProtection(fileKey string, targetPolicyName string) (*ProtectionMigrationRecord, error) {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	jobID := fmt.Sprintf("mig-%d", time.Now().UnixNano())
	now := time.Now().UTC()

	// 1. Check Cooldown
	if last, ok := pm.lastMigrated[fileKey]; ok {
		if time.Since(last) < pm.cooldown {
			return nil, fmt.Errorf("migration cooldown active for %q (wait %v)", fileKey, pm.cooldown-time.Since(last))
		}
	}

	// 2. Fetch File Metadata
	file, err := pm.meta.GetByKey(fileKey)
	if err != nil {
		return nil, fmt.Errorf("object %q not found: %w", fileKey, err)
	}
	if file.Deleted {
		return nil, fmt.Errorf("cannot migrate deleted object %q", fileKey)
	}

	sourcePolicyName := file.Policy
	if sourcePolicyName == "" {
		sourcePolicyName = "rs-3-2"
	}

	if sourcePolicyName == targetPolicyName {
		return nil, fmt.Errorf("object %q is already configured with policy %q", fileKey, targetPolicyName)
	}

	targetPol, err := GetProtectionPolicy(targetPolicyName)
	if err != nil {
		return nil, fmt.Errorf("invalid target policy: %w", err)
	}

	// 3. Quorum check: Ensure cluster has enough healthy distinct active nodes
	availableNodes := append([]string{pm.fs.ID}, pm.fs.Peers()...)
	// Exclude standby hot spare
	eligibleNodes := make([]string, 0)
	for _, n := range availableNodes {
		if n != "node6" {
			eligibleNodes = append(eligibleNodes, n)
		}
	}

	if len(eligibleNodes) < targetPol.RequiredNodes {
		return nil, fmt.Errorf("insufficient active nodes for policy %s: need %d, have %d eligible",
			targetPolicyName, targetPol.RequiredNodes, len(eligibleNodes))
	}

	jobRecord := ProtectionMigrationRecord{
		ID:           jobID,
		FileKey:      fileKey,
		SourcePolicy: sourcePolicyName,
		TargetPolicy: targetPolicyName,
		Status:       "in_progress",
		StartedAt:    now,
	}
	_ = pm.meta.SaveProtectionMigration(jobRecord)

	// 4. Reconstruct Plaintext Data using existing shards (preserving original data)
	sourcePol, err := GetProtectionPolicy(sourcePolicyName)
	if err != nil {
		sourcePol = DefaultProtectionPolicy()
	}

	temp, err := pm.fs.verifiedFile(file, sourcePol)
	if err != nil {
		return nil, err
	}
	defer removeSpool(temp)
	newShardManifest, _, err := pm.fs.storeStripes(temp, file.OriginalSize, targetPol, eligibleNodes)
	if err != nil {
		jobRecord.Status = "failed"
		jobRecord.Error = err.Error()
		jobRecord.FinishedAt = time.Now().UTC()
		_ = pm.meta.SaveProtectionMigration(jobRecord)
		return &jobRecord, err
	}
	// 7. Verify All New Shards Before Manifest Switch
	for _, sm := range newShardManifest {
		verified, err := pm.fs.GetShard(sm.NodeID, sm.CID)
		if err != nil || hashKey(string(verified)) != sm.CID {
			jobRecord.Status = "failed"
			jobRecord.FinishedAt = time.Now().UTC()
			jobRecord.Error = fmt.Sprintf("verification of new shard %d on node %s failed", sm.Index, sm.NodeID)
			_ = pm.meta.SaveProtectionMigration(jobRecord)
			return &jobRecord, fmt.Errorf("%s", jobRecord.Error)
		}
	}

	// 8. Atomically Update Manifest with Incremented Version
	file.Version++
	file.Policy = targetPolicyName
	file.Shards = newShardManifest
	file.UpdatedAt = time.Now().UTC()

	if _, err := pm.meta.UpsertRecord(file); err != nil {
		jobRecord.Status = "failed"
		jobRecord.FinishedAt = time.Now().UTC()
		jobRecord.Error = fmt.Sprintf("manifest update failed: %v", err)
		_ = pm.meta.SaveProtectionMigration(jobRecord)
		return &jobRecord, err
	}

	// Broadcast metadata update to peers
	go pm.fs.BroadcastMetadata(file)

	// Calculate Storage Difference
	oldRaw := int64(float64(file.OriginalSize) * sourcePol.Overhead)
	newRaw := int64(float64(file.OriginalSize) * targetPol.Overhead)
	savings := oldRaw - newRaw

	jobRecord.Status = "completed"
	jobRecord.FinishedAt = time.Now().UTC()
	jobRecord.SavingsBytes = savings
	_ = pm.meta.SaveProtectionMigration(jobRecord)

	pm.lastMigrated[fileKey] = time.Now().UTC()
	log.Printf("[ADAPTIVE_PROTECTION] Successfully migrated %q: %s -> %s (Version %d, Savings: %d bytes)",
		fileKey, sourcePolicyName, targetPolicyName, file.Version, savings)

	return &jobRecord, nil
}

func (pm *ProtectionMigrator) GetMigrationHistory(limit int) ([]ProtectionMigrationRecord, error) {
	return pm.meta.ListProtectionMigrations(limit)
}
