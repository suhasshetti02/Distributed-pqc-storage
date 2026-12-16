package main

import (
	"bytes"
	"fmt"
	"log"
	"sync"
	"time"
)

type RecoveryJobStatus string

const (
	RecoveryIdle       RecoveryJobStatus = "idle"
	RecoveryInProgress RecoveryJobStatus = "in_progress"
	RecoveryCompleted  RecoveryJobStatus = "completed"
	RecoveryFailed     RecoveryJobStatus = "failed"
)

type RecoveryJob struct {
	ID                  string            `json:"id"`
	Status              RecoveryJobStatus `json:"status"`
	FailedNodeID        string            `json:"failedNodeId"`
	SpareNodeID         string            `json:"spareNodeId"`
	FilesChecked        int               `json:"filesChecked"`
	FilesRepaired       int               `json:"filesRepaired"`
	ShardsRebuilt       int               `json:"shardsRebuilt"`
	BytesRebuilt        int64             `json:"bytesRebuilt"`
	RemainingRedundancy string            `json:"remainingRedundancy"`
	StartedAt           time.Time         `json:"startedAt"`
	FinishedAt          time.Time         `json:"finishedAt"`
	DurationMs          int64             `json:"durationMs"`
	Error               string            `json:"error,omitempty"`
}

type RecoveryEngine struct {
	mu            sync.Mutex
	fs            *FileServer
	meta          *MetadataStore
	standbySpares map[string]bool // map of nodeID -> true if standby spare
	activeJob     *RecoveryJob
	lastJob       *RecoveryJob
}

func NewRecoveryEngine(fs *FileServer, meta *MetadataStore) *RecoveryEngine {
	re := &RecoveryEngine{
		fs:            fs,
		meta:          meta,
		standbySpares: make(map[string]bool),
	}
	// By default, node6 is designated as the Standby Hot Spare
	re.standbySpares["node6"] = true

	return re
}

func (re *RecoveryEngine) IsStandbySpare(nodeID string) bool {
	re.mu.Lock()
	defer re.mu.Unlock()
	return re.standbySpares[nodeID]
}

func (re *RecoveryEngine) ActivateSpare(nodeID string) error {
	re.mu.Lock()
	defer re.mu.Unlock()

	if !re.standbySpares[nodeID] {
		return fmt.Errorf("node %q is not a standby spare", nodeID)
	}

	delete(re.standbySpares, nodeID)
	log.Printf("[HOT_SPARE] Standby node %s activated into active cluster mesh", nodeID)
	return nil
}

func (re *RecoveryEngine) StandbySpares() []string {
	re.mu.Lock()
	defer re.mu.Unlock()

	var list []string
	for id := range re.standbySpares {
		list = append(list, id)
	}
	return list
}

func (re *RecoveryEngine) Status() RecoveryJob {
	re.mu.Lock()
	defer re.mu.Unlock()

	if re.activeJob != nil {
		return *re.activeJob
	}
	if re.lastJob != nil {
		return *re.lastJob
	}
	return RecoveryJob{Status: RecoveryIdle}
}

// TriggerRecovery initiates an asynchronous rebuild of missing or degraded shards.
func (re *RecoveryEngine) TriggerRecovery(failedNode string) (*RecoveryJob, error) {
	if re.fs.demoWaiting() {
		return nil, fmt.Errorf("demo countdown active")
	}
	re.mu.Lock()
	if re.activeJob != nil && re.activeJob.Status == RecoveryInProgress {
		jobCopy := *re.activeJob
		re.mu.Unlock()
		return &jobCopy, fmt.Errorf("a recovery job is already in progress (job %s)", jobCopy.ID)
	}

	job := &RecoveryJob{
		ID:                  fmt.Sprintf("recov-%d", time.Now().UnixNano()),
		Status:              RecoveryInProgress,
		FailedNodeID:        failedNode,
		RemainingRedundancy: "100%",
		StartedAt:           time.Now().UTC(),
	}
	initial := *job
	re.activeJob = &initial
	re.mu.Unlock()

	response := *job
	go re.runRecovery(job)
	return &response, nil
}

