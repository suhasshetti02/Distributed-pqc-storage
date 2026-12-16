package main

import (
	"net/http"
	"os"
	"sync"
	"time"
)

// Only the disposable gateway keeps a bounded, in-memory replay journal.
type labEvent struct {
	Due     *time.Time `json:"due,omitempty"`
	At      time.Time  `json:"at"`
	Kind    string     `json:"kind"`
	Node    string     `json:"node,omitempty"`
	Key     string     `json:"key,omitempty"`
	CID     string     `json:"cid,omitempty"`
	Stripe  int        `json:"stripe,omitempty"`
	Holders []string   `json:"holders,omitempty"`
	Online  []string   `json:"online,omitempty"`
	Inputs  []int      `json:"inputs,omitempty"`
	Missing []int      `json:"missing,omitempty"`
	Elapsed int64      `json:"elapsed,omitempty"`
	Job     string     `json:"job,omitempty"`
}

type labJournal struct {
	// seconds and pending are protected by FileServer.peerLock.
	seconds int
	pending map[string]time.Time
	mu      sync.Mutex
	events  []labEvent
}

func (j *labJournal) add(e labEvent) {
	if j == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	e.At = time.Now().UTC()
	if len(j.events) == 512 {
		j.events = j.events[1:]
	}
	j.events = append(j.events, e)
}

func (s *APIServer) handleLab(w http.ResponseWriter, r *http.Request) {
	j := s.fs.lab
	if j == nil || os.Getenv("HYDRA_FAULT_LAB") != "isolated" {
		writeJSON(w, 403, map[string]string{"error": "Requires the disposable fault cluster"})
		return
	}
	j.mu.Lock()
	events := append([]labEvent{}, j.events...)
	j.mu.Unlock()
	writeJSON(w, 200, events)
}

func (fs *FileServer) recordStripe(f FileRecord, stripe int, event labEvent) {
	if fs.lab == nil {
		return
	}
	event.Key, event.CID, event.Stripe = f.Key, f.CID, stripe
	event.Online = append([]string{fs.ID}, fs.Peers()...)
	for _, shard := range f.Shards {
		event.Holders = append(event.Holders, shard.NodeID)
	}
	fs.lab.add(event)
}

func (fs *FileServer) recordPlacement(file FileRecord, policy ProtectionPolicy, kind, job string) {
	if fs.lab == nil {
		return
	}
	groups, err := stripes(file, policy)
	if err != nil {
		return
	}
	for i, part := range groups {
		fs.recordStripe(part, i+1, labEvent{Kind: kind, Job: job})
	}
}

func (fs *FileServer) availability(file FileRecord) string {
	policy, err := GetProtectionPolicy(file.Policy)
	if err != nil {
		return "Unknown"
	}
	groups, err := stripes(file, policy)
	if err != nil {
		return "Unknown"
	}
	peers := map[string]bool{fs.ID: true}
	for _, id := range fs.Peers() {
		peers[id] = true
	}
	status := "Available"
	for _, group := range groups {
		n := 0
		for _, shard := range group.Shards {
			if peers[shard.NodeID] {
				n++
			}
		}
		if n < policy.DataShards {
			return "Temporarily unavailable"
		}
		if n < policy.TotalShards {
			status = "Reduced protection"
		}
	}
	return status
}
