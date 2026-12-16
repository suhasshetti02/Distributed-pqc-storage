package main

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"time"
)

// serveOperation holds the manifest write lock for this POST. Leave old
// ciphertext intact for historical versions and snapshots.
func (s *APIServer) handlePrepareLab(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" || s.fs.lab == nil || os.Getenv("HYDRA_FAULT_LAB") != "isolated" || s.fs.ID != "node1" {
		http.Error(w, "isolated gateway required", 403)
		return
	}
	if err := s.rearmLab(); err != nil {
		writeJSON(w, 409, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]string{"standby": "node6"})
}

func (s *APIServer) rearmLab() error {
	if s.recovery.Status().Status == RecoveryInProgress {
		return fmt.Errorf("repair in progress")
	}
	online := map[string]bool{s.fs.ID: true}
	for _, id := range s.fs.Peers() {
		online[id] = true
	}
	for i := 1; i <= 6; i++ {
		if !online[fmt.Sprintf("node%d", i)] {
			return fmt.Errorf("waiting for all peers")
		}
	}
	files, err := s.meta.GetAll()
	if err != nil {
		return err
	}
	for _, file := range files {
		policy, err := GetProtectionPolicy(file.Policy)
		if err != nil {
			return err
		}
		parts, err := stripes(file, policy)
		if err != nil {
			return err
		}
		changed := false
		for _, part := range parts {
			used := map[string]bool{}
			for _, sh := range part.Shards {
				used[sh.NodeID] = true
			}
			if !used["node6"] {
				continue
			}
			for i := range part.Shards {
				sh := &part.Shards[i]
				if sh.NodeID != "node6" {
					continue
				}
				dst := ""
				for _, id := range []string{"node1", "node2", "node3", "node4", "node5"} {
					if !used[id] {
						dst = id
						break
					}
				}
				if dst == "" {
					return fmt.Errorf("no distinct target")
				}
				data, err := s.fs.GetShard("node6", sh.CID)
				if err != nil || hashKey(string(data)) != sh.CID {
					return fmt.Errorf("invalid spare shard")
				}
				enc, err := EncryptData(s.fs.EncKey, data)
				if err != nil {
					return err
				}
				if err = s.fs.StoreShard(dst, sh.CID, bytes.NewReader(enc)); err != nil {
					return err
				}
				check, err := s.fs.GetShard(dst, sh.CID)
				if err != nil || !bytes.Equal(data, check) {
					return fmt.Errorf("copy verification failed")
				}
				sh.NodeID = dst
				used[dst] = true
				changed = true
			}
		}
		if changed {
			file.Version++
			file.UpdatedAt = time.Now().UTC()
			if ok, err := s.meta.UpsertRecord(file); err != nil || !ok {
				return fmt.Errorf("manifest conflict")
			}
			s.fs.BroadcastMetadata(file)
			for i, part := range parts {
				s.fs.recordStripe(part, i+1, labEvent{Kind: "rebalanced"})
			}
		}
	}
	s.recovery.mu.Lock()
	defer s.recovery.mu.Unlock()
	s.recovery.standbySpares["node6"] = true
	return nil
}
