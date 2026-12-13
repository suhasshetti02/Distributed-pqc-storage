package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type ShardMeta struct {
	StripeBytes int64  `json:"stripeBytes,omitempty"`
	Index       int    `json:"index"`
	CID         string `json:"cid"`
	NodeID      string `json:"nodeId"`
}

type FileRecord struct {
	Key            string      `json:"key"`
	CID            string      `json:"cid"`
	OriginalSize   int64       `json:"originalSize"`
	CreatedAt      time.Time   `json:"createdAt"`
	Shards         []ShardMeta `json:"shards"`
	Version        int64       `json:"version"`
	Deleted        bool        `json:"deleted"`
	UpdatedAt      time.Time   `json:"updatedAt"`
	Policy         string      `json:"policy"`
	PoolID         string      `json:"poolId"`
	Tier           string      `json:"tier"`
	AccessCount    int64       `json:"accessCount"`
	LastAccessedAt time.Time   `json:"lastAccessedAt"`
}

type MetadataStore struct {
	db *sql.DB
}

func (m *MetadataStore) Close() error {
	if m.db == nil {
		return nil
	}
	return m.db.Close()
}

func (m *MetadataStore) Ping(ctx context.Context) error {
	if m.db == nil {
		return errors.New("database connection is nil")
	}
	return m.db.PingContext(ctx)
}

func NewMetadataStore(path string) (*MetadataStore, error) {
	cleanPath := path
	if strings.HasPrefix(cleanPath, "file:") {
		cleanPath = strings.TrimPrefix(cleanPath, "file:")
	}
	if idx := strings.Index(cleanPath, "?"); idx != -1 {
		cleanPath = cleanPath[:idx]
	}

	dir := filepath.Dir(cleanPath)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return nil, fmt.Errorf("failed to create metadata directory %s: %w", dir, err)
		}
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// Serialize writes from HTTP and peer gossip through a single SQLite connection.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA busy_timeout=5000"); err != nil {
		_ = db.Close()
		return nil, err
	}
	store := &MetadataStore{db: db}
	if err := store.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func (m *MetadataStore) migrate() error {
	_, err := m.db.Exec(`
CREATE TABLE IF NOT EXISTS files (
  key TEXT PRIMARY KEY,
  cid TEXT NOT NULL,
  original_size INTEGER NOT NULL,
  shards_json TEXT NOT NULL,
  created_at TEXT NOT NULL,
  version INTEGER NOT NULL DEFAULT 1,
  deleted INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL DEFAULT '',
  policy TEXT NOT NULL DEFAULT 'rs-3-2',
  pool_id TEXT NOT NULL DEFAULT 'default',
  tier TEXT NOT NULL DEFAULT 'hot',
  access_count INTEGER NOT NULL DEFAULT 0,
  last_accessed_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_files_cid ON files(cid);

CREATE TABLE IF NOT EXISTS storage_pools (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  logical_capacity INTEGER NOT NULL,
  physical_capacity INTEGER NOT NULL,
  allocated_capacity INTEGER NOT NULL,
  consumed_capacity INTEGER NOT NULL,
  available_capacity INTEGER NOT NULL,
  protection_policy TEXT NOT NULL,
  provisioning_mode TEXT NOT NULL,
  tier TEXT NOT NULL,
  quota INTEGER NOT NULL,
  overcommit_ratio REAL NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS tier_nodes (
  node_id TEXT PRIMARY KEY,
  tier TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS scrub_events (
  id TEXT PRIMARY KEY,
  status TEXT NOT NULL,
  files_checked INTEGER NOT NULL,
  shards_checked INTEGER NOT NULL,
  corrupted_shards INTEGER NOT NULL,
  missing_shards INTEGER NOT NULL,
  repaired_shards INTEGER NOT NULL,
  started_at TEXT NOT NULL,
  finished_at TEXT NOT NULL,
  duration_ms INTEGER NOT NULL,
  error_message TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS object_versions (
  id TEXT PRIMARY KEY,
  file_key TEXT NOT NULL,
  cid TEXT NOT NULL,
  original_size INTEGER NOT NULL,
  shards_json TEXT NOT NULL,
  version INTEGER NOT NULL,
  policy TEXT NOT NULL,
  pool_id TEXT NOT NULL,
  tier TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_obj_versions_key ON object_versions(file_key);

CREATE TABLE IF NOT EXISTS snapshots (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT NOT NULL,
  scope TEXT NOT NULL,
  item_count INTEGER NOT NULL,
  total_size INTEGER NOT NULL,
  manifest_json TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS backup_jobs (
  id TEXT PRIMARY KEY,
  type TEXT NOT NULL,
  target_dir TEXT NOT NULL,
  status TEXT NOT NULL,
  object_count INTEGER NOT NULL,
  total_bytes INTEGER NOT NULL,
  manifest_checksum TEXT NOT NULL,
  started_at TEXT NOT NULL,
  finished_at TEXT NOT NULL,
  duration_ms INTEGER NOT NULL,
  error_message TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS alerts (
  id TEXT PRIMARY KEY,
  fingerprint TEXT NOT NULL,
  severity TEXT NOT NULL,
  category TEXT NOT NULL,
  title TEXT NOT NULL,
  message TEXT NOT NULL,
  status TEXT NOT NULL,
  node_id TEXT NOT NULL DEFAULT '',
  count INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  resolved_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_alerts_fingerprint ON alerts(fingerprint, status);

CREATE TABLE IF NOT EXISTS protection_migrations (
  id TEXT PRIMARY KEY,
  file_key TEXT NOT NULL,
  source_policy TEXT NOT NULL,
  target_policy TEXT NOT NULL,
  status TEXT NOT NULL,
  started_at TEXT NOT NULL,
  finished_at TEXT NOT NULL,
  savings_bytes INTEGER NOT NULL,
  error_message TEXT NOT NULL
);
`)
	if err != nil {
		return err
	}

	// Idempotent column migrations for backward compatibility
	_, _ = m.db.Exec(`ALTER TABLE files ADD COLUMN version INTEGER NOT NULL DEFAULT 1;`)
	_, _ = m.db.Exec(`ALTER TABLE files ADD COLUMN deleted INTEGER NOT NULL DEFAULT 0;`)
	_, _ = m.db.Exec(`ALTER TABLE files ADD COLUMN updated_at TEXT NOT NULL DEFAULT '';`)
	_, _ = m.db.Exec(`ALTER TABLE files ADD COLUMN policy TEXT NOT NULL DEFAULT 'rs-3-2';`)
	_, _ = m.db.Exec(`ALTER TABLE files ADD COLUMN pool_id TEXT NOT NULL DEFAULT 'default';`)
	_, _ = m.db.Exec(`ALTER TABLE files ADD COLUMN tier TEXT NOT NULL DEFAULT 'hot';`)
	_, _ = m.db.Exec(`ALTER TABLE files ADD COLUMN access_count INTEGER NOT NULL DEFAULT 0;`)
	_, _ = m.db.Exec(`ALTER TABLE files ADD COLUMN last_accessed_at TEXT NOT NULL DEFAULT '';`)

	return nil
}

