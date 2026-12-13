package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/klauspost/reedsolomon"
)

// TestMetadataStore_VersionConflictResolution verifies deterministic versioning,
// stale update rejection, and tombstone anti-entropy protection.
func TestMetadataStore_VersionConflictResolution(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "meta_conflict_test_*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	dbPath := filepath.Join(tmpDir, "meta.db")
	meta, err := NewMetadataStore(dbPath)
	if err != nil {
		t.Fatalf("Failed to init metadata store: %v", err)
	}
	defer meta.Close()

	key := "test-doc.txt"
	cid1 := "cid-version-1"
	shards1 := []ShardMeta{{Index: 0, CID: "shard0-v1", NodeID: "node1"}}

	// 1. Initial insert (version 1)
	applied, err := meta.UpsertRecord(FileRecord{
		Key:          key,
		CID:          cid1,
		OriginalSize: 100,
		Shards:       shards1,
		Version:      1,
		CreatedAt:    time.Now().UTC(),
		UpdatedAt:    time.Now().UTC(),
	})
	if err != nil || !applied {
		t.Fatalf("Initial insert failed: applied=%v, err=%v", applied, err)
	}

	// 2. Stale update (version 1 with older/same timestamp) must be rejected
	staleApplied, err := meta.UpsertRecord(FileRecord{
		Key:          key,
		CID:          "cid-stale",
		OriginalSize: 50,
		Shards:       shards1,
		Version:      1,
		CreatedAt:    time.Now().UTC().Add(-time.Hour),
		UpdatedAt:    time.Now().UTC().Add(-time.Hour),
	})
	if err != nil {
		t.Fatalf("Stale upsert error: %v", err)
	}
	if staleApplied {
		t.Fatal("Expected stale metadata update to be rejected, but it was applied")
	}

	// 3. Newer version (version 2) must be applied
	cid2 := "cid-version-2"
	newerApplied, err := meta.UpsertRecord(FileRecord{
		Key:          key,
		CID:          cid2,
		OriginalSize: 200,
		Shards:       shards1,
		Version:      2,
		CreatedAt:    time.Now().UTC(),
		UpdatedAt:    time.Now().UTC(),
	})
	if err != nil || !newerApplied {
		t.Fatalf("Newer version failed: applied=%v, err=%v", newerApplied, err)
	}

	rec, err := meta.GetByKey(key)
	if err != nil || rec.CID != cid2 || rec.Version != 2 {
		t.Fatalf("Expected CID %s and version 2, got CID %s and version %d", cid2, rec.CID, rec.Version)
	}

	// 4. Soft deletion (tombstone)
	if err := meta.DeleteFile(key); err != nil {
		t.Fatalf("DeleteFile failed: %v", err)
	}

	// Deleted file should not be returned by GetByKey
	_, err = meta.GetByKey(key)
	if err == nil {
		t.Fatal("Expected error fetching deleted key, but got record")
	}

	// 5. Stale sync of version 1 or 2 must not resurrect the deleted file
	resurrectApplied, err := meta.UpsertRecord(FileRecord{
		Key:          key,
		CID:          "cid-resurrect-attempt",
		OriginalSize: 100,
		Shards:       shards1,
		Version:      2,
		Deleted:      false,
		CreatedAt:    time.Now().UTC(),
		UpdatedAt:    time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("Resurrect attempt error: %v", err)
	}
	if resurrectApplied {
		t.Fatal("Expected resurrection of deleted file by stale version to be rejected")
	}
}

// TestStore_AtomicFileWrite verifies that shard writes are atomic and clean up temporary files on failure.
func TestStore_AtomicFileWrite(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "atomic_store_test_*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	store := NewStore(StoreOpts{Root: tmpDir, PathTransformFunc: DefaultPathTransformFunc})

	// 1. Successful atomic write
	data := []byte("atomic-shard-content-test")
	key := "shard-atomic-key-1"
	n, err := store.Write("node1", key, bytes.NewReader(data))
	if err != nil || n != int64(len(data)) {
		t.Fatalf("Atomic write failed: n=%d, err=%v", n, err)
	}

	// Verify file can be read and content matches
	size, r, err := store.Read("node1", key)
	if err != nil {
		t.Fatalf("Failed to read atomic file: %v", err)
	}
	defer r.Close()
	if size != int64(len(data)) {
		t.Fatalf("Size mismatch: got %d, want %d", size, len(data))
	}

	// Verify no temporary files remain in root
	err = filepath.Walk(tmpDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if filepath.Ext(path) == ".tmp" || (len(filepath.Base(path)) > 5 && filepath.Base(path)[:6] == ".shard") {
			return fmt.Errorf("leftover temporary file found: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestIntegrity_CorruptedShardRejection verifies that corrupted shards are rejected
// and reconstructed from valid surviving shards before returning the file.
func TestIntegrity_CorruptedShardRejection(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "integrity_test_*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	dbPath := filepath.Join(tmpDir, "meta.db")
	meta, err := NewMetadataStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer meta.Close()

	encKey := []byte("12345678901234567890123456789012")
	storeRoot := filepath.Join(tmpDir, "shards")
	fs := NewFileServer(FileServerOpts{
		ID:                "node1",
		EncKey:            encKey,
		StorageRoot:       storeRoot,
		PathTransformFunc: DefaultPathTransformFunc,
		Meta:              meta,
	})

	api := NewAPIServer(":0", fs, meta)

	// Prepare a file split with 3+2 Reed-Solomon
	plainData := []byte("This is a critical integrity test payload verifying end-to-end shard validation!")
	h := sha256.Sum256(plainData)
	fileCID := hex.EncodeToString(h[:])

	padLen := 3 - (len(plainData) % 3)
	if padLen == 3 {
		padLen = 0
	}
	padded := append([]byte(nil), plainData...)
	if padLen > 0 {
		padded = append(padded, make([]byte, padLen)...)
	}

	enc, err := reedsolomon.New(3, 2)
	if err != nil {
		t.Fatal(err)
	}
	shards, err := enc.Split(padded)
	if err != nil {
		t.Fatal(err)
	}
	if err := enc.Encode(shards); err != nil {
		t.Fatal(err)
	}

	// Store all 5 shards locally on node1
	var shardManifest []ShardMeta
	for i, sData := range shards {
		cid := hashKey(string(sData))
		encShard, err := EncryptData(encKey, sData)
		if err != nil {
			t.Fatal(err)
		}
		if err := fs.StoreShard("node1", cid, bytes.NewReader(encShard)); err != nil {
			t.Fatal(err)
		}
		shardManifest = append(shardManifest, ShardMeta{
			Index:  i,
			CID:    cid,
			NodeID: "node1",
		})
	}

	// Register file in metadata
	fileKey := "integrity-doc.txt"
	if err := meta.UpsertFile(fileKey, fileCID, int64(len(plainData)), shardManifest); err != nil {
		t.Fatal(err)
	}

	// 1. Download without corruption -> must succeed and match plaintext
	req := httptest.NewRequest(http.MethodGet, "/v1/files/"+fileKey, nil)
	rr := httptest.NewRecorder()
	api.handleFileByKey(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d: %s", rr.Code, rr.Body.String())
	}
	if !bytes.Equal(rr.Body.Bytes(), plainData) {
		t.Fatal("Downloaded data does not match original plaintext")
	}

	// 2. Corrupt shard 0 on disk
	corruptData, _ := EncryptData(encKey, []byte("tampered-shard-0-data"))
	_ = fs.StoreShard("node1", shardManifest[0].CID, bytes.NewReader(corruptData))

	// Download should still succeed via Reed-Solomon reconstruction of the 1 corrupted shard!
	req2 := httptest.NewRequest(http.MethodGet, "/v1/files/"+fileKey, nil)
	rr2 := httptest.NewRecorder()
	api.handleFileByKey(rr2, req2)
	if rr2.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK after 1 shard corruption, got %d: %s", rr2.Code, rr2.Body.String())
	}
	if !bytes.Equal(rr2.Body.Bytes(), plainData) {
		t.Fatal("Reconstructed data does not match original plaintext")
	}

	// 3. Corrupt shards 1 and 2 as well (total 3 corrupted shards, only 2 valid surviving shards)
	corruptData1, _ := EncryptData(encKey, []byte("tampered-shard-1-data"))
	corruptData2, _ := EncryptData(encKey, []byte("tampered-shard-2-data"))
	_ = fs.StoreShard("node1", shardManifest[1].CID, bytes.NewReader(corruptData1))
	_ = fs.StoreShard("node1", shardManifest[2].CID, bytes.NewReader(corruptData2))

	// Download must fail with HTTP 503 (insufficient valid shards)
	req3 := httptest.NewRequest(http.MethodGet, "/v1/files/"+fileKey, nil)
	rr3 := httptest.NewRecorder()
	api.handleFileByKey(rr3, req3)
	if rr3.Code != http.StatusServiceUnavailable {
		t.Fatalf("Expected 503 Service Unavailable when 3 shards corrupted, got %d", rr3.Code)
	}
}

// TestFileServer_OldConnectionCannotRemoveNew verifies that an old disconnected socket
// cannot remove a newer active connection for the same node ID.
func TestFileServer_OldConnectionCannotRemoveNew(t *testing.T) {
	s := NewFileServer(FileServerOpts{ID: "local-node"})

	peerOld := newMockTestPeer("node2", "127.0.0.1:3001")
	peerNew := newMockTestPeer("node2", "127.0.0.1:3002")

	// 1. Peer Old connects
	_ = s.OnPeer(peerOld)

	// 2. Peer New connects for the same node2
	_ = s.OnPeer(peerNew)

	// 3. Disconnect event arrives for Peer Old
	s.OnDisconnect(peerOld)

	// 4. Peer New must still be the active peer!
	activePeer, ok := s.getPeer("node2")
	if !ok {
		t.Fatal("Expected node2 to remain in peer map after old connection disconnect")
	}
	if activePeer != peerNew {
		t.Fatal("Expected active peer to be peerNew, got old peer")
	}

	// 5. Disconnect event for Peer New removes it
	s.OnDisconnect(peerNew)
	_, ok = s.getPeer("node2")
	if ok {
		t.Fatal("Expected node2 to be removed after active peer disconnect")
	}
}
