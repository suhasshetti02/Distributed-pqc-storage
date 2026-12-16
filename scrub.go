package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"sync"
	"time"
)

type ScrubStatus string

const (
	ScrubIdle       ScrubStatus = "idle"
	ScrubInProgress ScrubStatus = "in_progress"
	ScrubCompleted  ScrubStatus = "completed"
	ScrubCancelled  ScrubStatus = "cancelled"
	ScrubFailed     ScrubStatus = "failed"
)

type ScrubResult struct {
	ID              string      `json:"id"`
	Status          ScrubStatus `json:"status"`
	FilesChecked    int         `json:"filesChecked"`
	ShardsChecked   int         `json:"shardsChecked"`
	CorruptedShards int         `json:"corruptedShards"`
	MissingShards   int         `json:"missingShards"`
	RepairedShards  int         `json:"repairedShards"`
	StartedAt       time.Time   `json:"startedAt"`
	FinishedAt      time.Time   `json:"finishedAt"`
	DurationMs      int64       `json:"durationMs"`
	Error           string      `json:"error,omitempty"`
}

type StorageScrubber struct {
	mu         sync.Mutex
	fs         *FileServer
	meta       *MetadataStore
	recovery   *RecoveryEngine
	cancelFn   context.CancelFunc
	activeJob  *ScrubResult
	lastResult *ScrubResult
}

func NewStorageScrubber(fs *FileServer, meta *MetadataStore, recovery *RecoveryEngine) *StorageScrubber {
	return &StorageScrubber{
		fs:       fs,
		meta:     meta,
		recovery: recovery,
	}
}

func (s *StorageScrubber) Status() ScrubResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.activeJob != nil {
		return *s.activeJob
	}
	if s.lastResult != nil {
		return *s.lastResult
	}
	return ScrubResult{Status: ScrubIdle}
}

func (s *StorageScrubber) Cancel() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.cancelFn != nil {
		s.cancelFn()
		s.cancelFn = nil
		if s.activeJob != nil {
			s.activeJob.Status = ScrubCancelled
		}
		return nil
	}
	return fmt.Errorf("no active scrub job to cancel")
}

// TriggerScrub initiates a storage integrity scrub across all stored objects.
func (s *StorageScrubber) TriggerScrub() (*ScrubResult, error) {
	s.mu.Lock()
	if s.activeJob != nil {
		res := *s.activeJob
		s.mu.Unlock()
		return &res, fmt.Errorf("scrub job %s already in progress", res.ID)
	}

	ctx, cancel := context.WithCancel(context.Background())
	s.cancelFn = cancel

	job := &ScrubResult{
		ID:        fmt.Sprintf("scrub-%d", time.Now().UnixNano()),
		Status:    ScrubInProgress,
		StartedAt: time.Now().UTC(),
	}
	initial := *job
	s.activeJob = &initial
	s.mu.Unlock()

	response := *job
	go s.runScrub(ctx, job)
	return &response, nil
}

func (s *StorageScrubber) runScrub(ctx context.Context, job *ScrubResult) {
	s.fs.operations.RLock()
	defer s.fs.operations.RUnlock()
	startTime := time.Now()
	log.Printf("[SCRUB_JOB %s] Deep background integrity audit started...", job.ID)

	defer func() {
		s.mu.Lock()
		job.FinishedAt = time.Now().UTC()
		job.DurationMs = time.Since(startTime).Milliseconds()
		if job.Status == ScrubInProgress {
			job.Status = ScrubCompleted
		}
		s.lastResult = job
		s.activeJob = nil
		s.cancelFn = nil
		s.mu.Unlock()
		GlobalMetrics.BroadcastEvent("scrub", fmt.Sprintf("Integrity scan %s, %d missing, %d corrupt", job.Status, job.MissingShards, job.CorruptedShards))

		log.Printf("[SCRUB_JOB %s] Completed in %dms. Files: %d, Shards: %d, Corrupt: %d, Missing: %d",
			job.ID, job.DurationMs, job.FilesChecked, job.ShardsChecked, job.CorruptedShards, job.MissingShards)

		// Record in database
		if s.meta != nil {
			_ = s.meta.SaveScrubEvent(*job)
		}

		// If corruption detected, trigger automatic recovery engine
		if job.CorruptedShards > 0 || job.MissingShards > 0 {
			if s.recovery != nil {
				log.Printf("[SCRUB_JOB %s] Triggering automatic recovery rebuild...", job.ID)
				_, _ = s.recovery.TriggerRecovery("")
			}
		}
	}()

	files, err := s.meta.GetAll()
	if err != nil {
		job.Status = ScrubFailed
		job.Error = err.Error()
		return
	}

	for _, f := range files {
		select {
		case <-ctx.Done():
			job.Status = ScrubCancelled
			return
		default:
		}

		s.mu.Lock()
		*s.activeJob = *job
		s.mu.Unlock()
		job.FilesChecked++

		for _, sm := range f.Shards {
			job.ShardsChecked++
			if sm.NodeID == s.fs.ID {
				_, r, err := s.fs.store.Read(s.fs.ID, sm.CID)
				if err != nil {
					job.MissingShards++
					log.Printf("[SCRUB ALERT] Missing shard %d for file %s on node %s: %v", sm.Index, f.Key, sm.NodeID, err)
					continue
				}
				data, err := io.ReadAll(r)
				_ = r.Close()
				if err != nil {
					job.CorruptedShards++
					log.Printf("[SCRUB BIT_ROT] Failed to read shard %d for file %s on node %s: %v", sm.Index, f.Key, sm.NodeID, err)
					continue
				}
				plain, err := decryptData(s.fs.EncKey, data)
				if err != nil {
					job.CorruptedShards++
					log.Printf("[SCRUB BIT_ROT] Corrupted ciphertext in shard %d for file %s on node %s: %v", sm.Index, f.Key, sm.NodeID, err)
					continue
				}
				computedCID := hashKey(string(plain))
				if computedCID != sm.CID {
					job.CorruptedShards++
					log.Printf("[SCRUB BIT_ROT] Corrupted shard %d for file %s on node %s: expected %s, got %s",
						sm.Index, f.Key, sm.NodeID, sm.CID, computedCID)
					continue
				}
			} else {
				data, err := s.fs.GetShard(sm.NodeID, sm.CID)
				if err != nil {
					job.MissingShards++
					log.Printf("[SCRUB ALERT] Missing shard %d for file %s on node %s: %v", sm.Index, f.Key, sm.NodeID, err)
					continue
				}

				// Validate SHA-256 CID hash integrity against bit rot
				computedCID := hashKey(string(data))
				if computedCID != sm.CID {
					job.CorruptedShards++
					log.Printf("[SCRUB BIT_ROT] Corrupted shard %d for file %s on node %s: expected %s, got %s",
						sm.Index, f.Key, sm.NodeID, sm.CID, computedCID)
					continue
				}
			}

			// Gentle throttle to avoid client I/O interference (1ms per shard)
			time.Sleep(1 * time.Millisecond)
		}
	}
}

// StartBackgroundScrubber runs a background scrub on a periodic ticker (e.g. every 1 hour).
func (s *StorageScrubber) StartBackgroundScrubber(interval time.Duration, quitch <-chan struct{}) {
	if interval <= 0 {
		interval = 1 * time.Hour
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-quitch:
			return
		case <-ticker.C:
			_, _ = s.TriggerScrub()
		}
	}
}