func (m *MetadataStore) UpsertRecord(rec FileRecord) (bool, error) {
	shardsJSON, err := json.Marshal(rec.Shards)
	if err != nil {
		return false, err
	}

	if rec.Version <= 0 {
		rec.Version = 1
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}
	if rec.UpdatedAt.IsZero() {
		rec.UpdatedAt = time.Now().UTC()
	}
	if rec.Policy == "" {
		rec.Policy = "rs-3-2"
	}
	if rec.PoolID == "" {
		rec.PoolID = "default"
	}
	if rec.Tier == "" {
		rec.Tier = "hot"
	}

	deletedInt := 0
	if rec.Deleted {
		deletedInt = 1
	}

	res, err := m.db.Exec(`
INSERT INTO files(key, cid, original_size, shards_json, created_at, version, deleted, updated_at, policy, pool_id, tier, access_count, last_accessed_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(key) DO UPDATE SET
  cid = excluded.cid,
  original_size = excluded.original_size,
  shards_json = excluded.shards_json,
  created_at = excluded.created_at,
  version = excluded.version,
  deleted = excluded.deleted,
  updated_at = excluded.updated_at,
  policy = excluded.policy,
  pool_id = excluded.pool_id,
  tier = excluded.tier,
  access_count = excluded.access_count, last_accessed_at = excluded.last_accessed_at
WHERE excluded.version > files.version 
   OR (excluded.version = files.version AND excluded.updated_at > files.updated_at);
`, rec.Key, rec.CID, rec.OriginalSize, string(shardsJSON),
		rec.CreatedAt.Format(time.RFC3339Nano), rec.Version, deletedInt, rec.UpdatedAt.Format(time.RFC3339Nano),
		rec.Policy, rec.PoolID, rec.Tier, rec.AccessCount, rec.LastAccessedAt.Format(time.RFC3339Nano))
	if err != nil {
		return false, err
	}

	rows, _ := res.RowsAffected()
	return rows > 0, nil
}

