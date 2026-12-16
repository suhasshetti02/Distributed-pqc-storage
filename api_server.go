package main

import (
	"bytes"
	"context"
	"crypto/rand"

	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"

	"sync/atomic"
	"time"
)

type APIServer struct {
	listenAddr    string
	fs            *FileServer
	meta          *MetadataStore
	httpServer    *http.Server
	maxUploadSize int64
	sp            *StreamProcessor
	pools         *PoolManager
	tiers         *TierManager
	recovery      *RecoveryEngine
	scrubber      *StorageScrubber
	metrics       *StorageMetrics
	advisor       *PolicyAdvisor
	migrator      *ProtectionMigrator
	snapshots     *SnapshotManager
	backup        *BackupEngine
	alerts        *AlertManager
}

func NewAPIServer(listenAddr string, fs *FileServer, meta *MetadataStore) *APIServer {
	maxUpload := int64(100 * 1024 * 1024) // 100 MB default
	if envMax := os.Getenv("DFS_MAX_UPLOAD_SIZE"); envMax != "" {
		if v, err := strconv.ParseInt(envMax, 10, 64); err == nil && v > 0 {
			maxUpload = v
		}
	}

	pm, _ := NewPoolManager(meta)
	tm := NewTierManager(meta, fs)
	rec := fs.recovery
	if rec == nil {
		rec = NewRecoveryEngine(fs, meta)
	}
	sc := NewStorageScrubber(fs, meta, rec)
	sp := NewStreamProcessor(DefaultChunkSize)
	pa := NewPolicyAdvisor(meta, fs, pm)
	pmig := NewProtectionMigrator(fs, meta)
	sm := NewSnapshotManager(meta, fs)
	be := NewBackupEngine(fs, meta)
	al := NewAlertManager(meta, GlobalMetrics)

	server := &APIServer{
		listenAddr:    listenAddr,
		fs:            fs,
		meta:          meta,
		maxUploadSize: maxUpload,
		sp:            sp,
		pools:         pm,
		tiers:         tm,
		recovery:      rec,
		scrubber:      sc,
		metrics:       GlobalMetrics,
		advisor:       pa,
		migrator:      pmig,
		snapshots:     sm,
		backup:        be,
		alerts:        al,
	}
	server.configureHTTP()
	return server
}

