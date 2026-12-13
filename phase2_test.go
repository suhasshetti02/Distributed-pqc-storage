package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestPhase2_DataProtectionPolicies validates encoding and reconstruction across policies.
func TestPhase2_DataProtectionPolicies(t *testing.T) {
	testData := []byte("The quick brown fox jumps over the lazy dog! Repeating this phrase for sufficient length 1234567890.")
	origSize := int64(len(testData))

	policiesToTest := []string{"single", "replication-2", "replication-3", "rs-3-1", "rs-3-2", "rs-4-2"}

	for _, policyName := range policiesToTest {
		t.Run("Policy_"+policyName, func(t *testing.T) {
			pol, err := GetProtectionPolicy(policyName)
			if err != nil {
				t.Fatalf("Failed to get policy %s: %v", policyName, err)
			}

			shards, err := EncodeDataWithPolicy(pol, testData)
			if err != nil {
				t.Fatalf("Failed to encode with policy %s: %v", policyName, err)
			}

			if len(shards) != pol.TotalShards {
				t.Fatalf("Expected %d shards, got %d", pol.TotalShards, len(shards))
			}

			// Drop tolerable number of shards
			surviving := make([][]byte, len(shards))
			copy(surviving, shards)

			lost := pol.FailureTolerance
			for i := 0; i < lost; i++ {
				surviving[i] = nil
			}

			reconstructed, err := ReconstructDataWithPolicy(pol, surviving, origSize)
			if err != nil {
				t.Fatalf("Failed to reconstruct with policy %s: %v", policyName, err)
			}

			if !bytes.Equal(reconstructed, testData) {
				t.Fatalf("Reconstructed data does not match original for policy %s", policyName)
			}

			// Exceed tolerance by dropping one more shard
			if lost+1 <= len(surviving) {
				tooFew := make([][]byte, len(shards))
				copy(tooFew, shards)
				for i := 0; i <= lost; i++ {
					tooFew[i] = nil
				}
				_, err = ReconstructDataWithPolicy(pol, tooFew, origSize)
				if err == nil {
					t.Fatalf("Expected reconstruction error when exceeding failure tolerance for policy %s", policyName)
				}
			}
		})
	}
}

// TestPhase2_StoragePoolsAndProvisioning validates logical pools, quota limits, and overcommit.
func TestPhase2_StoragePoolsAndProvisioning(t *testing.T) {
	tempDir := t.TempDir()
	dbPath := filepath.Join(tempDir, "test_pools.db")
	meta, err := NewMetadataStore(dbPath)
	if err != nil {
		t.Fatalf("NewMetadataStore failed: %v", err)
	}
	defer meta.Close()

	pm, err := NewPoolManager(meta)
	if err != nil {
		t.Fatalf("NewPoolManager failed: %v", err)
	}

	singlePolicy, err := GetProtectionPolicy("single")
	if err != nil {
		t.Fatalf("GetProtectionPolicy failed: %v", err)
	}

	// 1. Create a thin pool with quota 1000 bytes
	poolID := "pool-test-1"
	err = pm.CreatePool(StoragePool{
		ID:               poolID,
		Name:             "Dev Test Pool",
		ProvisioningMode: ProvisioningThin,
		PhysicalCapacity: 10000,
		LogicalCapacity:  20000,
		Tier:             "hot",
		Quota:            1000,
		ProtectionPolicy: "single",
	})
	if err != nil {
		t.Fatalf("CreatePool failed: %v", err)
	}

	// Admit 600 bytes -> OK
	if err := pm.AdmitWrite(poolID, 600, singlePolicy); err != nil {
		t.Fatalf("AdmitWrite failed for 600 bytes: %v", err)
	}

	// Commit 600 bytes
	pm.RecordWriteCommit(poolID, 600, 600)

	// Admit another 500 bytes -> Should exceed 1000 byte quota (600 + 500 = 1100 > 1000)
	if err := pm.AdmitWrite(poolID, 500, singlePolicy); err == nil {
		t.Fatalf("AdmitWrite expected error exceeding quota, got nil")
	}

	// Release 300 bytes
	pm.RecordDeleteRelease(poolID, 300, 300)

	// Admit 500 bytes -> now 300 used + 500 = 800 <= 1000 -> OK
	if err := pm.AdmitWrite(poolID, 500, singlePolicy); err != nil {
		t.Fatalf("AdmitWrite should succeed after release: %v", err)
	}
}

