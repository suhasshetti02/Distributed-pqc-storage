package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
)

const (
	DefaultChunkSize = 4 * 1024 * 1024 // 4 MiB streaming chunk size
)

// StreamProcessor manages bounded-memory spooling and incremental hashing
// for large-file upload and download pipelines.
type StreamProcessor struct {
	chunkSize int
}

func NewStreamProcessor(chunkSize int) *StreamProcessor {
	if chunkSize <= 0 {
		chunkSize = DefaultChunkSize
	}
	return &StreamProcessor{chunkSize: chunkSize}
}

// SpoolToTemp streams from reader to a temporary file while incrementally computing SHA-256 CID.
// RAM usage is strictly bounded by buffer size regardless of total file size.
func (sp *StreamProcessor) SpoolToTemp(r io.Reader) (tempFile *os.File, cid string, size int64, cleanup func(), err error) {
	tmp, err := os.CreateTemp("", "hydra-stream-spool-*.tmp")
	if err != nil {
		return nil, "", 0, nil, fmt.Errorf("failed to create streaming spool file: %w", err)
	}

	hasher := sha256.New()
	buf := make([]byte, 64*1024) // 64 KiB transfer buffer for bounded memory

	tee := io.TeeReader(r, hasher)
	written, err := io.CopyBuffer(tmp, tee, buf)
	if err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return nil, "", 0, nil, fmt.Errorf("streaming write failed: %w", err)
	}

	cid = hex.EncodeToString(hasher.Sum(nil))
	size = written

	// Seek back to start of temp file for reading
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return nil, "", 0, nil, fmt.Errorf("failed to seek spool file: %w", err)
	}

	cleanup = func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}

	return tmp, cid, size, cleanup, nil
}

// StreamAndVerify joins and writes reconstructed data to destination while verifying overall SHA-256 CID.
func (sp *StreamProcessor) StreamAndVerify(data []byte, expectedCID string, dst io.Writer) error {
	hasher := sha256.New()
	hasher.Write(data)
	computedCID := hex.EncodeToString(hasher.Sum(nil))

	if computedCID != expectedCID {
		return fmt.Errorf("streaming integrity check failed: computed CID %s != expected CID %s", computedCID, expectedCID)
	}

	_, err := dst.Write(data)
	return err
}