func (s *APIServer) configureHTTP() {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.auth("admin")(s.handleRoot))
	mux.HandleFunc("/healthz", s.handleHealthz)
	mux.HandleFunc("/readyz", s.handleReadyz)
	mux.HandleFunc("/v1/health", s.handleHealthz)
	mux.HandleFunc("/v1/auth/login", s.handleLogin)

	mux.HandleFunc("/v1/auth/me", func(w http.ResponseWriter, r *http.Request) {
		identity, err := verifiedIdentity(r)
		if err != nil {
			writeJSON(w, 401, map[string]string{"error": "Invalid session"})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, identity)
	})

	// File endpoints
	mux.HandleFunc("/v1/files", s.auth("reader")(s.handleFiles))
	mux.HandleFunc("/v1/files/", s.auth("reader", "writer")(s.handleFileByKey))

	// Cluster & Topology
	mux.HandleFunc("/v1/cluster/state", s.auth("admin")(s.handleClusterState))
	mux.HandleFunc("/v1/cluster/nodes", s.auth("admin")(s.handleClusterNodes))

	// Policies & Pools
	mux.HandleFunc("/v1/policies", s.auth("admin")(s.handlePolicies))
	mux.HandleFunc("/v1/pools", s.auth("admin")(s.handlePools))
	mux.HandleFunc("/v1/pools/", s.auth("admin")(s.handlePoolByID))

	// Tiers
	mux.HandleFunc("/v1/tiers", s.auth("admin")(s.handleTiers))
	mux.HandleFunc("/v1/tiers/migrate", s.auth("admin")(s.handleTierMigrate))

	// Hot Spare & Recovery
	mux.HandleFunc("/v1/spare/status", s.auth("admin")(s.handleSpareStatus))
	mux.HandleFunc("/v1/spare/activate", s.auth("admin")(s.handleSpareActivate))
	mux.HandleFunc("/v1/recovery/lab", s.auth("admin")(s.handleLab))
	mux.HandleFunc("/v1/recovery/delay", s.auth("admin")(s.handleDemoDelay))
	mux.HandleFunc("/v1/recovery/prepare", s.auth("admin")(s.handlePrepareLab))
	mux.HandleFunc("/v1/recovery/status", s.auth("admin")(s.handleRecoveryStatus))
	mux.HandleFunc("/v1/recovery/start", s.auth("admin")(s.handleRecoveryStart))

	// Scrubbing
	mux.HandleFunc("/v1/scrub/status", s.auth("admin")(s.handleScrubStatus))
	mux.HandleFunc("/v1/scrub/start", s.auth("admin")(s.handleScrubStart))
	mux.HandleFunc("/v1/scrub/cancel", s.auth("admin")(s.handleScrubCancel))

	// Metrics & Events
	mux.HandleFunc("/v1/metrics", s.auth("admin")(s.handleMetrics))
	mux.HandleFunc("/metrics", s.auth("admin")(s.handlePrometheus))
	mux.HandleFunc("/v1/events", s.auth("reader")(s.handleEvents))
	mux.HandleFunc("/v1/network", s.auth("admin")(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"url": os.Getenv("HYDRA_URL"), "network": os.Getenv("HYDRA_SUBNET"), "maxBytes": s.maxUploadSize})
	}))

	// Maintenance & GC
	mux.HandleFunc("/v1/gc", s.auth("admin")(s.handleGarbageCollect))
	mux.HandleFunc("/v1/security/status", s.auth("admin")(s.handleSecurityStatus))

	// Phase 4: Advisor & Optimization
	mux.HandleFunc("/v1/advisor/recommend", s.auth("admin")(s.handleAdvisorRecommend))
	mux.HandleFunc("/v1/optimization/recommendations", s.auth("admin")(s.handleOptimizationRecommendations))

	// Phase 4: Adaptive Protection
	mux.HandleFunc("/v1/protection/migrate", s.auth("admin")(s.handleProtectionMigrate))
	mux.HandleFunc("/v1/protection/migrations", s.auth("admin")(s.handleProtectionMigrations))

	// Phase 4: Snapshots & Versions
	mux.HandleFunc("/v1/snapshots", s.auth("admin")(s.handleSnapshots))
	mux.HandleFunc("/v1/snapshots/restore", s.auth("admin")(s.handleSnapshotRestore))
	mux.HandleFunc("/v1/files/versions", s.auth("admin")(s.handleFileVersions))
	mux.HandleFunc("/v1/files/versions/restore", s.auth("admin")(s.handleFileVersionRestore))

	// Phase 4: Backup & Disaster Recovery
	mux.HandleFunc("/v1/backups", s.auth("admin")(s.handleBackups))
	mux.HandleFunc("/v1/backups/create", s.auth("admin")(s.handleBackupCreate))
	mux.HandleFunc("/v1/backups/verify", s.auth("admin")(s.handleBackupVerify))
	mux.HandleFunc("/v1/backups/restore", s.auth("admin")(s.handleBackupRestore))
	mux.HandleFunc("/v1/dr/status", s.auth("admin")(s.handleDRStatus))

	// Phase 4: Alerts
	mux.HandleFunc("/v1/alerts", s.auth("admin")(s.handleAlerts))
	mux.HandleFunc("/v1/alerts/ack", s.auth("admin")(s.handleAlertAck))
	mux.HandleFunc("/v1/alerts/resolve", s.auth("admin")(s.handleAlertResolve))

	// Phase 4: Resilience Lab Simulation
	mux.HandleFunc("/v1/resilience/simulate", s.auth("admin")(s.handleResilienceSimulate))

	corsHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := os.Getenv("DFS_CORS_ORIGIN"); origin != "" && origin == r.Header.Get("Origin") {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Add("Vary", "Origin")
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.URL.Path == "/v1/events" {
			mux.ServeHTTP(w, r)
			return
		}
		response := &operationResponse{ResponseWriter: w, metrics: s.metrics}
		s.serveOperation(mux, response, r)
		if response.success && r.Method != "GET" && r.Method != "HEAD" && r.URL.Path != "/v1/auth/login" && r.URL.Path != "/v1/advisor/recommend" && !strings.HasPrefix(r.URL.Path, "/v1/files") {
			s.metrics.BroadcastEvent("change", r.URL.Path)
		} else if response.success && r.URL.Path == "/v1/files/versions/restore" {
			s.metrics.BroadcastEvent("change", r.URL.Path)
		}
	})

	readTimeout, writeTimeout := 60*time.Second, 180*time.Second
	if seconds, err := strconv.Atoi(os.Getenv("HYDRA_TIMEOUT")); err == nil && seconds >= 60 {
		readTimeout = time.Duration(seconds) * time.Second
		writeTimeout = 2 * readTimeout
	}
	s.httpServer = &http.Server{
		Addr:              s.listenAddr,
		Handler:           corsHandler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       120 * time.Second,
	}

}

func (s *APIServer) Start() error {
	go s.runTierWorker()
	fmt.Printf("http gateway listening on %s\n", s.listenAddr)
	if err := s.httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (s *APIServer) Shutdown(ctx context.Context) error {
	if s.httpServer != nil {
		return s.httpServer.Shutdown(ctx)
	}
	return nil
}

func (s *APIServer) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	status := "UP"
	httpStatus := http.StatusOK
	if s.meta == nil || s.meta.Ping(r.Context()) != nil {
		status = "DOWN"
		httpStatus = http.StatusServiceUnavailable
	}
	writeJSON(w, httpStatus, map[string]any{
		"status":    status,
		"timestamp": time.Now().UTC().Format(time.RFC3339),
		"nodeId":    s.fs.ID,
	})
}

