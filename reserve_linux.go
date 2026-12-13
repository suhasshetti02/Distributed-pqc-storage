package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// The Docker lab volumes share one Linux backing filesystem. Hold unused
// thick capacity on that filesystem, separately from immutable shard files.
func reserveSpace(dir, id string, size int64) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, fmt.Sprintf("%x.reserve", sha256.Sum256([]byte(id))))
	if size == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("invalid reservation file")
	}
	if size <= info.Size() {
		return f.Truncate(size)
	}
	var stat syscall.Statfs_t
	if err := syscall.Fstatfs(int(f.Fd()), &stat); err != nil {
		return err
	}
	if int64(stat.Bavail)*int64(stat.Bsize)-(size-info.Size()) < 256<<20 {
		return fmt.Errorf("insufficient disk headroom")
	}
	return syscall.Fallocate(int(f.Fd()), 0, info.Size(), size-info.Size())
}