func (m *MetadataStore) UpsertFile(key, cid string, originalSize int64, shards []ShardMeta) error {
	var ver int64 = 1
	policy := "rs-3-2"
	poolID := "default"
	tier := "hot"

	existing, err := m.GetByKey(key)
	if err == nil {
		ver = existing.Version + 1
		if existing.Policy != "" {
			policy = existing.Policy
		}
		if existing.PoolID != "" {
			poolID = existing.PoolID
		}
		if existing.Tier != "" {
			tier = existing.Tier
		}
	}

	now := time.Now().UTC()
	rec := FileRecord{
		Key:            key,
		CID:            cid,
		OriginalSize:   originalSize,
		Shards:         shards,
		Version:        ver,
		Policy:         policy,
		PoolID:         poolID,
		Tier:           tier,
		CreatedAt:      now,
		UpdatedAt:      now,
		LastAccessedAt: now,
	}
	_, err = m.UpsertRecord(rec)
	return err
}

func (m *MetadataStore) DeleteFile(key string) error {
	existing, err := m.GetByKey(key)
	if err != nil {
		return err
	}
	existing.Version++
	existing.Deleted = true
	existing.UpdatedAt = time.Now().UTC()
	_, err = m.UpsertRecord(existing)
	return err
}

func (m *MetadataStore) scanFileRecord(row interface{ Scan(...any) error }) (FileRecord, error) {
	var rec FileRecord
	var createdAt, updatedAt, lastAccessedAt, shardsJSON string
	var deletedInt int
	err := row.Scan(&rec.Key, &rec.CID, &rec.OriginalSize, &shardsJSON, &createdAt, &rec.Version, &deletedInt, &updatedAt,
		&rec.Policy, &rec.PoolID, &rec.Tier, &rec.AccessCount, &lastAccessedAt)
	if err != nil {
		return FileRecord{}, err
	}
	rec.Deleted = deletedInt == 1
	rec.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	rec.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
	rec.LastAccessedAt, _ = time.Parse(time.RFC3339Nano, lastAccessedAt)
	if err := json.Unmarshal([]byte(shardsJSON), &rec.Shards); err != nil {
		rec.Shards = []ShardMeta{}
	}
	if rec.Policy == "" {
		rec.Policy = "rs-3-2"
	}
	return rec, nil
}