func (s *APIServer) handleReadyz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if s.meta == nil || s.meta.Ping(r.Context()) != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "NOT_READY", "reason": "metadata store unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "READY",
		"nodeId": s.fs.ID,
		"peers":  len(s.fs.Peers()),
	})
}

func (s *APIServer) handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	var files []FileRecord
	if s.meta != nil {
		files, _ = s.meta.List(100)
	}

	var sb strings.Builder
	sb.WriteString("<!DOCTYPE html><html><head><title>Hydra-PQC 2.0</title></head><body>")
	sb.WriteString("<h1>Hydra-PQC 2.0 Advanced Storage Engine</h1>")
	sb.WriteString("<p>Status: Online</p>")
	sb.WriteString("<div id=\"file-list\">")
	for _, f := range files {
		escapedKey := html.EscapeString(f.Key)
		escapedCID := html.EscapeString(f.CID)
		sb.WriteString(fmt.Sprintf("<div class=\"shard-item\"><span class=\"key\">%s</span> - <span class=\"cid\">%s</span> (%d bytes)</div>", escapedKey, escapedCID, f.OriginalSize))
	}
	sb.WriteString("</div>")
	sb.WriteString("</body></html>")

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(sb.String()))
}

func (s *APIServer) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}

	ip := r.RemoteAddr
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		ip = host
		if host == os.Getenv("HYDRA_PROXY") && net.ParseIP(r.Header.Get("X-Real-IP")) != nil {
			ip = r.Header.Get("X-Real-IP")
		}
	}
	if globalAuth == nil {
		_ = initAuth()
	}

	if globalAuth != nil && globalAuth.rateLimiter != nil && !globalAuth.rateLimiter.Allow(ip) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many login attempts, please try again later"})
		return
	}

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json payload"})
		return
	}

	if globalAuth == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "auth manager not initialized"})
		return
	}

	role, err := globalAuth.Authenticate(req.Username, req.Password)
	if err != nil {
		s.metrics.BroadcastEvent("security", "Login rejected")
		_, _ = s.alerts.TriggerAlert("warning", "security", "Login rejected", "Invalid login credentials", s.fs.ID)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid username or password"})
		return
	}

	token, err := GenerateJWT(req.Username, role)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to generate token"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"token": token,
		"user": map[string]string{
			"username": req.Username,
			"role":     role,
		},
	})
}

func (s *APIServer) auth(allowedRoles ...string) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			role, err := getRoleFromRequest(r)
			if err != nil {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
				return
			}

			if len(allowedRoles) > 0 && !RoleSatisfies(role, allowedRoles) {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "insufficient permissions"})
				return
			}

			next(w, r)
		}
	}
}

func (s *APIServer) handleFiles(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		s.auth("writer")(s.handleUpload)(w, r)
	case http.MethodGet:
		s.handleList(w, r)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func (s *APIServer) handleList(w http.ResponseWriter, r *http.Request) {
	role, _ := getRoleFromRequest(r)
	if role != "admin" {
		files, err := s.meta.GetAll()
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": "Cannot list files"})
			return
		}
		shared := make([]map[string]any, 0, len(files))
		for _, f := range files {
			shared = append(shared, map[string]any{"availability": s.fs.availability(f), "key": f.Key, "cid": f.CID, "originalSize": f.OriginalSize, "createdAt": f.CreatedAt, "version": f.Version, "policy": f.Policy})
		}
		writeJSON(w, 200, shared)
		return
	}
	files, err := s.meta.List(100)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to fetch files"})
		return
	}
	if files == nil {
		files = []FileRecord{}
	}
	writeJSON(w, http.StatusOK, files)
}

