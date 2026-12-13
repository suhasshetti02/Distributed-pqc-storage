package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dfs/p2p"
)

// TestPersistence_ResolveStoragePaths verifies that storage paths are resolved correctly
// based on DFS_DATA_DIR or fallback environment variables.
func TestPersistence_ResolveStoragePaths(t *testing.T) {
	// 1. Default fallback without DFS_DATA_DIR
	_ = os.Unsetenv("DFS_DATA_DIR")
	_ = os.Unsetenv("DFS_STORAGE_ROOT")
	_ = os.Unsetenv("DFS_META_PATH")

	root, meta := resolveStoragePaths("node1")
	if root != "node1_network" {
		t.Fatalf("Expected default storage root 'node1_network', got: %s", root)
	}
	if meta != "file:dfs_meta.db" {
		t.Fatalf("Expected default meta path 'file:dfs_meta.db', got: %s", meta)
	}

	// 2. Custom DFS_DATA_DIR
	tempDataDir := t.TempDir()
	_ = os.Setenv("DFS_DATA_DIR", tempDataDir)
	defer os.Unsetenv("DFS_DATA_DIR")

	rootCustom, metaCustom := resolveStoragePaths("node1")
	expectedRoot := filepath.Join(tempDataDir, "shards")
	if rootCustom != expectedRoot {
		t.Fatalf("Expected custom storage root %q, got: %q", expectedRoot, rootCustom)
	}
	if !strings.Contains(metaCustom, "dfs_meta.db") {
		t.Fatalf("Expected meta path containing dfs_meta.db, got: %s", metaCustom)
	}
	if !strings.Contains(metaCustom, "_journal_mode=WAL") {
		t.Fatalf("Expected WAL journal mode option in connection string, got: %s", metaCustom)
	}
}

// TestPersistence_MetadataStore_DirectoryCreation verifies that NewMetadataStore
// safely creates the parent directory if it does not exist.
func TestPersistence_MetadataStore_DirectoryCreation(t *testing.T) {
	tempDir := t.TempDir()
	dbDir := filepath.Join(tempDir, "deep", "nested", "metadata")
	dbPath := filepath.Join(dbDir, "dfs_meta.db")

	store, err := NewMetadataStore(fmt.Sprintf("file:%s?_journal_mode=WAL", filepath.ToSlash(dbPath)))
	if err != nil {
		t.Fatalf("Failed to initialize MetadataStore in nested path: %v", err)
	}
	defer store.Close()

	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("Expected database file to exist at %s: %v", dbPath, err)
	}

	// Verify Ping method works
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := store.Ping(ctx); err != nil {
		t.Fatalf("MetadataStore Ping failed: %v", err)
	}
}

// TestPersistence_Migration_NonDestructiveCopy verifies that legacy shards and database
// are copied non-destructively to the new persistent volume location.
func TestPersistence_Migration_NonDestructiveCopy(t *testing.T) {
	tempDir := t.TempDir()

	legacyRoot := filepath.Join(tempDir, "legacy_shards")
	newRoot := filepath.Join(tempDir, "new_shards")

	legacyDB := filepath.Join(tempDir, "legacy_meta.db")
	newDB := filepath.Join(tempDir, "new_metadata", "dfs_meta.db")

	// Create dummy legacy shard file
	_ = os.MkdirAll(filepath.Join(legacyRoot, "sub"), 0755)
	legacyShardFile := filepath.Join(legacyRoot, "sub", "shard_001.bin")
	_ = os.WriteFile(legacyShardFile, []byte("legacy-shard-data"), 0644)

	// Create dummy legacy DB file
	_ = os.WriteFile(legacyDB, []byte("legacy-db-content"), 0644)
	_ = os.WriteFile(legacyDB+"-wal", []byte("legacy-wal-content"), 0644)

	// Run migration
	migrateLegacyDataIfPresent("node1", legacyRoot, newRoot, legacyDB, newDB)

	// Verify new files exist
	migratedShard := filepath.Join(newRoot, "sub", "shard_001.bin")
	data, err := os.ReadFile(migratedShard)
	if err != nil || string(data) != "legacy-shard-data" {
		t.Fatalf("Shard migration failed or content mismatch: %v", err)
	}

	dbData, err := os.ReadFile(newDB)
	if err != nil || string(dbData) != "legacy-db-content" {
		t.Fatalf("DB migration failed or content mismatch: %v", err)
	}

	walData, err := os.ReadFile(newDB + "-wal")
	if err != nil || string(walData) != "legacy-wal-content" {
		t.Fatalf("WAL companion migration failed: %v", err)
	}

	// Verify that legacy files were NOT deleted (non-destructive)
	if _, err := os.Stat(legacyShardFile); err != nil {
		t.Fatal("Legacy shard file was unexpectedly deleted")
	}
	if _, err := os.Stat(legacyDB); err != nil {
		t.Fatal("Legacy DB file was unexpectedly deleted")
	}
}

