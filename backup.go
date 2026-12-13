package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type DRStatus struct {
	LastBackupTime       time.Time `json:"lastBackupTime"`
	RPOMinutes           float64   `json:"rpoMinutes"`
	LastRTOMs            int64     `json:"lastRtoMs"`
	BackupCount          int       `json:"backupCount"`
	TotalBackupBytes     int64     `json:"totalBackupBytes"`
	DisasterRecoveryMode string    `json:"disasterRecoveryMode"`
}

type BackupManifest struct {
	BaseID           string            `json:"baseId,omitempty"`
	Reused           int               `json:"reusedShards,omitempty"`
	BackupID         string            `json:"backupId"`
	Type             string            `json:"type"`
	Timestamp        time.Time         `json:"timestamp"`
	Files            []FileRecord      `json:"files"`
	ShardChecksums   map[string]string `json:"shardChecksums"` // shard CID -> sha256 of encrypted blob
	ClusterNodeCount int               `json:"clusterNodeCount"`
	Note             string            `json:"note"`
}

type BackupEngine struct {
	mu        sync.Mutex
	fs        *FileServer
	meta      *MetadataStore
	backupDir string
	lastRTOMs int64
}

func NewBackupEngine(fs *FileServer, meta *MetadataStore) *BackupEngine {
	backupDir := os.Getenv("DFS_BACKUP_DIR")
	if backupDir == "" {
		backupDir = filepath.Join(".", "backups")
	}
	_ = os.MkdirAll(backupDir, 0755)

	return &BackupEngine{
		fs:        fs,
		meta:      meta,
		backupDir: backupDir,
	}
}