func (s *APIServer) handleFileByKey(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/v1/files/")
	key := path
	isManifest := false
	if strings.HasSuffix(path, "/manifest") {
		key = strings.TrimSuffix(path, "/manifest")
		isManifest = true
	}

	if key == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing file key"})
		return
	}

	if isManifest {
		s.auth("admin")(func(w http.ResponseWriter, r *http.Request) { s.handleFileManifest(w, r, key) })(w, r)
		return
	}

	switch r.Method {
	case http.MethodGet:
		s.handleDownload(w, r, key)
	case http.MethodDelete:
		role, err := getRoleFromRequest(r)
		if err != nil || !RoleSatisfies(role, []string{"writer"}) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "writer required"})
			return
		}
		s.handleDelete(w, r, key)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func (s *APIServer) handleFileManifest(w http.ResponseWriter, r *http.Request, key string) {
	rec, err := s.meta.GetByKey(key)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "file not found"})
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *APIServer) handleDownload(w http.ResponseWriter, r *http.Request, key string) {
	atomic.AddInt64(&s.metrics.ActiveDownloads, 1)
	defer atomic.AddInt64(&s.metrics.ActiveDownloads, -1)
	startTime := time.Now()
	rec, err := s.meta.GetByKey(key)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "file not found"})
		return
	}

	policy, err := GetProtectionPolicy(rec.Policy)
	if err != nil {
		policy = DefaultProtectionPolicy()
	}

	verified, err := s.fs.verifiedFile(rec, policy)
	if err != nil {
		s.fs.lab.add(labEvent{Kind: "readFailed", Key: key, CID: rec.CID})
		if s.fs.lab != nil {
			s.metrics.BroadcastEvent("verification", "Read verification failed")
		}
		writeJSON(w, 503, map[string]string{"error": "File transfer unavailable. Try again later."})
		return
	}
	defer removeSpool(verified)
	s.fs.lab.add(labEvent{Kind: "verified", Key: key, CID: rec.CID})
	s.tiers.RecordFileAccess(key)

	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": key}))
	w.Header().Set("X-Content-CID", rec.CID)
	w.Header().Set("X-Protection-Policy", policy.Name)
	if role, _ := getRoleFromRequest(r); role == "admin" {
		w.Header().Set("X-Storage-Tier", rec.Tier)
	}
	w.Header().Set("Content-Length", strconv.FormatInt(rec.OriginalSize, 10))
	w.WriteHeader(http.StatusOK)

	written, err := io.Copy(w, verified)
	s.metrics.RecordDownload(int64(written), time.Since(startTime).Milliseconds(), err)
}

func (s *APIServer) handleDelete(w http.ResponseWriter, r *http.Request, key string) {
	rec, err := s.meta.GetByKey(key)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "file not found or already deleted"})
		return
	}

	if !checkVersion(w, r, fmt.Sprint(rec.Version)) {
		return
	}
	if err := s.meta.DeleteFile(key); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to delete file: " + err.Error()})
		return
	}

	// Collection is a separate coordinated operation. Snapshots and readers can still own these shards.
	s.metrics.RecordDelete()
	rec.Version++
	rec.Deleted = true
	rec.UpdatedAt = time.Now().UTC()
	go s.fs.BroadcastMetadata(rec)

	writeJSON(w, http.StatusOK, map[string]string{"message": "file deleted successfully", "key": key})
}

// Called under the gateway operation lock. Zero denotes an absent live object.
func checkVersion(w http.ResponseWriter, r *http.Request, current string) bool {
	expected := r.Header.Get("X-Object-Version")
	if expected == "" && (os.Getenv("HYDRA_URL") == "" || current == "0") {
		return true
	}
	if current != expected {
		writeJSON(w, 409, map[string]string{"error": "File changed. Refresh and confirm the latest version."})
		return false
	}
	return true
}

