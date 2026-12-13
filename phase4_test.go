package main

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"
)

// TestPhase4_PolicyAdvisor validates rule-based policy recommendations and optimization scanning.
func TestPhase4_PolicyAdvisor(t *testing.T) {
	tempDir := t.TempDir()
	meta, err := NewMetadataStore(filepath.Join(tempDir, "meta.db"))
	if err != nil {
		t.Fatalf("NewMetadataStore failed: %v", err)
	}
	defer meta.Close()

	fs := NewFileServer(FileServerOpts{
		ID:                "node1",
		StorageRoot:       tempDir,
		Meta:              meta,
		PathTransformFunc: CASPathTransformFunc,
	})

	pm, _ := NewPoolManager(meta)
	advisor := NewPolicyAdvisor(meta, fs, pm)

	// 1. Critical file with throughput requirement
	rec, err := advisor.Recommend(PolicyRecommendationRequest{
		Importance:        "critical",
		SizeEstimate:      10 * 1024 * 1024,
		RequiredTolerance: 2,
		AccessFrequency:   "frequent",
		PerformanceGoal:   "throughput",
	})
	if err != nil {
		t.Fatalf("Recommend failed: %v", err)
	}
	if rec.RecommendedTier != "hot" {
		t.Fatalf("Expected hot tier for frequent access, got %s", rec.RecommendedTier)
	}
	if len(rec.Rationale) == 0 {
		t.Fatalf("Expected rationale explanations in recommendation")
	}

	// 2. Optimization scanning
	optRecs, err := advisor.GetOptimizationRecommendations()
	if err != nil {
		t.Fatalf("GetOptimizationRecommendations failed: %v", err)
	}
	if optRecs == nil {
		t.Fatalf("Expected optimization recommendations slice, got nil")
	}
}

// TestPhase4_AdaptiveProtectionMigration validates safe policy migration.
func TestPhase4_AdaptiveProtectionMigration(t *testing.T) {
	tempDir := t.TempDir()
	meta, err := NewMetadataStore(filepath.Join(tempDir, "meta.db"))
	if err != nil {
		t.Fatalf("NewMetadataStore failed: %v", err)
	}
	defer meta.Close()

	fs := NewFileServer(FileServerOpts{
		ID:                "node1",
		StorageRoot:       tempDir,
		Meta:              meta,
		PathTransformFunc: CASPathTransformFunc,
		EncKey:            bytes.Repeat([]byte{0x42}, 32),
	})

	migrator := NewProtectionMigrator(fs, meta)

	// Store an initial object under "single" policy
	testData := []byte("Adaptive protection migration test payload 123456789")
	cid := hashKey(string(testData))
	encBlob, err := EncryptData(fs.EncKey, testData)
	if err != nil {
		t.Fatalf("EncryptData failed: %v", err)
	}
	if err := fs.StoreShard("node1", cid, bytes.NewReader(encBlob)); err != nil {
		t.Fatalf("StoreShard failed: %v", err)
	}

	now := time.Now().UTC()
	_, err = meta.UpsertRecord(FileRecord{
		Key:            "migration-doc.txt",
		CID:            "cid-test-1",
		OriginalSize:   int64(len(testData)),
		Shards:         []ShardMeta{{Index: 0, CID: cid, NodeID: "node1"}},
		Policy:         "single",
		PoolID:         "default",
		Tier:           "hot",
		Version:        1,
		CreatedAt:      now,
		UpdatedAt:      now,
		LastAccessedAt: now,
	})
	if err != nil {
		t.Fatalf("UpsertRecord failed: %v", err)
	}

	// Attempt migration to replication-2 (requires 2 nodes) -> with only node1, should safely reject
	_, err = migrator.MigrateProtection("migration-doc.txt", "replication-2")
	if err == nil {
		t.Fatalf("Expected migration rejection due to insufficient cluster nodes, got nil")
	}

	// History check
	history, err := migrator.GetMigrationHistory(10)
	if err != nil {
		t.Fatalf("GetMigrationHistory failed: %v", err)
	}
	if history == nil {
		t.Fatalf("Expected history slice, got nil")
	}
}

