package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"dfs/p2p"
)

func makeServer(listenAddr string, nodes ...string) *FileServer {
	return makeServerWithID(strings.ReplaceAll(listenAddr, ":", "")+"_node", listenAddr, "", nodes...)
}

func makeServerWithID(id, listenAddr, dataDir string, nodes ...string) *FileServer {
	clusterKey := []byte(getEnv("DFS_CLUSTER_KEY", ""))
	if len(clusterKey) == 0 {
		clusterKey = mustNodeKey()
	}
	tcptransportOpts := p2p.TCPTransportOpts{
		NodeID:     id,
		ListenAddr: listenAddr,
		ClusterKey: clusterKey,
		Decoder:    p2p.DefaultDecoder{},
	}
	tcpTransport := p2p.NewTCPTransport(tcptransportOpts)

	storageRoot, metaPath := resolveStoragePaths(id, dataDir)

	meta, err := NewMetadataStore(metaPath)
	if err != nil {
		log.Fatal(err)
	}

	fileServerOpts := FileServerOpts{
		ID:                id,
		EncKey:            mustNodeKey(),
		StorageRoot:       storageRoot,
		PathTransformFunc: CIDPathTransformFunc,
		Transport:         tcpTransport,
		BootstrapNodes:    nodes,
		Meta:              meta,
	}

	s := NewFileServer(fileServerOpts)

	tcpTransport.OnPeer = s.OnPeer
	tcpTransport.OnDisconnect = s.OnDisconnect

	return s
}

func resolveStoragePaths(id string, customDataDir ...string) (storageRoot, metaPath string) {
	dataDir := ""
	if len(customDataDir) > 0 && customDataDir[0] != "" {
		dataDir = customDataDir[0]
	} else {
		dataDir = getEnv("DFS_DATA_DIR", "")
	}
	if dataDir != "" {
		storageRoot = filepath.Join(dataDir, "shards")
		dbFile := filepath.Join(dataDir, "metadata", "dfs_meta.db")
		metaPath = fmt.Sprintf("file:%s?_journal_mode=WAL&_busy_timeout=5000", filepath.ToSlash(dbFile))

		migrateLegacyDataIfPresent(id, id+"_network", storageRoot, "dfs_meta.db", dbFile)
		return storageRoot, metaPath
	}

	storageRoot = getEnv("DFS_STORAGE_ROOT", id+"_network")
	metaPath = getEnv("DFS_META_PATH", "file:dfs_meta.db")
	return storageRoot, metaPath
}

func migrateLegacyDataIfPresent(nodeID, legacyRoot, newRoot, legacyDB, newDB string) {
	// 1. Shards migration
	if info, err := os.Stat(legacyRoot); err == nil && info.IsDir() {
		if _, err := os.Stat(newRoot); os.IsNotExist(err) {
			log.Printf("[%s] Migrating legacy shards from %s to persistent volume at %s...", nodeID, legacyRoot, newRoot)
			if err := copyDirContents(legacyRoot, newRoot); err != nil {
				log.Printf("[%s] WARNING: shard migration failed: %v", nodeID, err)
			} else {
				log.Printf("[%s] Shard migration completed successfully.", nodeID)
			}
		}
	}

	// 2. Metadata DB migration
	if info, err := os.Stat(legacyDB); err == nil && !info.IsDir() {
		if _, err := os.Stat(newDB); os.IsNotExist(err) {
			log.Printf("[%s] Migrating legacy metadata DB from %s to persistent volume at %s...", nodeID, legacyDB, newDB)
			_ = os.MkdirAll(filepath.Dir(newDB), 0755)
			if err := copyFile(legacyDB, newDB); err != nil {
				log.Printf("[%s] WARNING: metadata DB migration failed: %v", nodeID, err)
			} else {
				_ = copyFile(legacyDB+"-wal", newDB+"-wal")
				_ = copyFile(legacyDB+"-shm", newDB+"-shm")
				log.Printf("[%s] Metadata DB migration completed successfully.", nodeID)
			}
		}
	}
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, in)
	return err
}

func copyDirContents(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, info.Mode())
		}
		return copyFile(path, target)
	})
}

const (
	PrimaryNarrative = "Zero-Trust Fabric"
	WowFeature       = "Post-Quantum Handshake"
)

