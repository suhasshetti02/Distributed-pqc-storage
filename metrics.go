package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

type StorageMetrics struct {
	mu sync.RWMutex

	// Operation counts
	UploadOpsCount   uint64 `json:"uploadOpsCount"`
	DownloadOpsCount uint64 `json:"downloadOpsCount"`
	DeleteOpsCount   uint64 `json:"deleteOpsCount"`
	FailedOpsCount   uint64 `json:"failedOpsCount"`

	// Throughput & bytes
	UploadBytesTotal   uint64 `json:"uploadBytesTotal"`
	DownloadBytesTotal uint64 `json:"downloadBytesTotal"`
	ActiveTransfers    int64  `json:"activeTransfers"`
	ActiveDownloads    int64
	LastReadBps        int64
	LastWriteBps       int64

	// Latencies in milliseconds
	LastUploadLatencyMs   int64 `json:"lastUploadLatencyMs"`
	LastDownloadLatencyMs int64 `json:"lastDownloadLatencyMs"`

	// Deduplication metrics
	DeduplicatedFilesCount uint64 `json:"deduplicatedFilesCount"`
	DeduplicatedBytesSaved uint64 `json:"deduplicatedBytesSaved"`

	// SSE event subscribers
	subscribers map[chan string]bool
	subMu       sync.Mutex
}

var GlobalMetrics = &StorageMetrics{
	subscribers: make(map[chan string]bool),
}

func (m *StorageMetrics) RecordUpload(bytesWritten int64, latencyMs int64, err error) {
	if err != nil {
		atomic.AddUint64(&m.FailedOpsCount, 1)
		return
	}
	atomic.AddUint64(&m.UploadOpsCount, 1)
	atomic.AddUint64(&m.UploadBytesTotal, uint64(bytesWritten))
	m.mu.Lock()
	m.LastUploadLatencyMs = latencyMs
	m.LastWriteBps = bytesWritten * 1000 / max(1, latencyMs)
	m.mu.Unlock()
	m.BroadcastEvent("upload", fmt.Sprintf("Uploaded %d bytes in %dms", bytesWritten, latencyMs))
}

func (m *StorageMetrics) RecordDownload(bytesRead int64, latencyMs int64, err error) {
	if err != nil {
		atomic.AddUint64(&m.FailedOpsCount, 1)
		return
	}
	atomic.AddUint64(&m.DownloadOpsCount, 1)
	atomic.AddUint64(&m.DownloadBytesTotal, uint64(bytesRead))
	m.mu.Lock()
	m.LastDownloadLatencyMs = latencyMs
	m.LastReadBps = bytesRead * 1000 / max(1, latencyMs)
	m.mu.Unlock()
	m.BroadcastEvent("download", fmt.Sprintf("Downloaded %d bytes in %dms", bytesRead, latencyMs))
}

func (m *StorageMetrics) RecordDeduplication(bytesSaved int64) {
	atomic.AddUint64(&m.DeduplicatedFilesCount, 1)
	atomic.AddUint64(&m.DeduplicatedBytesSaved, uint64(bytesSaved))
	m.BroadcastEvent("dedup", fmt.Sprintf("Deduplication saved %d bytes", bytesSaved))
}

func (m *StorageMetrics) RecordDelete() {
	atomic.AddUint64(&m.DeleteOpsCount, 1)
	m.BroadcastEvent("delete", "File deletion processed")
}

// SubscribeEvents registers a new SSE event listener channel.
func (m *StorageMetrics) SubscribeEvents() chan string {
	ch := make(chan string, 16)
	m.subMu.Lock()
	m.subscribers[ch] = true
	m.subMu.Unlock()
	return ch
}

func (m *StorageMetrics) UnsubscribeEvents(ch chan string) {
	m.subMu.Lock()
	delete(m.subscribers, ch)
	close(ch)
	m.subMu.Unlock()
}

func (m *StorageMetrics) BroadcastEvent(eventType, message string) {
	evt := map[string]any{
		"event":     eventType,
		"message":   message,
		"timestamp": time.Now().UTC().Format(time.RFC3339Nano),
	}
	data, _ := json.Marshal(evt)
	eventStr := string(data)

	m.subMu.Lock()
	defer m.subMu.Unlock()
	for ch := range m.subscribers {
		select {
		case ch <- eventStr:
		default:
		}
	}
}

