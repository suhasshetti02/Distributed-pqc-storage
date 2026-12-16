package main

import (
	"net/http"
	"os"
	"strconv"
	"time"
)

func demoDelay() int {
	n, err := strconv.Atoi(os.Getenv("HYDRA_DEMO_RECOVERY_DELAY_SECONDS"))
	if err != nil || n < 15 || n > 30 {
		return 20
	}
	return n
}

// The gateway peer lock orders deadline changes with actual transport loss
// and reconnection. No storage or network I/O runs under that lock.
func (fs *FileServer) scheduleDemoLocked(id string) {
	j := fs.lab
	if j == nil {
		return
	}
	if j.pending == nil {
		j.pending = make(map[string]time.Time)
	}
	delay := time.Duration(j.seconds) * time.Second
	started := time.Now()
	due := started.UTC().Add(delay)
	j.pending[id] = due
	j.add(labEvent{Kind: "scheduled", Node: id, Due: &due, Elapsed: delay.Milliseconds()})
	var expire func()
	expire = func() {
		fs.peerLock.Lock()
		if j.pending[id] != due {
			fs.peerLock.Unlock()
			return
		}
		// Docker Desktop can adjust the VM clock during a timer. Honor
		// both the elapsed interval and the UTC deadline displayed to clients.
		if remaining := time.Until(due); remaining > 0 {
			fs.peerLock.Unlock()
			time.AfterFunc(remaining, expire)
			return
		}
		delete(j.pending, id)
		j.add(labEvent{Kind: "due", Node: id, Elapsed: time.Since(started).Milliseconds()})
		ready := len(j.pending) == 0
		fs.peerLock.Unlock()
		if ready {
			GlobalMetrics.BroadcastEvent("recovery", "Demo delay elapsed")
			fs.performSelfHealing()
		}
	}
	time.AfterFunc(delay, expire)
}

func (fs *FileServer) demoWaiting() bool {
	if fs.lab == nil {
		return false
	}
	fs.peerLock.Lock()
	defer fs.peerLock.Unlock()
	return len(fs.lab.pending) > 0
}

func (s *APIServer) handleDemoDelay(w http.ResponseWriter, r *http.Request) {
	fs := s.fs
	if fs.lab == nil || os.Getenv("HYDRA_SHOWCASE") == "enabled" || r.Method != "POST" {
		http.Error(w, "isolated gateway required", 403)
		return
	}
	seconds := demoDelay()
	if raw := r.URL.Query().Get("seconds"); raw != "" {
		seconds, _ = strconv.Atoi(raw)
		if seconds < 15 || seconds > 30 {
			http.Error(w, "invalid delay", 400)
			return
		}
	}
	fs.peerLock.Lock()
	ready := len(fs.lab.pending) == 0 && len(fs.peers) == 5
	if ready {
		fs.lab.seconds = seconds
	}
	fs.peerLock.Unlock()
	if !ready {
		http.Error(w, "restore peers first", 409)
		return
	}
	writeJSON(w, 200, map[string]int{"seconds": seconds})
}