func (s *APIServer) handleUpload(w http.ResponseWriter, r *http.Request) {
	atomic.AddInt64(&s.metrics.ActiveTransfers, 1)
	defer atomic.AddInt64(&s.metrics.ActiveTransfers, -1)
	startTime := time.Now()
	key := r.URL.Query().Get("key")
	if key == "" {
		key = strings.TrimSpace(r.Header.Get("X-File-Key"))
	}

	policyName := r.URL.Query().Get("policy")
	if policyName == "" {
		policyName = r.Header.Get("X-Protection-Policy")
	}

	poolID := r.URL.Query().Get("pool")
	if poolID == "" {
		poolID = "default"
	}

	tier := r.URL.Query().Get("tier")
	if tier == "" {
		tier = "hot"
	}

	if s.maxUploadSize > 0 {
		limit := s.maxUploadSize
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
			limit += 1 << 20
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
	}

	var content io.Reader
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		if err := r.ParseMultipartForm(256 << 10); err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": fmt.Sprintf("upload exceeds maximum allowed size of %d bytes", s.maxUploadSize)})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to parse multipart form: " + err.Error()})
			return
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to get file from form: " + err.Error()})
			return
		}
		defer file.Close()
		if s.maxUploadSize > 0 && header.Size > s.maxUploadSize {
			writeJSON(w, 413, map[string]string{"error": "File exceeds upload limit"})
			return
		}
		content = file

		if key == "" {
			key = r.FormValue("key")
		}
		if key == "" && header != nil {
			key = header.Filename
		}
		if policyName == "" {
			policyName = r.FormValue("policy")
		}
		if poolID == "default" && r.FormValue("pool") != "" {
			poolID = r.FormValue("pool")
		}
		if tier == "hot" && r.FormValue("tier") != "" {
			tier = r.FormValue("tier")
		}
	} else {
		content = r.Body
		defer r.Body.Close()
	}

	if key == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "provide key in query or X-File-Key"})
		return
	}

	role, _ := getRoleFromRequest(r)
	if role == "writer" && (poolID != "default" || tier != "hot" || (policyName != "" && policyName != "rs-3-2")) {
		writeJSON(w, 403, map[string]string{"error": "Custom storage settings require an administrator"})
		return
	}
	current := "0"
	if live, err := s.meta.GetByKey(key); err == nil {
		current = fmt.Sprint(live.Version)
		if role == "writer" {
			poolID, tier, policyName = live.PoolID, live.Tier, live.Policy
		}
	}
	if !checkVersion(w, r, current) {
		return
	}
	if pool, err := s.pools.GetPool(poolID); err == nil && poolID != "default" {
		if policyName != "" && policyName != pool.ProtectionPolicy {
			writeJSON(w, 400, map[string]string{"error": "policy conflicts with selected pool"})
			return
		}
		policyName = pool.ProtectionPolicy
	}
	if policyName == "" {
		policyName = "rs-3-2"
	}
	policy, err := GetProtectionPolicy(policyName)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	// 1. Stream & spool to bounded temp file with incremental SHA-256 calculation
	spoolFile, overallCID, originalSize, cleanup, err := s.sp.SpoolToTemp(content)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": fmt.Sprintf("upload exceeds maximum allowed size of %d bytes", s.maxUploadSize)})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to spool stream data: " + err.Error()})
		return
	}
	defer cleanup()

	// 2. Validate policy requirements against active non-standby nodes
	peers := s.fs.Peers()
	var availableNodes []string
	if !s.recovery.IsStandbySpare(s.fs.ID) {
		availableNodes = append(availableNodes, s.fs.ID)
	}
	for _, p := range peers {
		if !s.recovery.IsStandbySpare(p) {
			availableNodes = append(availableNodes, p)
		}
	}

	if err := ValidatePolicyNodes(policy, len(availableNodes)); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	// 3. Pool capacity admission check & quota enforcement
	if err := s.pools.admitObject(key, overallCID, poolID, tier, originalSize, policy); err != nil {
		_, _ = s.alerts.TriggerAlert("warning", "capacity", "Storage admission rejected", err.Error(), s.fs.ID)
		writeJSON(w, http.StatusInsufficientStorage, map[string]string{"error": err.Error()})
		return
	}

	// Reuse the exact placement only when protection matches.
	var shardManifest []ShardMeta

	deduplicated := false
	if existing, err := s.meta.GetByCID(overallCID); err == nil && existing != nil && existing.Policy == policy.Name && existing.PoolID == poolID && existing.Tier == tier {
		shardManifest = existing.Shards
		deduplicated = true
	} else {
		targetNodes, err := s.tiers.SelectNodesForTier(StorageTier(tier), availableNodes, policy.TotalShards)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		shardManifest, _, err = s.fs.storeStripes(spoolFile, originalSize, policy, targetNodes)
		if err != nil {
			writeJSON(w, 503, map[string]string{"error": "File transfer unavailable. Try again later."})
			return
		}
	}
	if r.Context().Err() != nil {
		return
	}
	// 8. Commit metadata & pool records
	now := time.Now().UTC()
	rec := FileRecord{
		Key:            key,
		CID:            overallCID,
		OriginalSize:   originalSize,
		Shards:         shardManifest,
		Policy:         policy.Name,
		PoolID:         poolID,
		Tier:           tier,
		CreatedAt:      now,
		UpdatedAt:      now,
		LastAccessedAt: now,
	}

	rec.Version = 1
	if previous, err := s.meta.GetAnyByKey(key); err == nil {
		rec.Version = previous.Version + 1
		if !previous.Deleted && previous.CID != rec.CID {
			if err := s.snapshots.ArchiveVersion(previous); err != nil {
				writeJSON(w, 500, map[string]string{"error": "failed to archive previous version"})
				return
			}
		}
	}
	if applied, err := s.meta.UpsertRecord(rec); err != nil || !applied {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to save manifest or conflicting version"})
		return
	}

	s.fs.recordPlacement(rec, policy, "placed", "")
	s.metrics.RecordUpload(originalSize, time.Since(startTime).Milliseconds(), nil)
	go s.fs.BroadcastMetadata(rec)

	status := http.StatusCreated
	if deduplicated {
		s.metrics.RecordDeduplication(originalSize)
		status = http.StatusOK
	}
	if role == "writer" {
		writeJSON(w, status, map[string]any{"key": key, "cid": overallCID, "size": originalSize, "policy": policy.Name})
		return
	}
	writeJSON(w, status, map[string]any{
		"key":    key,
		"cid":    overallCID,
		"size":   originalSize,
		"policy": policy.Name,
		"tier":   tier,
		"pool":   poolID,
		"shards": len(shardManifest),
	})
}

