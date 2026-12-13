package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"sync"
)

// A legacy manifest has one stripe with no recorded stripe length.
func stripes(file FileRecord, policy ProtectionPolicy) ([]FileRecord, error) {
	width := policy.TotalShards
	if width < 1 || len(file.Shards)%width != 0 {
		return nil, fmt.Errorf("invalid stripe width")
	}
	var result []FileRecord
	var total int64
	for start := 0; start < len(file.Shards); start += width {
		part := file
		part.Shards = file.Shards[start : start+width]
		if part.Shards[0].StripeBytes > 0 {
			part.OriginalSize = part.Shards[0].StripeBytes
		}
		for i, shard := range part.Shards {
			if shard.Index != i || shard.StripeBytes != part.Shards[0].StripeBytes {
				return nil, fmt.Errorf("invalid stripe manifest")
			}
		}
		total += part.OriginalSize
		result = append(result, part)
	}
	if total != file.OriginalSize {
		return nil, fmt.Errorf("incorrect object length")
	}
	return result, nil
}

func (fs *FileServer) storeStripes(src io.Reader, size int64, policy ProtectionPolicy, nodes []string) ([]ShardMeta, int64, error) {
	if len(nodes) < policy.TotalShards {
		return nil, 0, fmt.Errorf("insufficient placement targets")
	}
	buf := make([]byte, min(size, DefaultChunkSize))
	var manifest []ShardMeta
	var physical int64
	for remaining := size; remaining > 0; {
		block := buf[:min(int64(len(buf)), remaining)]
		if _, err := io.ReadFull(src, block); err != nil {
			return nil, 0, err
		}
		parts, err := EncodeDataWithPolicy(policy, block)
		if err != nil {
			return nil, 0, err
		}
		for i, part := range parts {
			digest := sha256.Sum256(part)
			cid := hex.EncodeToString(digest[:])
			sealed, err := EncryptData(fs.EncKey, part)
			if err != nil {
				return nil, 0, err
			}
			if err = fs.StoreShard(nodes[i], cid, bytes.NewReader(sealed)); err != nil {
				return nil, 0, err
			}
			physical += int64(len(sealed))
			manifest = append(manifest, ShardMeta{Index: i, CID: cid, NodeID: nodes[i], StripeBytes: int64(len(block))})
		}
		remaining -= int64(len(block))
	}
	return manifest, physical, nil
}

func (fs *FileServer) readStripe(part FileRecord, policy ProtectionPolicy) ([]byte, error) {
	pieces := make([][]byte, policy.TotalShards)
	var wg sync.WaitGroup
	for _, sm := range part.Shards {
		wg.Go(func() {
			data, err := fs.GetShard(sm.NodeID, sm.CID)
			if err == nil && hashKey(string(data)) == sm.CID {
				pieces[sm.Index] = data
			}
		})
	}
	wg.Wait()
	return ReconstructDataWithPolicy(policy, pieces, part.OriginalSize)
}

// Verify before committing a successful HTTP response, even if the last stripe fails.
func (fs *FileServer) verifiedFile(file FileRecord, policy ProtectionPolicy) (*os.File, error) {
	groups, err := stripes(file, policy)
	if err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp("", "hydra-verified-*")
	if err != nil {
		return nil, err
	}
	digest := sha256.New()
	dst := io.MultiWriter(tmp, digest)
	for _, group := range groups {
		data, readErr := fs.readStripe(group, policy)
		if readErr != nil {
			removeSpool(tmp)
			return nil, readErr
		}
		if _, err = dst.Write(data); err != nil {
			removeSpool(tmp)
			return nil, err
		}
	}
	if hex.EncodeToString(digest.Sum(nil)) != file.CID {
		removeSpool(tmp)
		return nil, fmt.Errorf("plaintext integrity check failed")
	}
	if _, err = tmp.Seek(0, io.SeekStart); err != nil {
		removeSpool(tmp)
		return nil, err
	}
	return tmp, nil
}
func removeSpool(tmp *os.File) {
	tmp.Close()
	os.Remove(tmp.Name())
}