// TestPhase2_HotSpareAndRebuild validates standby hot spare registration and activation.
func TestPhase2_HotSpareAndRebuild(t *testing.T) {
	tempDir := t.TempDir()
	dbPath := filepath.Join(tempDir, "test_spare.db")
	meta, err := NewMetadataStore(dbPath)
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

	recEngine := NewRecoveryEngine(fs, meta)

	// Verify node6 is initially standby hot spare
	if !recEngine.IsStandbySpare("node6") {
		t.Fatalf("Expected node6 to be standby hot spare")
	}

	// Verify standby spares list includes node6
	spares := recEngine.StandbySpares()
	found := false
	for _, s := range spares {
		if s == "node6" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Expected node6 in standby spares list: %v", spares)
	}

	// Activate hot spare
	if err := recEngine.ActivateSpare("node6"); err != nil {
		t.Fatalf("ActivateSpare failed: %v", err)
	}

	if recEngine.IsStandbySpare("node6") {
		t.Fatalf("Expected node6 to no longer be standby")
	}
}

// TestPhase2_StorageScrubbing validates storage bit rot detection and scrub event logging.
func TestPhase2_StorageScrubbing(t *testing.T) {
	tempDir := t.TempDir()
	dbPath := filepath.Join(tempDir, "test_scrub.db")
	// Use WAL mode + 5s busy timeout to prevent SQLITE_BUSY under concurrent goroutines
	meta, err := NewMetadataStore("file:" + dbPath + "?_journal_mode=WAL&_busy_timeout=5000")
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

	recEngine := NewRecoveryEngine(fs, meta)
	scrubber := NewStorageScrubber(fs, meta, recEngine)

	// Write a valid shard to node1 local storage
	plainShard := []byte("shard-data-payload-1234")
	cid := hashKey(string(plainShard))
	encBlob, err := EncryptData(fs.EncKey, plainShard)
	if err != nil {
		t.Fatalf("EncryptData failed: %v", err)
	}

	if err := fs.StoreShard("node1", cid, bytes.NewReader(encBlob)); err != nil {
		t.Fatalf("StoreShard failed: %v", err)
	}

	// Register file record in metadata
	now := time.Now().UTC()
	_, err = meta.UpsertRecord(FileRecord{
		Key:            "file1",
		CID:            "cid-file-1",
		OriginalSize:   int64(len(plainShard)),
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

	// Trigger scrub on valid shard
	_, err = scrubber.TriggerScrub()
	if err != nil {
		t.Fatalf("TriggerScrub failed: %v", err)
	}
	// Poll until scrub job completes (up to 3s)
	for i := 0; i < 30; i++ {
		time.Sleep(100 * time.Millisecond)
		if s := scrubber.Status(); s.Status == ScrubCompleted || s.Status == ScrubFailed {
			break
		}
	}

	events, err := meta.ListScrubEvents(10)
	if err != nil {
		t.Fatalf("ListScrubEvents failed: %v", err)
	}
	if len(events) == 0 {
		t.Fatalf("Expected at least 1 scrub event logged")
	}
	if events[0].CorruptedShards > 0 {
		t.Fatalf("Expected 0 corrupted shards on valid data, got %d", events[0].CorruptedShards)
	}

	// Corrupt local shard by overwriting with invalid ciphertext
	pathKey := CASPathTransformFunc(cid)
	fullPath := filepath.Join(tempDir, "node1", pathKey.FullPath())
	if err := os.WriteFile(fullPath, []byte("bad-ciphertext-corrupted"), 0644); err != nil {
		t.Fatalf("Failed to corrupt shard at %s: %v", fullPath, err)
	}

	// Trigger scrub again
	_, err = scrubber.TriggerScrub()
	if err != nil {
		t.Fatalf("TriggerScrub 2 failed: %v", err)
	}
	// Poll until scrub job 2 completes (up to 3s)
	for i := 0; i < 30; i++ {
		time.Sleep(100 * time.Millisecond)
		if s := scrubber.Status(); s.Status == ScrubCompleted || s.Status == ScrubFailed {
			break
		}
	}

	events, err = meta.ListScrubEvents(10)
	if err != nil {
		t.Fatalf("ListScrubEvents failed: %v", err)
	}
	if len(events) < 2 {
		t.Fatalf("Expected at least 2 scrub events logged")
	}
	if events[0].CorruptedShards == 0 {
		t.Fatalf("Expected corrupted shard detected in latest scrub event")
	}
}

// TestPhase2_StreamingStorageEngine validates StreamProcessor bounded chunking and temp files.
func TestPhase2_StreamingStorageEngine(t *testing.T) {
	sp := NewStreamProcessor(DefaultChunkSize)

	// Create random data of 200 KB
	data := make([]byte, 200*1024)
	if _, err := rand.Read(data); err != nil {
		t.Fatalf("rand.Read failed: %v", err)
	}
	expectedHash := sha256.Sum256(data)
	expectedCID := hex.EncodeToString(expectedHash[:])

	// Spool stream
	tmpFile, cid, size, cleanup, err := sp.SpoolToTemp(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("SpoolToTemp failed: %v", err)
	}
	defer cleanup()

	if cid != expectedCID {
		t.Fatalf("Spool CID mismatch: expected %s, got %s", expectedCID, cid)
	}
	if size != int64(len(data)) {
		t.Fatalf("Spool size mismatch: expected %d, got %d", len(data), size)
	}

	// Verify content read from temp file matches original
	readBack, err := io.ReadAll(tmpFile)
	if err != nil {
		t.Fatalf("Failed to read from tempFile: %v", err)
	}
	if !bytes.Equal(readBack, data) {
		t.Fatalf("Read back data does not match original")
	}

	// Test StreamAndVerify
	var dst bytes.Buffer
	if err := sp.StreamAndVerify(data, expectedCID, &dst); err != nil {
		t.Fatalf("StreamAndVerify failed on matching CID: %v", err)
	}
	if !bytes.Equal(dst.Bytes(), data) {
		t.Fatalf("StreamAndVerify dst content mismatch")
	}

	// Test StreamAndVerify rejection on tampered CID
	if err := sp.StreamAndVerify(data, "invalid-cid-hash", &dst); err == nil {
		t.Fatalf("StreamAndVerify expected failure on invalid CID, got nil")
	}

	// Verify cleanup removes temp file
	filePath := tmpFile.Name()
	cleanup()
	if _, err := os.Stat(filePath); !os.IsNotExist(err) {
		t.Fatalf("Temp file was not cleaned up after cleanup(): %v", filePath)
	}
}

// TestPhase2_DeduplicationReferenceGC validates reference-aware garbage collection.
func TestPhase2_DeduplicationReferenceGC(t *testing.T) {
	tempDir := t.TempDir()
	dbPath := filepath.Join(tempDir, "test_gc.db")
	meta, err := NewMetadataStore(dbPath)
	if err != nil {
		t.Fatalf("NewMetadataStore failed: %v", err)
	}
	defer meta.Close()

	// Insert two files sharing the same shard CID "shard-shared-1"
	sharedShard := ShardMeta{Index: 0, CID: "shard-shared-1", NodeID: "node1"}
	_ = meta.UpsertFile("docA.txt", "cid-content-1", 100, []ShardMeta{sharedShard})
	_ = meta.UpsertFile("docB.txt", "cid-content-1", 100, []ShardMeta{sharedShard})

	// Initial reference check: shard-shared-1 should be referenced
	refs, err := meta.GetAllReferencedShardCIDs()
	if err != nil {
		t.Fatalf("GetAllReferencedShardCIDs failed: %v", err)
	}
	if !refs["shard-shared-1"] {
		t.Fatalf("Expected shard-shared-1 to be referenced")
	}

	// Delete docA.txt
	if err := meta.DeleteFile("docA.txt"); err != nil {
		t.Fatalf("DeleteFile failed: %v", err)
	}

	// Shard should STILL be referenced by docB.txt
	refs, err = meta.GetAllReferencedShardCIDs()
	if err != nil {
		t.Fatalf("GetAllReferencedShardCIDs failed: %v", err)
	}
	if !refs["shard-shared-1"] {
		t.Fatalf("Expected shard-shared-1 to remain referenced after deleting docA")
	}

	// Delete docB.txt
	if err := meta.DeleteFile("docB.txt"); err != nil {
		t.Fatalf("DeleteFile failed: %v", err)
	}

	// Now shard-shared-1 should NO LONGER be referenced
	refs, err = meta.GetAllReferencedShardCIDs()
	if err != nil {
		t.Fatalf("GetAllReferencedShardCIDs failed: %v", err)
	}
	if refs["shard-shared-1"] {
		t.Fatalf("Expected shard-shared-1 to be unreferenced after deleting docB")
	}
}