func (s *APIServer) handleClusterState(w http.ResponseWriter, r *http.Request) {
	type NodeState struct {
		ID        string    `json:"id"`
		IP        string    `json:"ip"`
		Status    string    `json:"status"`
		Tier      string    `json:"tier"`
		IsSpare   bool      `json:"isSpare"`
		LastSeen  time.Time `json:"lastSeen"`
		LatencyMs int64     `json:"latencyMs"`
		Shards    int       `json:"shards"`
	}

	internalIP := "localhost"
	addrs, _ := net.InterfaceAddrs()
	for _, addr := range addrs {
		if ipnet, ok := addr.(*net.IPNet); ok && !ipnet.IP.IsLoopback() {
			if ipnet.IP.To4() != nil {
				internalIP = ipnet.IP.String()
				break
			}
		}
	}

	counts := make(map[string]int)
	files, err := s.meta.GetAll()
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": "cannot read shard placements"})
		return
	}
	for _, file := range files {
		for _, shard := range file.Shards {
			counts[shard.NodeID]++
		}
	}
	states := []NodeState{}
	states = append(states, NodeState{
		ID:        s.fs.ID,
		IP:        internalIP,
		Status:    "UP",
		Tier:      string(s.tiers.GetNodeTier(s.fs.ID)),
		IsSpare:   s.recovery.IsStandbySpare(s.fs.ID),
		LastSeen:  time.Now(),
		LatencyMs: 0,
		Shards:    counts[s.fs.ID],
	})

	for _, p := range s.fs.PeerInfos() {
		status := "UP"
		if p.Status == "DEGRADED" {
			status = "DEGRADED"
		}
		states = append(states, NodeState{
			ID:        p.ID,
			IP:        p.Addr,
			Status:    status,
			Tier:      string(s.tiers.GetNodeTier(p.ID)),
			IsSpare:   s.recovery.IsStandbySpare(p.ID),
			LastSeen:  p.LastSeen,
			LatencyMs: p.LatencyMs,
			Shards:    counts[p.ID],
		})
	}

	writeJSON(w, http.StatusOK, states)
}

func (s *APIServer) handleClusterNodes(w http.ResponseWriter, r *http.Request) {
	s.handleClusterState(w, r)
}

func (s *APIServer) handlePolicies(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, ListProtectionPolicies())
}

func (s *APIServer) handlePools(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		role, err := getRoleFromRequest(r)
		if err != nil || role != "admin" {
			writeJSON(w, 403, map[string]string{"error": "administrator required"})
			return
		}
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.pools.ListPools())
	case http.MethodPost:
		var p StoragePool
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid pool payload"})
			return
		}
		if err := s.pools.CreatePool(p); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		created, _ := s.pools.GetPool(p.ID)
		writeJSON(w, http.StatusCreated, created)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func (s *APIServer) handlePoolByID(w http.ResponseWriter, r *http.Request) {
	poolID := strings.TrimPrefix(r.URL.Path, "/v1/pools/")
	if r.Method == http.MethodDelete {
		role, err := getRoleFromRequest(r)
		if err != nil || role != "admin" {
			writeJSON(w, 403, map[string]string{"error": "administrator required"})
			return
		}
		if err := s.pools.deleteEmpty(poolID); err != nil {
			writeJSON(w, 409, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]string{"message": "pool removed"})
		return
	}
	p, err := s.pools.GetPool(poolID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *APIServer) handleTiers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		role, err := getRoleFromRequest(r)
		if err != nil || role != "admin" {
			writeJSON(w, 403, map[string]string{"error": "administrator required"})
			return
		}
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{
			"tiers":     s.tiers.ListTiers(),
			"nodeTiers": s.tiers.ListNodeTiers(),
			"rules":     fmt.Sprintf("Check every %s · Warm after %s idle · Cold after %s idle · Hot after %s reads while active", getEnv("DFS_TIER_INTERVAL", "0s"), getEnv("DFS_WARM_AFTER", "48h"), getEnv("DFS_COLD_AFTER", "720h"), getEnv("DFS_HOT_ACCESSES", "50")),
		})
	case http.MethodPost:
		var req struct {
			NodeID string `json:"nodeId"`
			Tier   string `json:"tier"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
			return
		}
		if err := s.tiers.SetNodeTier(req.NodeID, StorageTier(req.Tier)); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"message": "node tier updated", "nodeId": req.NodeID, "tier": req.Tier})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func (s *APIServer) handleTierMigrate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var req struct {
		Key        string `json:"key"`
		TargetTier string `json:"targetTier"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	if err := s.tiers.MigrateFileTier(req.Key, StorageTier(req.TargetTier)); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "tier migration initiated", "key": req.Key, "targetTier": req.TargetTier})
}

