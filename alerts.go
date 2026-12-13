package main

import (
	"fmt"
	"strings"
	"sync"
)

type AlertManager struct {
	mu      sync.Mutex
	meta    *MetadataStore
	metrics *StorageMetrics
}

func NewAlertManager(meta *MetadataStore, metrics *StorageMetrics) *AlertManager {
	return &AlertManager{
		meta:    meta,
		metrics: metrics,
	}
}

func (am *AlertManager) TriggerAlert(severity, category, title, message, nodeID string) (*AlertRecord, error) {
	am.mu.Lock()
	defer am.mu.Unlock()

	fingerprint := fmt.Sprintf("%s:%s:%s", category, title, nodeID)
	record := AlertRecord{
		Fingerprint: fingerprint,
		Severity:    severity,
		Category:    category,
		Title:       title,
		Message:     message,
		NodeID:      nodeID,
	}

	saved, err := am.meta.SaveAlert(record)
	if err != nil {
		return nil, err
	}

	// Broadcast via SSE event bus
	if am.metrics != nil {
		am.metrics.BroadcastEvent(
			fmt.Sprintf("ALERT_%s", strings.ToUpper(category)),
			fmt.Sprintf("[%s] %s: %s", strings.ToUpper(severity), title, message),
		)
	}

	return &saved, nil
}

func (am *AlertManager) ListAlerts(status string) ([]AlertRecord, error) {
	return am.meta.ListAlerts(status, 100)
}

func (am *AlertManager) Acknowledge(alertID string) error {
	return am.meta.AcknowledgeAlert(alertID)
}

func (am *AlertManager) Resolve(alertID string) error {
	return am.meta.ResolveAlert(alertID)
}
