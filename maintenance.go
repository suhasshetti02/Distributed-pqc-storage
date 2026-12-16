package main

import (
	"bytes"
	"encoding/gob"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// A single gateway orders manifest changes, repair, tier movement and collection.
// Requests for unrelated telemetry never wait behind a large upload.
func (s *APIServer) serveOperation(next http.Handler, w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if strings.HasPrefix(path, "/v1/pools") || path == "/v1/advisor/recommend" || path == "/v1/optimization/recommendations" {
		if err := s.pools.refresh(); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
	}
	if path == "/v1/auth/login" || path == "/v1/advisor/recommend" {
		next.ServeHTTP(w, r)
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		if strings.HasPrefix(path, "/v1/files/") {
			s.fs.operations.RLock()
			defer s.fs.operations.RUnlock()
		}
		next.ServeHTTP(w, r)
		return
	}
	if gateway := os.Getenv("DFS_GATEWAY_ID"); gateway != "" && gateway != s.fs.ID {
		writeJSON(w, 403, map[string]string{"error": "send changes to the cluster gateway"})
		return
	}
	s.fs.operations.Lock()
	defer s.fs.operations.Unlock()
	defer s.syncReservations()
	next.ServeHTTP(w, r)
}

type SweepRequest struct {
	ID       string
	Keep     map[string]bool
	Deadline time.Time
}

func (s *FileServer) sweep(req SweepRequest) (int, error) {
	local, err := s.Meta.references(true)
	if err != nil {
		return 0, err
	}
	root := filepath.Join(s.store.Root, s.ID)
	count := 0
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if time.Now().After(req.Deadline) {
			return fmt.Errorf("collection deadline exceeded")
		}
		cid := entry.Name()
		if !entry.Type().IsRegular() || len(cid) != 64 || local[cid] || req.Keep[cid] || local[s.ID+":"+cid] || req.Keep[s.ID+":"+cid] {
			return nil
		}
		if _, err := hex.DecodeString(cid); err != nil {
			return nil
		}
		if path != filepath.Join(root, CIDPathTransformFunc(cid).FullPath()) {
			return nil
		}
		if err := os.Remove(path); err != nil {
			return err
		}
		count++
		return nil
	})
	return count, err
}

func (s *FileServer) handleSweep(from string, req SweepRequest) error {
	if from == "" || from != os.Getenv("DFS_GATEWAY_ID") || req.Keep == nil {
		return fmt.Errorf("invalid collection authority")
	}
	peer, ok := s.getPeer(from)
	if !ok {
		return fmt.Errorf("gateway disconnected")
	}
	count, err := s.sweep(req)
	ack := SweepResponse{ID: req.ID, Count: count}
	if err != nil {
		ack.Error = err.Error()
	}
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(Message{Payload: ack}); err != nil {
		return err
	}
	return sendControlMessage(peer, buf.Bytes())
}

type SweepResponse struct {
	ID    string
	Count int
	Error string
}

func (s *FileServer) sweepRemote(node string, keep map[string]bool) (int, error) {
	peer, ok := s.getPeer(node)
	if !ok {
		return 0, fmt.Errorf("peer disconnected")
	}
	id := s.generateRequestID()
	key := "sweep:" + id
	ch := s.registerPendingRequest(id, key, node)
	defer s.unregisterPendingRequest(id, key, ch)
	var buf bytes.Buffer
	req := SweepRequest{ID: id, Keep: keep, Deadline: time.Now().Add(20 * time.Second)}
	if err := gob.NewEncoder(&buf).Encode(Message{Payload: req}); err != nil {
		return 0, err
	}
	if err := sendControlMessage(peer, buf.Bytes()); err != nil {
		return 0, err
	}
	select {
	case res := <-ch:
		if res.err != nil {
			return 0, res.err
		}
		return strconv.Atoi(string(res.data))
	case <-time.After(25 * time.Second):
		return 0, fmt.Errorf("sweep timed out on %s", node)
	}
}