func (s *APIServer) handleSpareStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"standbySpares":  s.recovery.StandbySpares(),
		"isSpareStandby": s.recovery.IsStandbySpare("node6"),
		"activeJob":      s.recovery.Status(),
	})
}

func (s *APIServer) handleSpareActivate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var req struct {
		NodeID string `json:"nodeId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	if err := s.recovery.ActivateSpare(req.NodeID); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "spare activated", "nodeId": req.NodeID})
}

func (s *APIServer) handleRecoveryStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.recovery.Status())
}

func (s *APIServer) handleRecoveryStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var req struct {
		FailedNodeID string `json:"failedNodeId"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	job, err := s.recovery.TriggerRecovery(req.FailedNodeID)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *APIServer) handleScrubStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.scrubber.Status())
}

func (s *APIServer) handleScrubStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	res, err := s.scrubber.TriggerScrub()
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, res)
}

func (s *APIServer) handleScrubCancel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if err := s.scrubber.Cancel(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "scrub job cancelled"})
}

func (s *APIServer) handleMetrics(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.metrics.GetMetricsSummary(s.meta, s.fs))
}

func (s *APIServer) handlePrometheus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(s.metrics.PrometheusText(s.meta)))
}

func (s *APIServer) handleEvents(w http.ResponseWriter, r *http.Request) {
	s.metrics.HandleSSE(w, r)
}

func (s *APIServer) handleGarbageCollect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}

	result, err := s.fs.collect()
	if err != nil {
		writeJSON(w, 409, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, result)
}

func (s *APIServer) handleSecurityStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}

	peerCount := len(s.fs.Peers())
	writeJSON(w, http.StatusOK, map[string]any{
		"faultLab":                s.fs.lab != nil,
		"isolatedLab":             os.Getenv("DFS_ISOLATED_LAB") == "true",
		"kemProtocol":             "ML-KEM-768 (FIPS 203)",
		"recordCipher":            "AES-256-GCM (256-bit key)",
		"kdf":                     "HKDF-SHA256",
		"storageEncryption":       "AES-256-GCM",
		"authMethod":              "HMAC-SHA256 JWT + Bcrypt",
		"peerVerification":        "Mutual NodeID & Ephemeral Post-Quantum KEM Authentication",
		"activeEncryptedSessions": peerCount,
		"nodeId":                  s.fs.ID,
		"quantumResistanceLevel":  "NIST Security Category 3 (192-bit quantum / 256-bit classical)",
	})
}

// Phase 4 Handlers

func (s *APIServer) handleAdvisorRecommend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var req PolicyRecommendationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json: " + err.Error()})
		return
	}
	rec, err := s.advisor.Recommend(req)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *APIServer) handleOptimizationRecommendations(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	recs, err := s.advisor.GetOptimizationRecommendations()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, recs)
}

func (s *APIServer) handleProtectionMigrate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var req struct {
		Key          string `json:"key"`
		TargetPolicy string `json:"targetPolicy"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json: " + err.Error()})
		return
	}
	if file, err := s.meta.GetByKey(req.Key); err == nil && !file.Deleted {
		if policy, err := GetProtectionPolicy(req.TargetPolicy); err == nil {
			if err := s.pools.admitObject(file.Key, file.CID, file.PoolID, file.Tier, file.OriginalSize, policy); err != nil {
				writeJSON(w, 507, map[string]string{"error": err.Error()})
				return
			}
		}
	}
	job, err := s.migrator.MigrateProtection(req.Key, req.TargetPolicy)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *APIServer) handleProtectionMigrations(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	list, err := s.migrator.GetMigrationHistory(50)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *APIServer) handleSnapshots(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		role, err := getRoleFromRequest(r)
		if err != nil || role != "admin" {
			writeJSON(w, 403, map[string]string{"error": "administrator required"})
			return
		}
	}
	switch r.Method {
	case http.MethodGet:
		snaps, err := s.snapshots.meta.ListSnapshots()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, snaps)
	case http.MethodPost:
		var req struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Scope       string `json:"scope"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json: " + err.Error()})
			return
		}
		snap, err := s.snapshots.CreateSnapshot(req.Name, req.Description, req.Scope)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusCreated, snap)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func (s *APIServer) handleSnapshotRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var req struct {
		SnapshotID string `json:"snapshotId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json: " + err.Error()})
		return
	}
	snap, err := s.snapshots.RestoreSnapshot(req.SnapshotID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"message": "snapshot restored successfully", "snapshot": snap})
}

func (s *APIServer) handleFileVersions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	key := r.URL.Query().Get("key")
	if key == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "key query parameter is required"})
		return
	}
	versions, err := s.meta.ListObjectVersions(key)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, versions)
}

func (s *APIServer) handleFileVersionRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var req struct {
		Key     string `json:"key"`
		Version int64  `json:"version"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json: " + err.Error()})
		return
	}
	if err := s.snapshots.RestoreVersion(req.Key, req.Version); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "version restored successfully"})
}