// TestHealthChecks_Endpoints verifies that /healthz and /readyz return valid HTTP status codes and JSON payloads.
func TestHealthChecks_Endpoints(t *testing.T) {
	tempDir := t.TempDir()
	dbPath := filepath.Join(tempDir, "dfs_meta.db")
	meta, err := NewMetadataStore(dbPath)
	if err != nil {
		t.Fatalf("Failed to create MetadataStore: %v", err)
	}
	defer meta.Close()

	fs := NewFileServer(FileServerOpts{
		ID:        "node1",
		Meta:      meta,
		Transport: p2p.NewTCPTransport(p2p.TCPTransportOpts{NodeID: "node1", ListenAddr: "127.0.0.1:0"}),
	})

	api := NewAPIServer(":0", fs, meta)

	// 1. Test /healthz (Liveness)
	reqHealthz := httptest.NewRequest("GET", "/healthz", nil)
	wHealthz := httptest.NewRecorder()
	api.handleHealthz(wHealthz, reqHealthz)

	if wHealthz.Code != http.StatusOK {
		t.Fatalf("Expected HTTP 200 for /healthz, got: %d", wHealthz.Code)
	}
	var resHealthz map[string]any
	if err := json.Unmarshal(wHealthz.Body.Bytes(), &resHealthz); err != nil {
		t.Fatalf("Failed to parse /healthz response JSON: %v", err)
	}
	if resHealthz["status"] != "UP" || resHealthz["nodeId"] != "node1" {
		t.Fatalf("Unexpected /healthz response payload: %v", resHealthz)
	}

	// 2. Test /readyz (Readiness)
	reqReadyz := httptest.NewRequest("GET", "/readyz", nil)
	wReadyz := httptest.NewRecorder()
	api.handleReadyz(wReadyz, reqReadyz)

	if wReadyz.Code != http.StatusOK {
		t.Fatalf("Expected HTTP 200 for /readyz, got: %d", wReadyz.Code)
	}
	var resReadyz map[string]any
	if err := json.Unmarshal(wReadyz.Body.Bytes(), &resReadyz); err != nil {
		t.Fatalf("Failed to parse /readyz response JSON: %v", err)
	}
	if resReadyz["status"] != "READY" || resReadyz["nodeId"] != "node1" {
		t.Fatalf("Unexpected /readyz response payload: %v", resReadyz)
	}
}

// TestGracefulShutdown_Lifecycle verifies that APIServer.Shutdown and FileServer.Stop
// cleanly close active HTTP and P2P listeners and database connections.
func TestGracefulShutdown_Lifecycle(t *testing.T) {
	tempDir := t.TempDir()
	dbPath := filepath.Join(tempDir, "dfs_meta.db")
	meta, err := NewMetadataStore(dbPath)
	if err != nil {
		t.Fatalf("Failed to create MetadataStore: %v", err)
	}

	tr := p2p.NewTCPTransport(p2p.TCPTransportOpts{
		NodeID:     "node1",
		ListenAddr: "127.0.0.1:0",
		Decoder:    p2p.DefaultDecoder{},
	})

	fs := NewFileServer(FileServerOpts{
		ID:        "node1",
		Meta:      meta,
		Transport: tr,
	})

	api := NewAPIServer("127.0.0.1:0", fs, meta)

	// Start API server in goroutine
	errCh := make(chan error, 1)
	go func() {
		errCh <- api.Start()
	}()

	// Wait briefly for server startup
	time.Sleep(100 * time.Millisecond)

	// Initiate Graceful Shutdown
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if err := api.Shutdown(ctx); err != nil {
		t.Fatalf("api.Shutdown failed: %v", err)
	}

	// Stop FileServer and close DB
	fs.Stop()
	if err := meta.Close(); err != nil {
		t.Fatalf("meta.Close failed: %v", err)
	}

	// Verify server exited cleanly
	select {
	case err := <-errCh:
		if err != nil && err != http.ErrServerClosed {
			t.Fatalf("Unexpected server exit error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Timeout waiting for server to stop")
	}
}