// CreateBackup writes a full archive to the configured backup directory.
func (be *BackupEngine) CreateBackup(backupType string) (*BackupRecord, error) {
	if backupType != "full" && backupType != "incremental" {
		return nil, fmt.Errorf("invalid backup type")
	}
	be.mu.Lock()
	defer be.mu.Unlock()

	var base BackupManifest
	if backupType == "incremental" {
		jobs, err := be.meta.ListBackupJobs(100)
		if err != nil {
			return nil, err
		}
		for _, job := range jobs {
			if job.Status != "completed" {
				continue
			}
			if err := be.VerifyBackup(job.ID); err != nil {
				return nil, err
			}
			raw, err := os.ReadFile(filepath.Join(be.backupDir, job.ID, "backup_manifest.json"))
			if err != nil {
				return nil, err
			}
			if err = json.Unmarshal(raw, &base); err != nil {
				return nil, err
			}
			break
		}
		if base.BackupID == "" {
			return nil, fmt.Errorf("create a full backup first")
		}
	}
	startTime := time.Now()
	now := startTime.UTC()
	backupID := fmt.Sprintf("backup-%s-%d", backupType, now.UnixNano())
	targetDir := filepath.Join(be.backupDir, backupID)
	shardsSubdir := filepath.Join(targetDir, "shards")

	if err := os.MkdirAll(shardsSubdir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create backup directory: %w", err)
	}

	record := BackupRecord{
		ID:        backupID,
		Type:      backupType,
		TargetDir: targetDir,
		Status:    "in_progress",
		StartedAt: now,
	}
	if err := be.meta.SaveBackupJob(record); err != nil {
		return nil, err
	}

	// Fetch all files from live metadata
	files, err := be.meta.GetAll()
	if err != nil {
		record.Status = "failed"
		record.FinishedAt = time.Now().UTC()
		record.Error = fmt.Sprintf("failed to fetch files: %v", err)
		_ = be.meta.SaveBackupJob(record)
		return &record, err
	}

	manifest := BackupManifest{
		BaseID:           base.BackupID,
		BackupID:         backupID,
		Type:             backupType,
		Timestamp:        now,
		Files:            files,
		ShardChecksums:   make(map[string]string),
		ClusterNodeCount: len(be.fs.Peers()) + 1,
		Note:             "Encrypted backup. Master keys are NOT stored in backup manifests and must be retained securely out-of-band.",
	}

	var totalBytes int64
	for _, f := range files {
		for _, sm := range f.Shards {
			if _, exists := manifest.ShardChecksums[sm.CID]; exists {
				continue // deduplicated shard in backup
			}

			// Hard links share immutable encrypted blobs and survive base retention.
			if checksum, ok := base.ShardChecksums[sm.CID]; ok {
				source := filepath.Join(be.backupDir, base.BackupID, "shards", sm.CID)
				if err := os.Link(source, filepath.Join(shardsSubdir, sm.CID)); err != nil {
					record.Status = "failed"
					record.Error = err.Error()
					record.FinishedAt = time.Now().UTC()
					_ = be.meta.SaveBackupJob(record)
					return &record, err
				}
				manifest.ShardChecksums[sm.CID] = checksum
				manifest.Reused++
				continue
			}
			// Read shard ciphertext from cluster
			var rawCiphertext []byte
			if sm.NodeID == be.fs.ID {
				_, r, err := be.fs.store.Read(be.fs.ID, sm.CID)
				if err == nil {
					rawCiphertext, _ = io.ReadAll(r)
					_ = r.Close()
				}
			} else {
				// Re-encrypt from GetShard if remote
				plain, err := be.fs.GetShard(sm.NodeID, sm.CID)
				if err == nil {
					enc, err := EncryptData(be.fs.EncKey, plain)
					if err == nil {
						rawCiphertext = enc
					}
				}
			}

			if plain, err := decryptData(be.fs.EncKey, rawCiphertext); err == nil && CIDFromBytes(plain) == sm.CID {
				shardPath := filepath.Join(shardsSubdir, sm.CID)
				if err := os.WriteFile(shardPath, rawCiphertext, 0644); err == nil {
					h := sha256.Sum256(rawCiphertext)
					manifest.ShardChecksums[sm.CID] = hex.EncodeToString(h[:])
					totalBytes += int64(len(rawCiphertext))
				}
			}
		}
	}

	for _, f := range files {
		for _, shard := range f.Shards {
			if manifest.ShardChecksums[shard.CID] == "" {
				record.Status = "failed"
				record.Error = "missing backup shard " + shard.CID
				record.FinishedAt = time.Now().UTC()
				_ = be.meta.SaveBackupJob(record)
				return &record, fmt.Errorf("%s", record.Error)
			}
		}
	}
	// Write Backup Manifest
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		record.Status = "failed"
		record.FinishedAt = time.Now().UTC()
		record.Error = fmt.Sprintf("manifest encoding failed: %v", err)
		_ = be.meta.SaveBackupJob(record)
		return &record, err
	}

	manifestPath := filepath.Join(targetDir, "backup_manifest.json")
	if err := os.WriteFile(manifestPath, manifestBytes, 0644); err != nil {
		record.Status = "failed"
		record.FinishedAt = time.Now().UTC()
		record.Error = fmt.Sprintf("writing manifest failed: %v", err)
		_ = be.meta.SaveBackupJob(record)
		return &record, err
	}

	manifestHash := sha256.Sum256(manifestBytes)
	record.ManifestChecksum = hex.EncodeToString(manifestHash[:])
	record.ObjectCount = len(files)
	record.TotalBytes = totalBytes
	record.Status = "completed"
	record.FinishedAt = time.Now().UTC()
	record.DurationMs = time.Since(startTime).Milliseconds()
	if err := be.meta.SaveBackupJob(record); err != nil {
		return nil, err
	}

	// Enforce Retention Policy: Keep last 10 backups, prevent deletion of last valid backup
	be.enforceRetention()

	log.Printf("[BACKUP] Created %s backup %s: %d objects, %d bytes in %dms (Manifest SHA-256: %s)",
		backupType, backupID, len(files), totalBytes, record.DurationMs, record.ManifestChecksum[:16])

	return &record, nil
}

// VerifyBackup checks SHA-256 checksums of all backed-up shard files against the manifest.
func (be *BackupEngine) VerifyBackup(backupID string) error {
	backupID = filepath.Base(filepath.Clean(backupID))
	if backupID == "." || backupID == "/" || backupID == "\\" || strings.Contains(backupID, "..") {
		return fmt.Errorf("invalid backup ID")
	}
	targetDir := filepath.Join(be.backupDir, backupID)
	manifestPath := filepath.Join(targetDir, "backup_manifest.json")

	manifestBytes, err := os.ReadFile(manifestPath)
	if err != nil {
		return fmt.Errorf("backup manifest not found: %w", err)
	}

	job, err := be.meta.GetBackupJob(backupID)
	if err != nil || job.Status != "completed" || fmt.Sprintf("%x", sha256.Sum256(manifestBytes)) != job.ManifestChecksum {
		return fmt.Errorf("backup manifest checksum or job status invalid")
	}
	var manifest BackupManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return fmt.Errorf("corrupted backup manifest: %w", err)
	}

	shardsSubdir := filepath.Join(targetDir, "shards")
	if manifest.BackupID != backupID {
		return fmt.Errorf("backup identity mismatch")
	}
	for _, file := range manifest.Files {
		for _, shard := range file.Shards {
			if manifest.ShardChecksums[shard.CID] == "" {
				return fmt.Errorf("incomplete manifest")
			}
		}
	}
	for cid, expectedHash := range manifest.ShardChecksums {
		if _, err := hex.DecodeString(cid); err != nil || len(cid) != 64 {
			return fmt.Errorf("invalid shard identifier")
		}
		shardPath := filepath.Join(shardsSubdir, cid)
		data, err := os.ReadFile(shardPath)
		if err != nil {
			return fmt.Errorf("missing backup shard %s: %w", cid, err)
		}
		plain, err := decryptData(be.fs.EncKey, data)
		if err != nil || CIDFromBytes(plain) != cid {
			return fmt.Errorf("invalid backup ciphertext %s", cid)
		}
		actualHash := sha256.Sum256(data)
		actualHex := hex.EncodeToString(actualHash[:])
		if actualHex != expectedHash {
			return fmt.Errorf("checksum mismatch on backup shard %s: expected %s, got %s",
				cid, expectedHash, actualHex)
		}
	}

	return nil
}