// TestPhase4_SnapshotsAndHistoricalReferences validates snapshots and reference-safe GC.
func TestPhase4_SnapshotsAndHistoricalReferences(t *testing.T) {
	tempDir := t.TempDir()
	meta, err := NewMetadataStore(filepath.Join(tempDir, "meta.db"))
	if err != nil {
		t.Fatalf("NewMetadataStore failed: %v", err)
	}
	defer meta.Close()

	fs := NewFileServer(FileServerOpts{
		ID:                "node1",
		StorageRoot:       tempDir,
		Meta:              meta,
		PathTransformFunc: CASPathTransformFunc,
	})

	sm := NewSnapshotManager(meta, fs)

	// Create file v1
	shardV1 := ShardMeta{Index: 0, CID: "shard-v1-cid", NodeID: "node1"}
	_ = meta.UpsertFile("doc1.txt", "cid-v1", 100, []ShardMeta{shardV1})

	// Archive v1 to historical versions
	fileV1, _ := meta.GetByKey("doc1.txt")
	if err := sm.ArchiveVersion(fileV1); err != nil {
		t.Fatalf("ArchiveVersion failed: %v", err)
	}

	// Create snapshot
	snap, err := sm.CreateSnapshot("snap-prod-1", "Pre-upgrade snapshot", "all")
	if err != nil {
		t.Fatalf("CreateSnapshot failed: %v", err)
	}
	if snap.ItemCount != 1 {
		t.Fatalf("Expected 1 item in snapshot, got %d", snap.ItemCount)
	}

	// Now delete doc1.txt from active files
	if err := meta.DeleteFile("doc1.txt"); err != nil {
		t.Fatalf("DeleteFile failed: %v", err)
	}

	// GetAllReferencedShardCIDs MUST still contain shard-v1-cid because of version and snapshot references!
	refs, err := meta.GetAllReferencedShardCIDs()
	if err != nil {
		t.Fatalf("GetAllReferencedShardCIDs failed: %v", err)
	}
	if !refs["shard-v1-cid"] {
		t.Fatalf("Historical shard shard-v1-cid must remain referenced by snapshot/versions to protect from GC")
	}

	// Restore snapshot
	restoredSnap, err := sm.RestoreSnapshot(snap.ID)
	if err != nil {
		t.Fatalf("RestoreSnapshot failed: %v", err)
	}
	if restoredSnap.ID != snap.ID {
		t.Fatalf("RestoreSnapshot ID mismatch")
	}

	// Check file is restored with incremented version
	restoredFile, err := meta.GetByKey("doc1.txt")
	if err != nil || restoredFile.Deleted {
		t.Fatalf("Expected file to be restored and active, got deleted or err: %v", err)
	}
	if restoredFile.Version <= 1 {
		t.Fatalf("Expected restored file version to be incremented (>1), got %d", restoredFile.Version)
	}
}

// TestPhase4_BackupEngineAndDR validates backup creation, checksum verification, and DR status.
func TestPhase4_BackupEngineAndDR(t *testing.T) {
	tempDir := t.TempDir()
	meta, err := NewMetadataStore(filepath.Join(tempDir, "meta.db"))
	if err != nil {
		t.Fatalf("NewMetadataStore failed: %v", err)
	}
	defer meta.Close()

	backupDir := filepath.Join(tempDir, "isolated_backups")
	t.Setenv("DFS_BACKUP_DIR", backupDir)

	fs := NewFileServer(FileServerOpts{
		ID:                "node1",
		StorageRoot:       tempDir,
		Meta:              meta,
		PathTransformFunc: CASPathTransformFunc,
		EncKey:            bytes.Repeat([]byte{0x42}, 32),
	})

	be := NewBackupEngine(fs, meta)

	// Create a test file with shard
	plain := []byte("Backup engine test payload content")
	cid := hashKey(string(plain))
	enc, _ := EncryptData(fs.EncKey, plain)
	_ = fs.StoreShard("node1", cid, bytes.NewReader(enc))
	_ = meta.UpsertFile("backup-test.txt", cid, int64(len(plain)), []ShardMeta{{Index: 0, CID: cid, NodeID: "node1"}})

	// Create full backup
	rec, err := be.CreateBackup("full")
	if err != nil {
		t.Fatalf("CreateBackup failed: %v", err)
	}
	if rec.Status != "completed" {
		t.Fatalf("Expected backup completed, got %s: %s", rec.Status, rec.Error)
	}

	// Verify backup checksums
	if err := be.VerifyBackup(rec.ID); err != nil {
		t.Fatalf("VerifyBackup failed: %v", err)
	}

	// Check Disaster Recovery Status
	dr, err := be.GetDRStatus()
	if err != nil {
		t.Fatalf("GetDRStatus failed: %v", err)
	}
	if dr.BackupCount != 1 {
		t.Fatalf("Expected 1 backup count in DR status, got %d", dr.BackupCount)
	}

	// Restore backup
	if err := be.RestoreBackup(rec.ID); err != nil {
		t.Fatalf("RestoreBackup failed: %v", err)
	}
}

// TestPhase4_AlertManager validates alert creation, deduplication, and lifecycle.
func TestPhase4_AlertManager(t *testing.T) {
	tempDir := t.TempDir()
	meta, err := NewMetadataStore(filepath.Join(tempDir, "meta.db"))
	if err != nil {
		t.Fatalf("NewMetadataStore failed: %v", err)
	}
	defer meta.Close()

	am := NewAlertManager(meta, nil)

	// 1. Trigger alert
	a1, err := am.TriggerAlert("critical", "node", "Node Unreachable", "node3 stopped responding", "node3")
	if err != nil {
		t.Fatalf("TriggerAlert failed: %v", err)
	}
	if a1.Count != 1 {
		t.Fatalf("Expected count 1, got %d", a1.Count)
	}

	// 2. Trigger same alert again -> duplicate suppression should increment count
	a2, err := am.TriggerAlert("critical", "node", "Node Unreachable", "node3 stopped responding", "node3")
	if err != nil {
		t.Fatalf("TriggerAlert duplicate failed: %v", err)
	}
	if a2.ID != a1.ID {
		t.Fatalf("Expected duplicate alert to retain same ID, got %s vs %s", a2.ID, a1.ID)
	}
	if a2.Count != 2 {
		t.Fatalf("Expected count 2 after duplicate suppression, got %d", a2.Count)
	}

	// 3. Acknowledge and resolve
	if err := am.Acknowledge(a1.ID); err != nil {
		t.Fatalf("Acknowledge failed: %v", err)
	}
	if err := am.Resolve(a1.ID); err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}

	// List active alerts -> should be empty
	active, err := am.ListAlerts("active")
	if err != nil {
		t.Fatalf("ListAlerts failed: %v", err)
	}
	if len(active) != 0 {
		t.Fatalf("Expected 0 active alerts after resolve, got %d", len(active))
	}
}