func (s *APIServer) handleBackups(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		role, err := getRoleFromRequest(r)
		if err != nil || role != "admin" {
			writeJSON(w, 403, map[string]string{"error": "administrator required"})
			return
		}
	}
	switch r.Method {
	case http.MethodGet:
		jobs, err := s.meta.ListBackupJobs(50)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, jobs)
	case http.MethodPost:
		s.handleBackupCreate(w, r)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func (s *APIServer) handleBackupCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var req struct {
		Type string `json:"type"` // "full" | "incremental"
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if req.Type != "" && req.Type != "full" && req.Type != "incremental" {
		writeJSON(w, 400, map[string]string{"error": "unknown backup type"})
		return
	}
	if req.Type == "" {
		req.Type = "full"
	}
	rec, err := s.backup.CreateBackup(req.Type)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, rec)
}

func (s *APIServer) handleBackupVerify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var req struct {
		BackupID string `json:"backupId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json: " + err.Error()})
		return
	}
	if err := s.backup.VerifyBackup(req.BackupID); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "backup checksum verification passed"})
}

func (s *APIServer) handleBackupRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var req struct {
		BackupID string `json:"backupId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json: " + err.Error()})
		return
	}
	if err := s.backup.RestoreBackup(req.BackupID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "restore from backup completed successfully"})
}

func (s *APIServer) handleDRStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	status, err := s.backup.GetDRStatus()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *APIServer) handleAlerts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	statusFilter := r.URL.Query().Get("status")
	list, err := s.alerts.ListAlerts(statusFilter)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *APIServer) handleAlertAck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var req struct {
		AlertID string `json:"alertId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json: " + err.Error()})
		return
	}
	if err := s.alerts.Acknowledge(req.AlertID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "alert acknowledged"})
}

func (s *APIServer) handleAlertResolve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var req struct {
		AlertID string `json:"alertId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json: " + err.Error()})
		return
	}
	if err := s.alerts.Resolve(req.AlertID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "alert resolved"})
}

// Controlled test simulation against disposable objects only
func (s *APIServer) handleResilienceSimulate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if os.Getenv("DFS_ISOLATED_LAB") != "true" {
		writeJSON(w, 403, map[string]string{"error": "live simulation requires an isolated lab"})
		return
	}
	var req struct {
		Confirm    bool   `json:"confirm"`
		Scenario   string `json:"scenario"` // "shard_corruption" | "node_outage"
		TargetNode string `json:"targetNode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !req.Confirm {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "explicit confirmation is required for resilience fault injection"})
		return
	}

	startTime := time.Now()
	testKey := fmt.Sprintf("disposable-test-obj-%d.bin", startTime.UnixNano())
	testData := make([]byte, 96*1024)
	if _, err := rand.Read(testData); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	failures := map[string]int{"single-node-loss": 1, "dual-node-loss": 2, "network-partition": 3}[req.Scenario]
	if failures == 0 {
		writeJSON(w, 400, map[string]string{"error": "unknown scenario"})
		return
	}
	policy := DefaultProtectionPolicy()
	var targets []string
	for _, node := range append([]string{s.fs.ID}, s.fs.Peers()...) {
		if !s.recovery.IsStandbySpare(node) {
			targets = append(targets, node)
		}
	}
	manifest, _, err := s.fs.storeStripes(bytes.NewReader(testData), int64(len(testData)), policy, targets)
	if err != nil {
		writeJSON(w, 503, map[string]string{"error": err.Error()})
		return
	}
	// Withhold the selected reads only for this disposable stripe.
	parts := make([][]byte, len(manifest))
	for _, shard := range manifest[failures:] {
		data, err := s.fs.GetShard(shard.NodeID, shard.CID)
		if err != nil || hashKey(string(data)) != shard.CID {
			writeJSON(w, 503, map[string]string{"error": "surviving shard unavailable"})
			return
		}
		parts[shard.Index] = data
	}
	plain, err := ReconstructDataWithPolicy(policy, parts, int64(len(testData)))
	recovered := err == nil && hashKey(string(plain)) == hashKey(string(testData))
	message := fmt.Sprintf("%d of 5 reads withheld. SHA-256 matched: %t.", failures, recovered)
	if err != nil {
		message = err.Error()
	}
	writeJSON(w, 200, map[string]any{"disposableObject": testKey, "scenario": req.Scenario, "recovered": recovered, "durationMs": time.Since(startTime).Milliseconds(), "message": message})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if status >= 400 {
		log.Printf("[API ERROR] Status: %d Payload: %+v", status, payload)
	}
	_ = json.NewEncoder(w).Encode(payload)
}
