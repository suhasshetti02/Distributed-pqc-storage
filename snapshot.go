package main

import (
	"fmt"
	"log"
	"sync"
	"time"
)

type SnapshotManager struct {
	mu   sync.Mutex
	meta *MetadataStore
	fs   *FileServer
}

func NewSnapshotManager(meta *MetadataStore, fs *FileServer) *SnapshotManager {
	return &SnapshotManager{
		meta: meta,
		fs:   fs,
	}
}

// CreateSnapshot captures an immutable point-in-time snapshot of the cluster or specific scope.
func (sm *SnapshotManager) CreateSnapshot(name, description, scope string) (*SnapshotRecord, error) {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	if name == "" {
		name = fmt.Sprintf("snap-%s", time.Now().Format("20060102-150405"))
	}
	if scope == "" {
		scope = "all"
	}

	files, err := sm.meta.GetAll()
	if err != nil {
		return nil, fmt.Errorf("failed to fetch files for snapshot: %w", err)
	}

	var items []SnapshotItem
	var totalSize int64

	for _, f := range files {
		if scope == "all" || f.PoolID == scope {
			items = append(items, SnapshotItem{
				Key:          f.Key,
				CID:          f.CID,
				OriginalSize: f.OriginalSize,
				Version:      f.Version,
				Shards:       f.Shards,
				Policy:       f.Policy,
				PoolID:       f.PoolID,
				Tier:         f.Tier,
			})
			totalSize += f.OriginalSize
		}
	}

	record := SnapshotRecord{
		ID:          fmt.Sprintf("snap-%d", time.Now().UnixNano()),
		Name:        name,
		Description: description,
		Scope:       scope,
		ItemCount:   len(items),
		TotalSize:   totalSize,
		Items:       items,
		CreatedAt:   time.Now().UTC(),
	}

	if err := sm.meta.SaveSnapshot(record); err != nil {
		return nil, fmt.Errorf("failed to save snapshot: %w", err)
	}

	log.Printf("[SNAPSHOT] Created snapshot %q (ID %s, Scope: %s, Items: %d, TotalSize: %d bytes)",
		name, record.ID, scope, len(items), totalSize)
	return &record, nil
}

// RestoreSnapshot restores files from a snapshot back into the live cluster.
// It increments file versions to preserve audit trail and prevent silent overwrites.
func (sm *SnapshotManager) RestoreSnapshot(snapshotID string) (*SnapshotRecord, error) {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	snap, err := sm.meta.GetSnapshot(snapshotID)
	if err != nil {
		return nil, fmt.Errorf("snapshot %q not found: %w", snapshotID, err)
	}

	now := time.Now().UTC()
	for _, item := range snap.Items {
		existing, err := sm.meta.GetAnyByKey(item.Key)
		var nextVer int64 = 1
		if err == nil {
			nextVer = existing.Version + 1
			// Archive current existing version before restoring
			_ = sm.meta.SaveObjectVersion(ObjectVersion{
				ID:           fmt.Sprintf("ver-%s-%d", existing.Key, existing.Version),
				FileKey:      existing.Key,
				CID:          existing.CID,
				OriginalSize: existing.OriginalSize,
				Shards:       existing.Shards,
				Version:      existing.Version,
				Policy:       existing.Policy,
				PoolID:       existing.PoolID,
				Tier:         existing.Tier,
				CreatedAt:    now,
			})
		}

		rec := FileRecord{
			Key:            item.Key,
			CID:            item.CID,
			OriginalSize:   item.OriginalSize,
			Shards:         item.Shards,
			Version:        nextVer,
			Deleted:        false,
			Policy:         item.Policy,
			PoolID:         item.PoolID,
			Tier:           item.Tier,
			CreatedAt:      now,
			UpdatedAt:      now,
			LastAccessedAt: now,
		}

		if applied, err := sm.meta.UpsertRecord(rec); err != nil || !applied {
			return nil, fmt.Errorf("could not restore snapshot item %q", item.Key)
		}

		// Gossip restored file manifest to cluster peers
		go sm.fs.BroadcastMetadata(rec)
	}

	log.Printf("[SNAPSHOT] Restored snapshot %q (%d items restored)", snap.Name, len(snap.Items))
	return snap, nil
}

// ArchiveVersion saves a historical snapshot of an object version before it gets overwritten.
func (sm *SnapshotManager) ArchiveVersion(f FileRecord) error {
	return sm.meta.SaveObjectVersion(ObjectVersion{
		ID:           fmt.Sprintf("ver-%s-%d", f.Key, f.Version),
		FileKey:      f.Key,
		CID:          f.CID,
		OriginalSize: f.OriginalSize,
		Shards:       f.Shards,
		Version:      f.Version,
		Policy:       f.Policy,
		PoolID:       f.PoolID,
		Tier:         f.Tier,
		CreatedAt:    time.Now().UTC(),
	})
}

// RestoreVersion restores a historical version of a specific object.
func (sm *SnapshotManager) RestoreVersion(key string, version int64) error {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	versions, err := sm.meta.ListObjectVersions(key)
	if err != nil {
		return err
	}

	var targetVer *ObjectVersion
	for _, v := range versions {
		if v.Version == version {
			targetVer = &v
			break
		}
	}
	if targetVer == nil {
		return fmt.Errorf("version %d for object %q not found", version, key)
	}

	existing, err := sm.meta.GetAnyByKey(key)
	var nextVer int64 = 1
	now := time.Now().UTC()

	if err == nil {
		nextVer = existing.Version + 1
		// Archive current before replacing
		_ = sm.meta.SaveObjectVersion(ObjectVersion{
			ID:           fmt.Sprintf("ver-%s-%d", existing.Key, existing.Version),
			FileKey:      existing.Key,
			CID:          existing.CID,
			OriginalSize: existing.OriginalSize,
			Shards:       existing.Shards,
			Version:      existing.Version,
			Policy:       existing.Policy,
			PoolID:       existing.PoolID,
			Tier:         existing.Tier,
			CreatedAt:    now,
		})
	}

	restored := FileRecord{
		Key:            targetVer.FileKey,
		CID:            targetVer.CID,
		OriginalSize:   targetVer.OriginalSize,
		Shards:         targetVer.Shards,
		Version:        nextVer,
		Deleted:        false,
		Policy:         targetVer.Policy,
		PoolID:         targetVer.PoolID,
		Tier:           targetVer.Tier,
		CreatedAt:      now,
		UpdatedAt:      now,
		LastAccessedAt: now,
	}

	_, err = sm.meta.UpsertRecord(restored)
	if err == nil {
		go sm.fs.BroadcastMetadata(restored)
	}
	return err
}