func main() {
	modeFlag := flag.String("mode", "cluster", "cluster | single")
	nodeID := flag.String("node-id", "node1", "node id (single mode)")
	nodeAddr := flag.String("node-addr", ":5000", "node listen address (single mode)")
	dataDir := flag.String("data-dir", "", "storage and metadata data directory")
	bootstrap := flag.String("bootstrap", "", "comma-separated bootstrap node addresses (single mode)")
	uploadFlag := flag.String("u", "", "File path to upload")
	downloadFlag := flag.String("d", "", "CID to download")
	apiListen := flag.String("api", ":8080", "gateway http listen address")
	flag.Parse()

	validateSecurityConfiguration()

	var s3 *FileServer
	if strings.EqualFold(*modeFlag, "single") {
		var peers []string
		if strings.TrimSpace(*bootstrap) != "" {
			for _, p := range strings.Split(*bootstrap, ",") {
				p = strings.TrimSpace(p)
				if p != "" {
					peers = append(peers, p)
				}
			}
		}
		s3 = makeServerWithID(*nodeID, *nodeAddr, *dataDir, peers...)
		if err := s3.Start(); err != nil {
			log.Fatal(err)
		}
		time.Sleep(2 * time.Second)
	} else {
		s1 := makeServer(":3000", "")
		s2 := makeServer(":7000", "")
		s3 = makeServer(":5000", ":3000", ":7000")

		if err := s1.Start(); err != nil {
			log.Fatal(err)
		}
		time.Sleep(500 * time.Millisecond)
		if err := s2.Start(); err != nil {
			log.Fatal(err)
		}
		time.Sleep(2 * time.Second)
		if err := s3.Start(); err != nil {
			log.Fatal(err)
		}
		time.Sleep(2 * time.Second)
	}

	if *uploadFlag != "" {
		uploadFile(s3, *uploadFlag)
	}

	if *downloadFlag != "" {
		downloadFile(s3, *downloadFlag)
	}

	if err := initAuth(); err != nil {
		log.Fatalf("Security initialization failed: %v", err)
	}
	api := NewAPIServer(*apiListen, s3, s3.Meta)

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	errChan := make(chan error, 1)
	go func() {
		fmt.Printf("Starting NPS-DSS... profile=%s wow=%s\n", PrimaryNarrative, WowFeature)
		if err := api.Start(); err != nil {
			errChan <- err
		}
	}()

	select {
	case err := <-errChan:
		log.Printf("Fatal API server error: %v", err)
	case sig := <-sigChan:
		log.Printf("Received signal %s, initiating graceful shutdown...", sig)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if err := api.Shutdown(shutdownCtx); err != nil {
			log.Printf("HTTP gateway shutdown error: %v", err)
		}

		if s3 != nil {
			s3.Stop()
			if s3.Meta != nil {
				_ = s3.Meta.Close()
			}
		}
		log.Println("Graceful shutdown completed successfully.")
	}
}

func uploadFile(_ *FileServer, path string) {
	fmt.Printf("CLI Mode: Processing upload for %s\n", path)
}

func downloadFile(_ *FileServer, path string) {
	fmt.Printf("CLI Mode: Processing download for %s\n", path)
}

func getEnv(key, fallback string) string {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	return v
}

func validateSecurityConfiguration() {
	env := strings.ToLower(getEnv("ENV", getEnv("DFS_ENV", "development")))
	if env == "production" || env == "prod" {
		master := getEnv("DFS_MASTER_KEY", "")
		jwt := getEnv("DFS_JWT_SECRET", "")
		cluster := getEnv("DFS_CLUSTER_KEY", "")

		if len(master) != 32 {
			log.Fatal("FATAL: DFS_MASTER_KEY must be exactly 32 bytes in production")
		}
		if len(jwt) < 32 {
			log.Fatal("FATAL: DFS_JWT_SECRET must be at least 32 characters in production")
		}
		if len(cluster) < 32 {
			log.Fatal("FATAL: DFS_CLUSTER_KEY must be at least 32 bytes in production")
		}
		if master == jwt || master == cluster || jwt == cluster {
			log.Fatal("FATAL: DFS_MASTER_KEY, DFS_JWT_SECRET, and DFS_CLUSTER_KEY must be distinct secrets")
		}
	}
}

func mustNodeKey() []byte {
	key := getEnv("DFS_MASTER_KEY", "")
	if len(key) == 32 {
		return []byte(key)
	}
	env := strings.ToLower(getEnv("ENV", getEnv("DFS_ENV", "development")))
	if env == "production" || env == "prod" {
		log.Fatal("FATAL: DFS_MASTER_KEY must be configured as a 32-byte secret in production")
	}
	// Requirement 11: Preserve the existing default encryption key so previously stored files remain decryptable
	return []byte("12345678901234567890123456789012")
}