func (s *FileServer) collect() (map[string]any, error) {
	nodes := s.Peers()
	if expected, err := strconv.Atoi(getEnv("DFS_EXPECTED_NODES", "0")); err != nil || (expected > 0 && len(nodes)+1 != expected) {
		return nil, fmt.Errorf("wait for all configured nodes before collection")
	}
	if len(nodes) > 0 && os.Getenv("DFS_GATEWAY_ID") != s.ID {
		return nil, fmt.Errorf("configure a single DFS_GATEWAY_ID on every node before distributed collection")
	}
	if len(s.BootstrapNodes) > 0 && len(nodes) < len(s.BootstrapNodes) {
		return nil, fmt.Errorf("wait for all bootstrap peers to rejoin")
	}
	keep, err := s.Meta.references(true)
	if err != nil {
		return nil, err
	}
	count, err := s.sweep(SweepRequest{Keep: keep, Deadline: time.Now().Add(20 * time.Second)})
	if err != nil {
		return nil, err
	}
	for _, node := range nodes {
		removed, err := s.sweepRemote(node, keep)
		if err != nil {
			return nil, err
		}
		count += removed
	}
	return map[string]any{"message": fmt.Sprintf("Removed %d unreferenced shard files", count), "removed": count, "activeReferenced": len(keep), "nodes": len(nodes) + 1}, nil
}

func (s *APIServer) syncReservations() {
	if err := s.pools.reconcileReservations(); err != nil {
		atomic.AddUint64(&s.metrics.FailedOpsCount, 1)
		_, _ = s.alerts.TriggerAlert("critical", "capacity", "Reservation failed", err.Error(), s.fs.ID)
	}
}

func (s *APIServer) runTierWorker() {
	if s.fs.ID != getEnv("DFS_GATEWAY_ID", "node1") {
		return
	}
	s.fs.operations.Lock()
	s.syncReservations()
	s.fs.operations.Unlock()
	interval, err := time.ParseDuration(getEnv("DFS_TIER_INTERVAL", "0s"))
	if err != nil || interval < time.Second {
		return
	}
	warm, e1 := time.ParseDuration(getEnv("DFS_WARM_AFTER", "48h"))
	cold, e2 := time.ParseDuration(getEnv("DFS_COLD_AFTER", "720h"))
	hits, e3 := strconv.ParseInt(getEnv("DFS_HOT_ACCESSES", "50"), 10, 64)
	if e1 != nil || e2 != nil || e3 != nil || warm <= 0 || cold <= warm || hits < 1 {
		s.metrics.BroadcastEvent("tier", "Invalid tier rules")
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.fs.quitch:
			return
		case <-ticker.C:
			if !s.fs.operations.TryLock() {
				continue
			}
			files, err := s.meta.GetAll()
			if err == nil {
				for _, file := range files {
					if file.LastAccessedAt.IsZero() {
						continue
					}
					age := time.Since(file.LastAccessedAt)
					tier := StorageTier(file.Tier)
					switch {
					case age >= cold:
						tier = TierCold
					case age >= warm:
						tier = TierWarm
					case file.AccessCount >= hits:
						tier = TierHot
					}
					if tier == StorageTier(file.Tier) {
						continue
					}
					if err := s.tiers.MigrateFileTier(file.Key, tier); err != nil {
						atomic.AddUint64(&s.metrics.FailedOpsCount, 1)
						s.metrics.BroadcastEvent("tier", "Migration failed: "+err.Error())
					} else {
						s.metrics.BroadcastEvent("tier", fmt.Sprintf("Moved %s to %s", file.Key, tier))
					}
				}
			}
			s.fs.operations.Unlock()
		}
	}
}

type operationResponse struct {
	success bool
	http.ResponseWriter
	metrics *StorageMetrics
}

func (w *operationResponse) WriteHeader(code int) {
	w.success = code >= 200 && code < 300
	if code >= 400 {
		atomic.AddUint64(&w.metrics.FailedOpsCount, 1)
	}
	w.ResponseWriter.WriteHeader(code)
}
