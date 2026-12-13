package main

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
)

const defaultRootFolderName = "network"

func CASPathTransformFunc(key string) PathKey {

	hash := sha1.Sum([]byte(key))
	hashStr := hex.EncodeToString(hash[:])

	blocksize := 5
	slicelen := len(hashStr) / blocksize
	paths := make([]string, slicelen)

	for i := 0; i < slicelen; i++ {
		from, to := i*blocksize, (i*blocksize)+blocksize
		paths[i] = hashStr[from:to]
	}

	return PathKey{
		PathName: strings.Join(paths, "/"),
		Filename: hashStr,
	}
}

func CIDPathTransformFunc(key string) PathKey {
	if len(key) < 6 {
		return PathKey{PathName: "", Filename: key}
	}
	return PathKey{
		PathName: strings.Join([]string{key[:2], key[2:4], key[4:6]}, "/"),
		Filename: key,
	}
}

type PathTransformFunc func(string) PathKey

type PathKey struct {
	PathName string
	Filename string
}

func (p PathKey) FirstPathName() string {
	paths := strings.Split(p.PathName, "/")
	if len(paths) == 0 {
		return ""
	}
	return paths[0]
}

func (p PathKey) FullPath() string {
	if p.PathName == "" {
		return p.Filename
	}
	return fmt.Sprintf("%s/%s", p.PathName, p.Filename)
}

func CIDFromBytes(data []byte) string {
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

type StoreOpts struct {
	// Root is the folder name of the root, containing all the folders/files of the system.
	Root              string
	PathTransformFunc PathTransformFunc
}

var DefaultPathTransformFunc = func(key string) PathKey {
	return PathKey{
		PathName: key,
		Filename: key,
	}
}

type Store struct {
	StoreOpts
}

func NewStore(opts StoreOpts) *Store {
	if opts.PathTransformFunc == nil {
		opts.PathTransformFunc = DefaultPathTransformFunc
	}
	if len(opts.Root) == 0 {
		opts.Root = defaultRootFolderName
	}
	return &Store{
		StoreOpts: opts,
	}
}

func (s *Store) Has(id string, key string) bool {
	pathKey := s.PathTransformFunc(key)
	fullPathWithRoot := fmt.Sprintf("%s/%s/%s", s.Root, id, pathKey.FullPath())

	_, err := os.Stat(fullPathWithRoot)
	return !errors.Is(err, os.ErrNotExist)
}

func (s *Store) Clear() error {
	return os.RemoveAll(s.Root)
}

func (s *Store) Delete(id string, key string) error {
	pathKey := s.PathTransformFunc(key)

	defer func() {
		log.Printf("deleted [%s] from disk", pathKey.Filename)
	}()
	firstPathNameWithRoot := fmt.Sprintf("%s/%s/%s", s.Root, id, pathKey.FirstPathName())
	return os.RemoveAll(firstPathNameWithRoot)
}

func (s *Store) atomicWrite(id string, key string, writeFn func(w io.Writer) (int64, error)) (int64, error) {
	pathKey := s.PathTransformFunc(key)
	pathNameWithRoot := fmt.Sprintf("%s/%s/%s", s.Root, id, pathKey.PathName)
	if err := os.MkdirAll(pathNameWithRoot, 0755); err != nil {
		return 0, err
	}

	fullPathWithRoot := fmt.Sprintf("%s/%s/%s", s.Root, id, pathKey.FullPath())
	tmpFile, err := os.CreateTemp(pathNameWithRoot, ".shard-*.tmp")
	if err != nil {
		return 0, err
	}
	tmpPath := tmpFile.Name()

	n, err := writeFn(tmpFile)
	if err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return n, err
	}

	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return n, err
	}

	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return n, err
	}

	if err := os.Rename(tmpPath, fullPathWithRoot); err != nil {
		_ = os.Remove(tmpPath)
		return n, err
	}

	return n, nil
}

func (s *Store) Write(id string, key string, r io.Reader) (int64, error) {
	return s.writeStream(id, key, r)
}

func (s *Store) WriteDecrypt(encKey []byte, id string, key string, r io.Reader) (int64, error) {
	return s.atomicWrite(id, key, func(w io.Writer) (int64, error) {
		n, err := copyDecrypt(encKey, r, w)
		return int64(n), err
	})
}

func (s *Store) WriteEncrypt(encKey []byte, id string, key string, r io.Reader) (int64, error) {
	return s.atomicWrite(id, key, func(w io.Writer) (int64, error) {
		n, err := copyEncrypt(encKey, r, w)
		return int64(n), err
	})
}

func (s *Store) writeStream(id string, key string, r io.Reader) (int64, error) {
	return s.atomicWrite(id, key, func(w io.Writer) (int64, error) {
		return io.Copy(w, r)
	})
}

func (s *Store) Read(id string, key string) (int64, io.ReadCloser, error) {
	return s.readStream(id, key)
}

func (s *Store) readStream(id string, key string) (int64, io.ReadCloser, error) {
	pathKey := s.PathTransformFunc(key)
	fullPathWithRoot := fmt.Sprintf("%s/%s/%s", s.Root, id, pathKey.FullPath())

	file, err := os.Open(fullPathWithRoot)
	if err != nil {
		return 0, nil, err
	}

	fi, err := file.Stat()
	if err != nil {
		file.Close()
		return 0, nil, err
	}

	return fi.Size(), file, nil
}
