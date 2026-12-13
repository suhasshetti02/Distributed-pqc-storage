package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

type BenchmarkResult struct {
	Policy            string
	FileSizeMB        float64
	UploadLatencyMs   int64
	UploadMBps        float64
	DownloadLatencyMs int64
	DownloadMBps      float64
	PhysicalStorageKB int64
	AllocMemMB        float64
	RecoveryMs        int64
}

func runPolicyBenchmark(t *testing.T, policyName string, dataSize int) BenchmarkResult {
	tempDir := t.TempDir()
	dbPath := filepath.Join(tempDir, "bench_meta.db")
	meta, err := NewMetadataStore(dbPath)
	if err != nil {
		t.Fatalf("NewMetadataStore failed: %v", err)
	}
	defer meta.Close()

	opts := FileServerOpts{
		ID:                "bench-node",
		StorageRoot:       tempDir,
		Meta:              meta,
		PathTransformFunc: CASPathTransformFunc,
		EncKey:            newEncryptionKey(),
	}
	fs := NewFileServer(opts)

	policy, err := GetProtectionPolicy(policyName)
	if err != nil {
		t.Fatalf("Failed to get policy %s: %v", policyName, err)
	}

	// Generate deterministic pseudo-random payload
	payload := make([]byte, dataSize)
	for i := range payload {
		payload[i] = byte((i * 31) % 256)
	}
	hasher := sha256.New()
	hasher.Write(payload)
	expectedCID := hex.EncodeToString(hasher.Sum(nil))

	var m1, m2 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m1)

	fileKey := fmt.Sprintf("bench-%s-%d.bin", policyName, dataSize)

	// 1. Benchmark Upload (Encode -> Encrypt -> Store Shards -> Commit Metadata)
	uploadStart := time.Now()
	shards, err := EncodeDataWithPolicy(policy, payload)
	if err != nil {
		t.Fatalf("Encode failed: %v", err)
	}

	var shardManifest []ShardMeta
	for i, shardData := range shards {
		cid := hashKey(string(shardData))
		encBlob, err := EncryptData(fs.EncKey, shardData)
		if err != nil {
			t.Fatalf("Encrypt failed: %v", err)
		}
		if err := fs.StoreShard("bench-node", cid, bytes.NewReader(encBlob)); err != nil {
			t.Fatalf("StoreShard failed: %v", err)
		}
		shardManifest = append(shardManifest, ShardMeta{
			Index:  i,
			CID:    cid,
			NodeID: "bench-node",
		})
	}

	now := time.Now().UTC()
	rec := FileRecord{
		Key:            fileKey,
		CID:            expectedCID,
		OriginalSize:   int64(dataSize),
		Shards:         shardManifest,
		Policy:         policy.Name,
		PoolID:         "default-pool",
		Tier:           "hot",
		CreatedAt:      now,
		UpdatedAt:      now,
		LastAccessedAt: now,
	}
	if _, err := meta.UpsertRecord(rec); err != nil {
		t.Fatalf("UpsertRecord failed: %v", err)
	}

	uploadDuration := time.Since(uploadStart)
	uploadMs := uploadDuration.Milliseconds()
	if uploadMs == 0 {
		uploadMs = 1
	}
	uploadMBps := (float64(dataSize) / (1024 * 1024)) / (float64(uploadMs) / 1000.0)

	// Measure physical storage consumption
	var physicalBytes int64
	_ = filepath.Walk(tempDir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && info != nil && !info.IsDir() {
			physicalBytes += info.Size()
		}
		return nil
	})

	runtime.ReadMemStats(&m2)
	allocMB := float64(m2.Alloc-m1.Alloc) / (1024 * 1024)
	if allocMB < 0 {
		allocMB = 0
	}

	// 2. Benchmark Download / Read (Read Shards -> Decrypt -> Reconstruct -> Verify SHA-256)
	downloadStart := time.Now()
	retrievedFile, err := meta.GetByKey(fileKey)
	if err != nil {
		t.Fatalf("GetByKey failed: %v", err)
	}

	reconstructedShards := make([][]byte, policy.TotalShards)
	for _, sm := range retrievedFile.Shards {
		_, r, err := fs.store.Read("bench-node", sm.CID)
		if err != nil {
			t.Fatalf("Read shard failed: %v", err)
		}
		encData, _ := io.ReadAll(r)
		_ = r.Close()

		plainData, err := decryptData(fs.EncKey, encData)
		if err != nil {
			t.Fatalf("Decrypt shard failed: %v", err)
		}
		reconstructedShards[sm.Index] = plainData
	}

	plainData, err := ReconstructDataWithPolicy(policy, reconstructedShards, int64(dataSize))
	if err != nil {
		t.Fatalf("Reconstruct failed: %v", err)
	}

	downloadDuration := time.Since(downloadStart)
	downloadMs := downloadDuration.Milliseconds()
	if downloadMs == 0 {
		downloadMs = 1
	}
	downloadMBps := (float64(dataSize) / (1024 * 1024)) / (float64(downloadMs) / 1000.0)

	actualCID := hex.EncodeToString(func() []byte {
		h := sha256.Sum256(plainData)
		return h[:]
	}())
	if actualCID != expectedCID {
		t.Fatalf("CID verification failed: expected %s, got %s", expectedCID, actualCID)
	}

	// 3. Measure Recovery Duration (corrupt 1 shard and reconstruct data)
	var recoveryMs int64 = 0
	if policy.FailureTolerance >= 1 {
		recoveryShards := make([][]byte, policy.TotalShards)
		copy(recoveryShards, reconstructedShards)
		// Drop first shard to simulate loss
		recoveryShards[0] = nil

		recovStart := time.Now()
		recoveredPlain, err := ReconstructDataWithPolicy(policy, recoveryShards, int64(dataSize))
		recoveryMs = time.Since(recovStart).Milliseconds()
		if recoveryMs == 0 {
			recoveryMs = 1
		}
		if err != nil || len(recoveredPlain) != dataSize {
			t.Fatalf("Recovery failed for policy %s: %v", policyName, err)
		}
	}

	return BenchmarkResult{
		Policy:            policyName,
		FileSizeMB:        float64(dataSize) / (1024 * 1024),
		UploadLatencyMs:   uploadMs,
		UploadMBps:        uploadMBps,
		DownloadLatencyMs: downloadMs,
		DownloadMBps:      downloadMBps,
		PhysicalStorageKB: physicalBytes / 1024,
		AllocMemMB:        allocMB,
		RecoveryMs:        recoveryMs,
	}
}