// GetMetricsSummary combines runtime OS stats, storage totals, and operational metrics.
func (m *StorageMetrics) GetMetricsSummary(meta *MetadataStore, fs *FileServer) map[string]any {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)

	var logicalSize int64
	var physicalSize int64
	var fileCount int

	if meta != nil {
		files, _ := meta.GetAll()
		fileCount = len(files)
		logicalSize, physicalSize = usage(files, "", "")
	}
	m.mu.RLock()
	lastUpLat := m.LastUploadLatencyMs
	lastDownLat := m.LastDownloadLatencyMs
	readBps, writeBps := m.LastReadBps, m.LastWriteBps
	m.mu.RUnlock()

	upCount := atomic.LoadUint64(&m.UploadOpsCount)
	downCount := atomic.LoadUint64(&m.DownloadOpsCount)
	delCount := atomic.LoadUint64(&m.DeleteOpsCount)
	failCount := atomic.LoadUint64(&m.FailedOpsCount)
	upBytes := atomic.LoadUint64(&m.UploadBytesTotal)
	downBytes := atomic.LoadUint64(&m.DownloadBytesTotal)
	uploads := atomic.LoadInt64(&m.ActiveTransfers)
	downloads := atomic.LoadInt64(&m.ActiveDownloads)
	activeTransfers := uploads + downloads
	dedupBytes := atomic.LoadUint64(&m.DeduplicatedBytesSaved)
	dedupFiles := atomic.LoadUint64(&m.DeduplicatedFilesCount)

	return map[string]any{
		// Flat properties for frontend StorageMetrics interface
		"totalUploads":       upCount,
		"totalDownloads":     downCount,
		"totalDeletes":       delCount,
		"bytesUploaded":      upBytes,
		"bytesDownloaded":    downBytes,
		"activeUploads":      uploads,
		"activeDownloads":    downloads,
		"failedOperations":   failCount,
		"readLatencyAvgMs":   lastDownLat,
		"writeLatencyAvgMs":  lastUpLat,
		"readThroughputBps":  readBps,
		"writeThroughputBps": writeBps,
		"memoryAllocBytes":   mem.Alloc,
		"goroutines":         runtime.NumGoroutine(),
		"timestamp":          time.Now().UTC().Format(time.RFC3339),

		// Nested structures for backwards compatibility
		"system": map[string]any{
			"allocMemoryBytes": mem.Alloc,
			"totalAllocBytes":  mem.TotalAlloc,
			"sysMemoryBytes":   mem.Sys,
			"goroutines":       runtime.NumGoroutine(),
			"numGC":            mem.NumGC,
		},
		"storage": map[string]any{
			"fileCount":         fileCount,
			"logicalDataBytes":  logicalSize,
			"physicalDataBytes": physicalSize,
			"dedupSavingsBytes": dedupBytes,
			"dedupFilesCount":   dedupFiles,
		},
		"operations": map[string]any{
			"uploadCount":           upCount,
			"downloadCount":         downCount,
			"deleteCount":           delCount,
			"failedCount":           failCount,
			"uploadBytesTotal":      upBytes,
			"downloadBytesTotal":    downBytes,
			"activeTransfers":       activeTransfers,
			"lastUploadLatencyMs":   lastUpLat,
			"lastDownloadLatencyMs": lastDownLat,
		},
	}
}

// PrometheusText returns metrics formatted in Prometheus standard exporter format.
func (m *StorageMetrics) PrometheusText(meta *MetadataStore) string {
	summary := m.GetMetricsSummary(meta, nil)
	ops := summary["operations"].(map[string]any)
	storage := summary["storage"].(map[string]any)
	sys := summary["system"].(map[string]any)

	return fmt.Sprintf(`# HELP hydra_uploads_total Total successful uploads
# TYPE hydra_uploads_total counter
hydra_uploads_total %v

# HELP hydra_downloads_total Total successful downloads
# TYPE hydra_downloads_total counter
hydra_downloads_total %v

# HELP hydra_failures_total Total failed storage operations
# TYPE hydra_failures_total counter
hydra_failures_total %v

# HELP hydra_logical_bytes Total logical stored bytes
# TYPE hydra_logical_bytes gauge
hydra_logical_bytes %v

# HELP hydra_physical_bytes Total physical storage consumed
# TYPE hydra_physical_bytes gauge
hydra_physical_bytes %v

# HELP hydra_goroutines Active Go routines
# TYPE hydra_goroutines gauge
hydra_goroutines %v
`, ops["uploadCount"], ops["downloadCount"], ops["failedCount"],
		storage["logicalDataBytes"], storage["physicalDataBytes"], sys["goroutines"])
}

// HandleSSE streams real-time system events to connected dashboard clients.
func (m *StorageMetrics) HandleSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch := m.SubscribeEvents()
	defer m.UnsubscribeEvents(ch)

	controller := http.NewResponseController(w)
	_ = controller.SetWriteDeadline(time.Now().Add(30 * time.Second))
	// Send initial greeting
	fmt.Fprintf(w, "data: %s\n\n", `{"event":"connected","message":"Hydra-PQC 2.0 real-time SSE stream connected"}`)
	flusher.Flush()

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case msg, ok := <-ch:
			_ = controller.SetWriteDeadline(time.Now().Add(30 * time.Second))
			role, err := getRoleFromRequest(r)
			if !ok || err != nil {
				return
			}
			if role != "admin" {
				var event struct {
					Event   string `json:"event"`
					Message string `json:"message"`
				}
				if json.Unmarshal([]byte(msg), &event) != nil {
					continue
				}
				switch event.Event {
				case "upload", "delete", "node", "recovery":
				case "change":
					switch event.Message {
					case "/v1/files/versions/restore", "/v1/snapshots/restore", "/v1/backups/restore", "/v1/protection/migrate":
					default:
						continue
					}
				default:
					continue
				}
				msg = `{"event":"files","message":"Shared files changed"}`
			}
			fmt.Fprintf(w, "data: %s\n\n", msg)
			flusher.Flush()
		case <-ticker.C:
			_ = controller.SetWriteDeadline(time.Now().Add(30 * time.Second))
			if _, err := getRoleFromRequest(r); err != nil {
				return
			}
			// Keepalive heartbeat
			fmt.Fprintf(w, ": keepalive\n\n")
			flusher.Flush()
		}
	}
}