// RestoreBackup restores objects and metadata from an independent backup.
func (be *BackupEngine) RestoreBackup(backupID string) error {
	be.mu.Lock()
	defer be.mu.Unlock()

	backupID = filepath.Base(filepath.Clean(backupID))
	if backupID == "." || backupID == "/" || backupID == "\\" || strings.Contains(backupID, "..") {
		return fmt.Errorf("invalid backup ID")
	}

	startTime := time.Now()
	if err := be.VerifyBackup(backupID); err != nil {
		return fmt.Errorf("backup verification failed before restore: %w", err)
	}

	targetDir := filepath.Join(be.backupDir, backupID)
	manifestPath := filepath.Join(targetDir, "backup_manifest.json")
	manifestBytes, _ := os.ReadFile(manifestPath)

	var manifest BackupManifest
	_ = json.Unmarshal(manifestBytes, &manifest)

	shardsSubdir := filepath.Join(targetDir, "shards")
	now := time.Now().UTC()

	// Restore shards into local cluster store and restore file manifests
	for _, f := range manifest.Files {
		existing, err := be.meta.GetAnyByKey(f.Key)
		var nextVer int64 = 1
		if err == nil {
			nextVer = existing.Version + 1
		}

		for _, sm := range f.Shards {
			shardPath := filepath.Join(shardsSubdir, sm.CID)
			shardData, err := os.ReadFile(shardPath)
			if err != nil {
				return err
			}
			if err := be.fs.StoreShard(sm.NodeID, sm.CID, bytes.NewReader(shardData)); err != nil {
				return err
			}
		}

		f.Version = nextVer
		f.Deleted = false
		f.UpdatedAt = now
		if applied, err := be.meta.UpsertRecord(f); err != nil || !applied {
			return fmt.Errorf("could not restore metadata for %q", f.Key)
		}
		go be.fs.BroadcastMetadata(f)
	}

	be.lastRTOMs = time.Since(startTime).Milliseconds()
	log.Printf("[DISASTER_RECOVERY] Restored from backup %s in %dms (%d objects)",
		backupID, be.lastRTOMs, len(manifest.Files))

	return nil
}

// enforceRetention retains the last 10 backups, ensuring at least 1 backup is never deleted.
func (be *BackupEngine) enforceRetention() {
	jobs, err := be.meta.ListBackupJobs(100)
	if err != nil || len(jobs) <= 10 {
		return
	}

	// Jobs are ordered by started_at DESC
	for i := 10; i < len(jobs); i++ {
		id := jobs[i].ID
		if strings.HasPrefix(id, "backup-") && filepath.Base(id) == id {
			oldDir := filepath.Join(be.backupDir, id)
			if filepath.Clean(jobs[i].TargetDir) == oldDir && os.RemoveAll(oldDir) == nil {
				jobs[i].Status = "expired"
				_ = be.meta.SaveBackupJob(jobs[i])
			}
		}
	}
}

func (be *BackupEngine) GetDRStatus() (*DRStatus, error) {
	be.mu.Lock()
	defer be.mu.Unlock()
	jobs, err := be.meta.ListBackupJobs(50)
	if err != nil {
		return nil, err
	}

	var lastTime time.Time
	var totalBytes int64
	completedCount := 0

	for _, j := range jobs {
		if j.Status == "completed" {
			completedCount++
			totalBytes += j.TotalBytes
			if j.FinishedAt.After(lastTime) {
				lastTime = j.FinishedAt
			}
		}
	}

	var rpoMinutes float64
	if !lastTime.IsZero() {
		rpoMinutes = time.Since(lastTime).Minutes()
	}

	return &DRStatus{
		LastBackupTime:       lastTime,
		RPOMinutes:           rpoMinutes,
		LastRTOMs:            be.lastRTOMs,
		BackupCount:          completedCount,
		TotalBackupBytes:     totalBytes,
		DisasterRecoveryMode: "Logical Local Isolation (Multi-Volume / Isolated Directory)",
	}, nil
}