func (m *MetadataStore) GetByCID(cid string) (*FileRecord, error) {
	row := m.db.QueryRow(`
SELECT key, cid, original_size, shards_json, created_at, version, deleted, updated_at, policy, pool_id, tier, access_count, last_accessed_at 
FROM files WHERE cid = ? AND deleted = 0 LIMIT 1`, cid)
	rec, err := m.scanFileRecord(row)
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

func (m *MetadataStore) GetByKey(key string) (FileRecord, error) {
	row := m.db.QueryRow(`
SELECT key, cid, original_size, shards_json, created_at, version, deleted, updated_at, policy, pool_id, tier, access_count, last_accessed_at 
FROM files WHERE key = ? AND deleted = 0`, key)
	return m.scanFileRecord(row)
}

func (m *MetadataStore) GetAnyByKey(key string) (FileRecord, error) {
	row := m.db.QueryRow(`
SELECT key, cid, original_size, shards_json, created_at, version, deleted, updated_at, policy, pool_id, tier, access_count, last_accessed_at 
FROM files WHERE key = ?`, key)
	return m.scanFileRecord(row)
}

func (m *MetadataStore) List(limit int) ([]FileRecord, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := m.db.Query(`
SELECT key, cid, original_size, shards_json, created_at, version, deleted, updated_at, policy, pool_id, tier, access_count, last_accessed_at 
FROM files WHERE deleted = 0 ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []FileRecord
	for rows.Next() {
		rec, err := m.scanFileRecord(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, rec)
	}
	return result, rows.Err()
}

func (m *MetadataStore) KeyByCID(cid string) (string, error) {
	var key string
	err := m.db.QueryRow(`SELECT key FROM files WHERE cid = ? AND deleted = 0 LIMIT 1`, cid).Scan(&key)
	if err != nil {
		return "", err
	}
	return key, nil
}

func (m *MetadataStore) HasKey(key string) (bool, error) {
	var k string
	err := m.db.QueryRow(`SELECT key FROM files WHERE key = ? AND deleted = 0`, key).Scan(&k)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return false, err
}

func (m *MetadataStore) HasCID(cid string) (bool, error) {
	_, err := m.KeyByCID(cid)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return false, err
}

func (m *MetadataStore) GetAll() ([]FileRecord, error) {
	rows, err := m.db.Query(`
SELECT key, cid, original_size, shards_json, created_at, version, deleted, updated_at, policy, pool_id, tier, access_count, last_accessed_at 
FROM files WHERE deleted = 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []FileRecord
	for rows.Next() {
		rec, err := m.scanFileRecord(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, rec)
	}
	return result, rows.Err()
}

func (m *MetadataStore) GetAllWithTombstones() ([]FileRecord, error) {
	rows, err := m.db.Query(`
SELECT key, cid, original_size, shards_json, created_at, version, deleted, updated_at, policy, pool_id, tier, access_count, last_accessed_at 
FROM files`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []FileRecord
	for rows.Next() {
		rec, err := m.scanFileRecord(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, rec)
	}
	return result, rows.Err()
}

func (m *MetadataStore) GetShardManifest(cid string) ([]ShardMeta, error) {
	var shardsJSON string
	err := m.db.QueryRow("SELECT shards_json FROM files WHERE cid = ? AND deleted = 0", cid).Scan(&shardsJSON)
	if err != nil {
		return nil, err
	}
	var shards []ShardMeta
	err = json.Unmarshal([]byte(shardsJSON), &shards)
	return shards, err
}

func (m *MetadataStore) IncrementAccessCount(key string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := m.db.Exec(`UPDATE files SET access_count = access_count + 1, last_accessed_at = ? WHERE key = ?`, now, key)
	return err
}

// GetAllReferencedShardCIDs returns a set of all shard CIDs referenced by non-deleted files,
// historical object versions, and retained snapshots.
// Used for reference-aware garbage collection.
func (m *MetadataStore) GetAllReferencedShardCIDs() (map[string]bool, error) {
	return m.references(false)
}
func (m *MetadataStore) references(byPlacement bool) (map[string]bool, error) {
	key := func(node, cid string) string {
		if byPlacement && node != "" {
			return node + ":" + cid
		}
		return cid
	}
	files, err := m.GetAll()
	if err != nil {
		return nil, err
	}
	referenced := make(map[string]bool)
	for _, f := range files {
		for _, sm := range f.Shards {
			referenced[key(sm.NodeID, sm.CID)] = true
		}
	}

	rows, err := m.db.Query("SELECT shards_json FROM object_versions UNION ALL SELECT manifest_json FROM snapshots")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var items []struct {
			NodeID string      `json:"nodeId"`
			CID    string      `json:"cid"`
			Shards []ShardMeta `json:"shards"`
		}
		if err := json.Unmarshal([]byte(raw), &items); err != nil {
			return nil, err
		}
		for _, item := range items {
			if item.Shards == nil {
				referenced[key(item.NodeID, item.CID)] = true
			}
			for _, sm := range item.Shards {
				referenced[key(sm.NodeID, sm.CID)] = true
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return referenced, nil
}

// Storage Pools DB methods
func (m *MetadataStore) SavePool(p *StoragePool) error {
	_, err := m.db.Exec(`
INSERT INTO storage_pools(id, name, logical_capacity, physical_capacity, allocated_capacity, consumed_capacity, available_capacity, protection_policy, provisioning_mode, tier, quota, overcommit_ratio, created_at, updated_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
  name = excluded.name,
  logical_capacity = excluded.logical_capacity,
  physical_capacity = excluded.physical_capacity,
  allocated_capacity = excluded.allocated_capacity,
  consumed_capacity = excluded.consumed_capacity,
  available_capacity = excluded.available_capacity,
  protection_policy = excluded.protection_policy,
  provisioning_mode = excluded.provisioning_mode,
  tier = excluded.tier,
  quota = excluded.quota,
  overcommit_ratio = excluded.overcommit_ratio,
  updated_at = excluded.updated_at;
`, p.ID, p.Name, p.LogicalCapacity, p.PhysicalCapacity, p.AllocatedCapacity, p.ConsumedCapacity, p.AvailableCapacity,
		p.ProtectionPolicy, string(p.ProvisioningMode), p.Tier, p.Quota, p.OvercommitRatio,
		p.CreatedAt.Format(time.RFC3339Nano), p.UpdatedAt.Format(time.RFC3339Nano))
	return err
}

func (m *MetadataStore) ListPools() ([]StoragePool, error) {
	rows, err := m.db.Query(`SELECT id, name, logical_capacity, physical_capacity, allocated_capacity, consumed_capacity, available_capacity, protection_policy, provisioning_mode, tier, quota, overcommit_ratio, created_at, updated_at FROM storage_pools`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var pools []StoragePool
	for rows.Next() {
		var p StoragePool
		var mode, createdAt, updatedAt string
		if err := rows.Scan(&p.ID, &p.Name, &p.LogicalCapacity, &p.PhysicalCapacity, &p.AllocatedCapacity, &p.ConsumedCapacity, &p.AvailableCapacity,
			&p.ProtectionPolicy, &mode, &p.Tier, &p.Quota, &p.OvercommitRatio, &createdAt, &updatedAt); err != nil {
			return nil, err
		}
		p.ProvisioningMode = ProvisioningMode(mode)
		p.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		p.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
		pools = append(pools, p)
	}
	return pools, nil
}

// Tier Nodes DB methods
func (m *MetadataStore) SaveNodeTier(nodeID string, tier StorageTier) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := m.db.Exec(`
INSERT INTO tier_nodes(node_id, tier, updated_at) VALUES(?, ?, ?)
ON CONFLICT(node_id) DO UPDATE SET tier = excluded.tier, updated_at = excluded.updated_at;
`, nodeID, string(tier), now)
	return err
}

func (m *MetadataStore) ListNodeTiers() ([]TierNodeConfig, error) {
	rows, err := m.db.Query(`SELECT node_id, tier, updated_at FROM tier_nodes`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []TierNodeConfig
	for rows.Next() {
		var c TierNodeConfig
		var tier, updated string
		if err := rows.Scan(&c.NodeID, &tier, &updated); err != nil {
			return nil, err
		}
		c.Tier = StorageTier(tier)
		c.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		list = append(list, c)
	}
	return list, nil
}

// Scrub Events DB methods
func (m *MetadataStore) SaveScrubEvent(res ScrubResult) error {
	_, err := m.db.Exec(`
INSERT INTO scrub_events(id, status, files_checked, shards_checked, corrupted_shards, missing_shards, repaired_shards, started_at, finished_at, duration_ms, error_message)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET status = excluded.status, finished_at = excluded.finished_at;
`, res.ID, string(res.Status), res.FilesChecked, res.ShardsChecked, res.CorruptedShards, res.MissingShards, res.RepairedShards,
		res.StartedAt.Format(time.RFC3339Nano), res.FinishedAt.Format(time.RFC3339Nano), res.DurationMs, res.Error)
	return err
}

func (m *MetadataStore) ListScrubEvents(limit int) ([]ScrubResult, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := m.db.Query(`SELECT id, status, files_checked, shards_checked, corrupted_shards, missing_shards, repaired_shards, started_at, finished_at, duration_ms, error_message FROM scrub_events ORDER BY started_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []ScrubResult
	for rows.Next() {
		var s ScrubResult
		var status, started, finished string
		if err := rows.Scan(&s.ID, &status, &s.FilesChecked, &s.ShardsChecked, &s.CorruptedShards, &s.MissingShards, &s.RepairedShards,
			&started, &finished, &s.DurationMs, &s.Error); err != nil {
			return nil, err
		}
		s.Status = ScrubStatus(status)
		s.StartedAt, _ = time.Parse(time.RFC3339Nano, started)
		s.FinishedAt, _ = time.Parse(time.RFC3339Nano, finished)
		list = append(list, s)
	}
	return list, nil
}

// Phase 4 Types and DB Operations

type ObjectVersion struct {
	ID           string      `json:"id"`
	FileKey      string      `json:"fileKey"`
	CID          string      `json:"cid"`
	OriginalSize int64       `json:"originalSize"`
	Shards       []ShardMeta `json:"shards"`
	Version      int64       `json:"version"`
	Policy       string      `json:"policy"`
	PoolID       string      `json:"poolId"`
	Tier         string      `json:"tier"`
	CreatedAt    time.Time   `json:"createdAt"`
}

type SnapshotItem struct {
	Key          string      `json:"key"`
	CID          string      `json:"cid"`
	OriginalSize int64       `json:"originalSize"`
	Version      int64       `json:"version"`
	Shards       []ShardMeta `json:"shards"`
	Policy       string      `json:"policy"`
	PoolID       string      `json:"poolId"`
	Tier         string      `json:"tier"`
}

type SnapshotRecord struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Scope       string         `json:"scope"`
	ItemCount   int            `json:"itemCount"`
	TotalSize   int64          `json:"totalSize"`
	Items       []SnapshotItem `json:"items"`
	CreatedAt   time.Time      `json:"createdAt"`
}

type BackupRecord struct {
	ID               string    `json:"id"`
	Type             string    `json:"type"` // "full" | "incremental"
	TargetDir        string    `json:"targetDir"`
	Status           string    `json:"status"` // "in_progress" | "completed" | "failed"
	ObjectCount      int       `json:"objectCount"`
	TotalBytes       int64     `json:"totalBytes"`
	ManifestChecksum string    `json:"manifestChecksum"`
	StartedAt        time.Time `json:"startedAt"`
	FinishedAt       time.Time `json:"finishedAt"`
	DurationMs       int64     `json:"durationMs"`
	Error            string    `json:"error,omitempty"`
}

type AlertRecord struct {
	ID          string    `json:"id"`
	Fingerprint string    `json:"fingerprint"`
	Severity    string    `json:"severity"` // "critical" | "warning" | "info"
	Category    string    `json:"category"` // "node" | "protection" | "capacity" | "corruption" | "backup" | "security"
	Title       string    `json:"title"`
	Message     string    `json:"message"`
	Status      string    `json:"status"` // "active" | "acknowledged" | "resolved"
	NodeID      string    `json:"nodeId,omitempty"`
	Count       int       `json:"count"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
	ResolvedAt  time.Time `json:"resolvedAt,omitempty"`
}

type ProtectionMigrationRecord struct {
	ID           string    `json:"id"`
	FileKey      string    `json:"fileKey"`
	SourcePolicy string    `json:"sourcePolicy"`
	TargetPolicy string    `json:"targetPolicy"`
	Status       string    `json:"status"` // "in_progress" | "completed" | "failed"
	StartedAt    time.Time `json:"startedAt"`
	FinishedAt   time.Time `json:"finishedAt"`
	SavingsBytes int64     `json:"savingsBytes"`
	Error        string    `json:"error,omitempty"`
}

// Object Versioning DB Methods
func (m *MetadataStore) SaveObjectVersion(ov ObjectVersion) error {
	shardsJSON, err := json.Marshal(ov.Shards)
	if err != nil {
		return err
	}
	now := ov.CreatedAt.Format(time.RFC3339Nano)
	_, err = m.db.Exec(`
INSERT INTO object_versions(id, file_key, cid, original_size, shards_json, version, policy, pool_id, tier, created_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
`, ov.ID, ov.FileKey, ov.CID, ov.OriginalSize, string(shardsJSON), ov.Version, ov.Policy, ov.PoolID, ov.Tier, now)
	return err
}

func (m *MetadataStore) ListObjectVersions(fileKey string) ([]ObjectVersion, error) {
	rows, err := m.db.Query(`
SELECT id, file_key, cid, original_size, shards_json, version, policy, pool_id, tier, created_at
FROM object_versions WHERE file_key = ? ORDER BY version DESC
`, fileKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []ObjectVersion
	for rows.Next() {
		var v ObjectVersion
		var shardsJSON, createdAt string
		if err := rows.Scan(&v.ID, &v.FileKey, &v.CID, &v.OriginalSize, &shardsJSON, &v.Version, &v.Policy, &v.PoolID, &v.Tier, &createdAt); err != nil {
			return nil, err
		}
		v.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		_ = json.Unmarshal([]byte(shardsJSON), &v.Shards)
		list = append(list, v)
	}
	return list, nil
}

// Snapshot DB Methods
func (m *MetadataStore) SaveSnapshot(snap SnapshotRecord) error {
	manifestJSON, err := json.Marshal(snap.Items)
	if err != nil {
		return err
	}
	now := snap.CreatedAt.Format(time.RFC3339Nano)
	_, err = m.db.Exec(`
INSERT INTO snapshots(id, name, description, scope, item_count, total_size, manifest_json, created_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET name = excluded.name, description = excluded.description;
`, snap.ID, snap.Name, snap.Description, snap.Scope, snap.ItemCount, snap.TotalSize, string(manifestJSON), now)
	return err
}

func (m *MetadataStore) ListSnapshots() ([]SnapshotRecord, error) {
	rows, err := m.db.Query(`
SELECT id, name, description, scope, item_count, total_size, manifest_json, created_at
FROM snapshots ORDER BY created_at DESC
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []SnapshotRecord
	for rows.Next() {
		var s SnapshotRecord
		var manifestJSON, createdAt string
		if err := rows.Scan(&s.ID, &s.Name, &s.Description, &s.Scope, &s.ItemCount, &s.TotalSize, &manifestJSON, &createdAt); err != nil {
			return nil, err
		}
		s.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		_ = json.Unmarshal([]byte(manifestJSON), &s.Items)
		list = append(list, s)
	}
	return list, nil
}

func (m *MetadataStore) GetSnapshot(id string) (*SnapshotRecord, error) {
	var s SnapshotRecord
	var manifestJSON, createdAt string
	row := m.db.QueryRow(`
SELECT id, name, description, scope, item_count, total_size, manifest_json, created_at
FROM snapshots WHERE id = ?
`, id)
	if err := row.Scan(&s.ID, &s.Name, &s.Description, &s.Scope, &s.ItemCount, &s.TotalSize, &manifestJSON, &createdAt); err != nil {
		return nil, err
	}
	s.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	_ = json.Unmarshal([]byte(manifestJSON), &s.Items)
	return &s, nil
}

func (m *MetadataStore) DeleteSnapshot(id string) error {
	_, err := m.db.Exec(`DELETE FROM snapshots WHERE id = ?`, id)
	return err
}

// Backup DB Methods
func (m *MetadataStore) SaveBackupJob(job BackupRecord) error {
	_, err := m.db.Exec(`
INSERT INTO backup_jobs(id, type, target_dir, status, object_count, total_bytes, manifest_checksum, started_at, finished_at, duration_ms, error_message)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
  status = excluded.status,
  object_count = excluded.object_count,
  total_bytes = excluded.total_bytes,
  manifest_checksum = excluded.manifest_checksum,
  finished_at = excluded.finished_at,
  duration_ms = excluded.duration_ms,
  error_message = excluded.error_message;
`, job.ID, job.Type, job.TargetDir, job.Status, job.ObjectCount, job.TotalBytes, job.ManifestChecksum,
		job.StartedAt.Format(time.RFC3339Nano), job.FinishedAt.Format(time.RFC3339Nano), job.DurationMs, job.Error)
	return err
}

func (m *MetadataStore) ListBackupJobs(limit int) ([]BackupRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := m.db.Query(`
SELECT id, type, target_dir, status, object_count, total_bytes, manifest_checksum, started_at, finished_at, duration_ms, error_message
FROM backup_jobs ORDER BY started_at DESC LIMIT ?
`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []BackupRecord
	for rows.Next() {
		var b BackupRecord
		var started, finished string
		if err := rows.Scan(&b.ID, &b.Type, &b.TargetDir, &b.Status, &b.ObjectCount, &b.TotalBytes, &b.ManifestChecksum,
			&started, &finished, &b.DurationMs, &b.Error); err != nil {
			return nil, err
		}
		b.StartedAt, _ = time.Parse(time.RFC3339Nano, started)
		b.FinishedAt, _ = time.Parse(time.RFC3339Nano, finished)
		list = append(list, b)
	}
	return list, nil
}

func (m *MetadataStore) GetBackupJob(id string) (*BackupRecord, error) {
	var b BackupRecord
	var started, finished string
	row := m.db.QueryRow(`
SELECT id, type, target_dir, status, object_count, total_bytes, manifest_checksum, started_at, finished_at, duration_ms, error_message
FROM backup_jobs WHERE id = ?
`, id)
	if err := row.Scan(&b.ID, &b.Type, &b.TargetDir, &b.Status, &b.ObjectCount, &b.TotalBytes, &b.ManifestChecksum,
		&started, &finished, &b.DurationMs, &b.Error); err != nil {
		return nil, err
	}
	b.StartedAt, _ = time.Parse(time.RFC3339Nano, started)
	b.FinishedAt, _ = time.Parse(time.RFC3339Nano, finished)
	return &b, nil
}

// Alert DB Methods
func (m *MetadataStore) SaveAlert(a AlertRecord) (AlertRecord, error) {
	now := time.Now().UTC()
	var existingID string
	var existingCount int
	err := m.db.QueryRow(`SELECT id, count FROM alerts WHERE fingerprint = ? AND status = 'active'`, a.Fingerprint).Scan(&existingID, &existingCount)
	if err == nil {
		// Suppress duplicate alert, increment count
		_, _ = m.db.Exec(`UPDATE alerts SET count = count + 1, updated_at = ? WHERE id = ?`, now.Format(time.RFC3339Nano), existingID)
		a.ID = existingID
		a.Count = existingCount + 1
		a.UpdatedAt = now
		return a, nil
	}

	a.ID = fmt.Sprintf("alert-%d", now.UnixNano())
	a.Count = 1
	a.CreatedAt = now
	a.UpdatedAt = now
	a.Status = "active"

	_, err = m.db.Exec(`
INSERT INTO alerts(id, fingerprint, severity, category, title, message, status, node_id, count, created_at, updated_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
`, a.ID, a.Fingerprint, a.Severity, a.Category, a.Title, a.Message, a.Status, a.NodeID, a.Count,
		a.CreatedAt.Format(time.RFC3339Nano), a.UpdatedAt.Format(time.RFC3339Nano))
	return a, err
}

func (m *MetadataStore) ListAlerts(status string, limit int) ([]AlertRecord, error) {
	if limit <= 0 {
		limit = 100
	}
	query := `SELECT id, fingerprint, severity, category, title, message, status, node_id, count, created_at, updated_at, resolved_at FROM alerts`
	var rows *sql.Rows
	var err error

	if status != "" && status != "all" {
		query += ` WHERE status = ? ORDER BY updated_at DESC LIMIT ?`
		rows, err = m.db.Query(query, status, limit)
	} else {
		query += ` ORDER BY updated_at DESC LIMIT ?`
		rows, err = m.db.Query(query, limit)
	}

	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []AlertRecord
	for rows.Next() {
		var a AlertRecord
		var createdAt, updatedAt, resolvedAt string
		if err := rows.Scan(&a.ID, &a.Fingerprint, &a.Severity, &a.Category, &a.Title, &a.Message,
			&a.Status, &a.NodeID, &a.Count, &createdAt, &updatedAt, &resolvedAt); err != nil {
			return nil, err
		}
		a.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		a.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
		a.ResolvedAt, _ = time.Parse(time.RFC3339Nano, resolvedAt)
		list = append(list, a)
	}
	return list, nil
}

func (m *MetadataStore) AcknowledgeAlert(id string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := m.db.Exec(`UPDATE alerts SET status = 'acknowledged', updated_at = ? WHERE id = ?`, now, id)
	return err
}

func (m *MetadataStore) ResolveAlert(id string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := m.db.Exec(`UPDATE alerts SET status = 'resolved', updated_at = ?, resolved_at = ? WHERE id = ?`, now, now, id)
	return err
}

// Protection Migration DB Methods
func (m *MetadataStore) SaveProtectionMigration(pm ProtectionMigrationRecord) error {
	_, err := m.db.Exec(`
INSERT INTO protection_migrations(id, file_key, source_policy, target_policy, status, started_at, finished_at, savings_bytes, error_message)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
  status = excluded.status,
  finished_at = excluded.finished_at,
  savings_bytes = excluded.savings_bytes,
  error_message = excluded.error_message;
`, pm.ID, pm.FileKey, pm.SourcePolicy, pm.TargetPolicy, pm.Status,
		pm.StartedAt.Format(time.RFC3339Nano), pm.FinishedAt.Format(time.RFC3339Nano), pm.SavingsBytes, pm.Error)
	return err
}

func (m *MetadataStore) ListProtectionMigrations(limit int) ([]ProtectionMigrationRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := m.db.Query(`
SELECT id, file_key, source_policy, target_policy, status, started_at, finished_at, savings_bytes, error_message
FROM protection_migrations ORDER BY started_at DESC LIMIT ?
`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]ProtectionMigrationRecord, 0)
	for rows.Next() {
		var pm ProtectionMigrationRecord
		var started, finished string
		if err := rows.Scan(&pm.ID, &pm.FileKey, &pm.SourcePolicy, &pm.TargetPolicy, &pm.Status,
			&started, &finished, &pm.SavingsBytes, &pm.Error); err != nil {
			return nil, err
		}
		pm.StartedAt, _ = time.Parse(time.RFC3339Nano, started)
		pm.FinishedAt, _ = time.Parse(time.RFC3339Nano, finished)
		list = append(list, pm)
	}
	return list, nil
}