func TestBenchmark_ReplicationVsRS(t *testing.T) {
	sizes := []int{
		1 * 1024 * 1024,  // 1 MB
		10 * 1024 * 1024, // 10 MB
		50 * 1024 * 1024, // 50 MB
	}

	policies := []string{"replication-3", "rs-3-2"}

	fmt.Println("=========================================================================================")
	fmt.Println("             HYDRA-PQC 2.0 LIGHTWEIGHT PERFORMANCE BENCHMARK REPORT                      ")
	fmt.Println("=========================================================================================")
	fmt.Printf("%-15s | %-8s | %-14s | %-14s | %-14s | %-10s | %-10s\n",
		"Policy", "Size", "Upload (MB/s)", "Download(MB/s)", "Storage (KB)", "Memory(MB)", "Recovery(ms)")
	fmt.Println("-----------------------------------------------------------------------------------------")

	for _, sz := range sizes {
		for _, pol := range policies {
			res := runPolicyBenchmark(t, pol, sz)
			fmt.Printf("%-15s | %-6.1fMB | %10.2f MB/s | %10.2f MB/s | %12d KB | %8.2f MB | %8d ms\n",
				res.Policy, res.FileSizeMB, res.UploadMBps, res.DownloadMBps,
				res.PhysicalStorageKB, res.AllocMemMB, res.RecoveryMs)
		}
		fmt.Println("-----------------------------------------------------------------------------------------")
	}
	fmt.Println("=========================================================================================")
}