func (re *RecoveryEngine) runRecovery(job *RecoveryJob) {
	re.fs.operations.Lock()
	defer re.fs.operations.Unlock()
	if re.fs.lab != nil {
		_, back := re.fs.getPeer(job.FailedNodeID)
		if back || re.fs.demoWaiting() {
			re.mu.Lock()
			re.activeJob = nil
			re.mu.Unlock()
			re.fs.lab.add(labEvent{Kind: "cancelled", Node: job.FailedNodeID})
			return
		}
	}
	startTime := time.Now()
	re.fs.lab.add(labEvent{Kind: "start", Job: job.ID, Node: job.FailedNodeID})
	GlobalMetrics.BroadcastEvent("recovery", "Repair started for "+job.FailedNodeID)
	log.Printf("[RECOVERY_JOB %s] Started rebuild for failed node %s...", job.ID, job.FailedNodeID)

	defer func() {
		re.mu.Lock()
		job.FinishedAt = time.Now().UTC()
		job.DurationMs = time.Since(startTime).Milliseconds()
		if job.Status == RecoveryInProgress {
			job.Status = RecoveryCompleted
		}
		re.lastJob = job
		re.activeJob = nil
		re.mu.Unlock()
		kind := "finished"
		if job.Status == RecoveryFailed {
			kind = "failed"
		} else if job.RemainingRedundancy == "DEGRADED" {
			kind = "partial"
		}
		re.fs.lab.add(labEvent{Kind: kind, Job: job.ID, Elapsed: job.DurationMs})
		GlobalMetrics.BroadcastEvent("recovery", fmt.Sprintf("Repair %s, %d shards rebuilt", job.Status, job.ShardsRebuilt))
		log.Printf("[RECOVERY_JOB %s] Completed in %dms. Shards rebuilt: %d, Bytes: %d",
			job.ID, job.DurationMs, job.ShardsRebuilt, job.BytesRebuilt)
	}()

	files, err := re.meta.GetAll()
	if err != nil {
		job.Status = RecoveryFailed
		job.Error = err.Error()
		return
	}

	activePeers := re.fs.Peers()
	alive := make(map[string]bool)
	alive[re.fs.ID] = true
	for _, p := range activePeers {
		alive[p] = true
	}

	// Determine spare activation if an active node died
	spareNode := ""
	for _, spare := range re.StandbySpares() {
		if job.FailedNodeID != "" && !alive[job.FailedNodeID] && alive[spare] {
			spareNode = spare
			_ = re.ActivateSpare(spare)
			job.SpareNodeID = spare
			re.fs.lab.add(labEvent{Kind: "activated", Node: spare, Job: job.ID})
			break
		}
	}

	job.FilesChecked = len(files)

	for _, f := range files {
		re.mu.Lock()
		*re.activeJob = *job
		re.mu.Unlock()
		policy, err := GetProtectionPolicy(f.Policy)
		if err != nil {
			policy = DefaultProtectionPolicy()
		}

		groups, err := stripes(f, policy)
		if err != nil {
			job.RemainingRedundancy = "DEGRADED"
			continue
		}
		changed := false
		for stripe, part := range groups {
			missingIndices := []int{}
			for _, sm := range part.Shards {
				if !alive[sm.NodeID] {
					missingIndices = append(missingIndices, sm.Index)
				}
			}

			if re.fs.demoWaiting() {
				job.RemainingRedundancy = "DEGRADED"
				return
			}
			if len(missingIndices) == 0 && job.FailedNodeID != "" {
				continue
			}

			// Rebuild shards
			shards := make([][]byte, policy.TotalShards)
			have := 0
			for _, sm := range part.Shards {
				if alive[sm.NodeID] {
					data, err := re.fs.GetShard(sm.NodeID, sm.CID)
					if err == nil && hashKey(string(data)) == sm.CID {
						shards[sm.Index] = data
						have++
					} else {
						missingIndices = append(missingIndices, sm.Index)
					}
				}
			}

			if len(missingIndices) == 0 {
				continue
			}
			event := labEvent{Kind: "decode", Job: job.ID, Missing: missingIndices}
			if re.fs.lab != nil {
				// Give the demo decoder exactly k verified inputs so the replay shows the actual basis.
				for i, piece := range shards {
					if piece == nil {
						continue
					}
					if len(event.Inputs) < policy.DataShards {
						event.Inputs = append(event.Inputs, i)
					} else {
						shards[i] = nil
					}
				}
				if have < policy.DataShards {
					event.Kind = "insufficient"
				}
				re.fs.recordStripe(part, stripe+1, event)
			}
			if have < policy.DataShards {
				log.Printf("[RECOVERY_JOB] File %s has insufficient shards to reconstruct (have %d, need %d)", f.Key, have, policy.DataShards)
				job.RemainingRedundancy = "DEGRADED"
				continue
			}

			reconstructed, err := ReconstructDataWithPolicy(policy, shards, part.OriginalSize)
			if err != nil {
				job.RemainingRedundancy = "DEGRADED"
				log.Printf("[RECOVERY_JOB] Reconstruct failed for %s: %v", f.Key, err)
				continue
			}

			// Re-encode fresh shards
			newShards, err := EncodeDataWithPolicy(policy, reconstructed)
			if err != nil {
				job.RemainingRedundancy = "DEGRADED"
				continue
			}

			newShardManifest := append([]ShardMeta{}, part.Shards...)
			candidateNodes := append([]string{re.fs.ID}, re.fs.Peers()...)

			repairedFile := false
			for _, idx := range missingIndices {
				usedNodes := make(map[string]bool)
				for _, sm := range newShardManifest {
					usedNodes[sm.NodeID] = true
				}

				targetNode := ""
				// Prefer spare node if activated
				if alive[part.Shards[idx].NodeID] {
					targetNode = part.Shards[idx].NodeID
				} else if spareNode != "" && alive[spareNode] && !usedNodes[spareNode] {
					targetNode = spareNode
				} else {
					for _, node := range candidateNodes {
						if alive[node] && !usedNodes[node] && !re.IsStandbySpare(node) {
							targetNode = node
							break
						}
					}
				}

				if targetNode == "" {
					job.RemainingRedundancy = "DEGRADED"
					log.Printf("[RECOVERY_JOB] No distinct node to place repaired shard %d for %s", idx, f.Key)
					continue
				}

				newCID := hashKey(string(newShards[idx]))
				if newCID != part.Shards[idx].CID {
					job.RemainingRedundancy = "DEGRADED"
					continue
				}
				encData, err := EncryptData(re.fs.EncKey, newShards[idx])
				if err != nil {
					job.RemainingRedundancy = "DEGRADED"
					continue
				}
				if re.fs.lab != nil {
					_, online := re.fs.getPeer(targetNode)
					_, returned := re.fs.getPeer(part.Shards[idx].NodeID)
					if re.fs.demoWaiting() || (targetNode != re.fs.ID && !online) || (returned && !alive[part.Shards[idx].NodeID]) {
						job.RemainingRedundancy = "DEGRADED"
						continue
					}
				}
				if err := re.fs.StoreShard(targetNode, newCID, bytes.NewReader(encData)); err == nil {
					if re.fs.lab != nil {
						check, err := re.fs.GetShard(targetNode, newCID)
						if err != nil || hashKey(string(check)) != newCID {
							job.RemainingRedundancy = "DEGRADED"
							continue
						}
					}
					newShardManifest[idx] = ShardMeta{
						Index: idx, StripeBytes: part.Shards[idx].StripeBytes,
						CID:    newCID,
						NodeID: targetNode,
					}
					job.ShardsRebuilt++
					job.BytesRebuilt += int64(len(encData))
					repairedFile = true
					if re.fs.lab != nil {
						re.fs.recordStripe(part, stripe+1, labEvent{Kind: "stored", Job: job.ID, Node: targetNode, Missing: []int{idx}})
					}
				} else {
					job.RemainingRedundancy = "DEGRADED"
				}
			}

			if repairedFile {
				copy(part.Shards, newShardManifest)
				changed = true
			}
		}
		if changed {
			f.Version++
			f.UpdatedAt = time.Now().UTC()
			applied, err := re.meta.UpsertRecord(f)
			if err != nil || !applied {
				job.RemainingRedundancy = "DEGRADED"
				job.Status = RecoveryFailed
				job.Error = "Could not commit repaired manifest"
				continue
			}
			job.FilesRepaired++
			re.fs.recordPlacement(f, policy, "committed", job.ID)
			re.fs.BroadcastMetadata(f)
		}
	}
}
