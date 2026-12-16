package main

import (
	"bytes"
	"encoding/gob"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"dfs/p2p"
)

type FileServerOpts struct {
	ID                string
	EncKey            []byte
	StorageRoot       string
	PathTransformFunc PathTransformFunc
	Transport         p2p.Transport
	BootstrapNodes    []string
	Meta              *MetadataStore
}

type shardResponse struct {
	data []byte
	err  error
}

type pendingRequest struct {
	reqID          string
	key            string // Expected shard CID
	expectedNodeID string
	ch             chan shardResponse
}

type peerEntry struct {
	peer      p2p.Peer
	connID    uint64
	lastSeen  time.Time
	latencyMs int64
}

type PeerInfo struct {
	ID        string    `json:"id"`
	Addr      string    `json:"addr"`
	Status    string    `json:"status"`
	LastSeen  time.Time `json:"lastSeen"`
	LatencyMs int64     `json:"latencyMs"`
}

type FileServer struct {
	lab        *labJournal
	operations sync.RWMutex
	FileServerOpts

	peerLock    sync.Mutex
	peers       map[string]*peerEntry
	connCounter uint64
	store       *Store
	recovery    *RecoveryEngine
	quitch      chan struct{}

	reqMu       sync.Mutex
	reqCounter  uint64
	pendingReqs map[string]*pendingRequest
	legacyReqs  map[string][]*pendingRequest
}

func NewFileServer(opts FileServerOpts) *FileServer {
	storeOpts := StoreOpts{
		Root:              opts.StorageRoot,
		PathTransformFunc: opts.PathTransformFunc,
	}

	fs := &FileServer{
		FileServerOpts: opts,
		store:          NewStore(storeOpts),
		quitch:         make(chan struct{}),
		peers:          make(map[string]*peerEntry),
		pendingReqs:    make(map[string]*pendingRequest),
		legacyReqs:     make(map[string][]*pendingRequest),
	}
	if fs.ID == "node1" && os.Getenv("HYDRA_FAULT_LAB") == "isolated" {
		fs.lab = &labJournal{seconds: demoDelay()}
	}
	fs.recovery = NewRecoveryEngine(fs, opts.Meta)
	return fs
}

func (s *FileServer) Peers() []string {
	s.peerLock.Lock()
	defer s.peerLock.Unlock()
	res := make([]string, 0, len(s.peers))
	for id := range s.peers {
		res = append(res, id)
	}
	return res
}

func (s *FileServer) PeerInfos() []PeerInfo {
	s.peerLock.Lock()
	defer s.peerLock.Unlock()
	res := make([]PeerInfo, 0, len(s.peers))
	now := time.Now()
	for id, entry := range s.peers {
		addr := ""
		if entry.peer != nil && entry.peer.RemoteAddr() != nil {
			addr = entry.peer.RemoteAddr().String()
		}
		status := "HEALTHY"
		if now.Sub(entry.lastSeen) > 6*time.Second {
			status = "DEGRADED"
		}
		res = append(res, PeerInfo{
			ID:        id,
			Addr:      addr,
			Status:    status,
			LastSeen:  entry.lastSeen,
			LatencyMs: entry.latencyMs,
		})
	}
	return res
}

func (s *FileServer) getPeer(nodeID string) (p2p.Peer, bool) {
	s.peerLock.Lock()
	defer s.peerLock.Unlock()
	entry, ok := s.peers[nodeID]
	if !ok || entry == nil {
		return nil, false
	}
	return entry.peer, true
}

func (s *FileServer) OnDisconnect(p p2p.Peer) {
	nodeID := p.RemoteNodeID()
	s.peerLock.Lock()
	defer s.peerLock.Unlock()

	// Guarantee that old connections cannot remove newer active connections!
	if current, ok := s.peers[nodeID]; ok && current.peer == p {
		delete(s.peers, nodeID)
		s.lab.add(labEvent{Kind: "offline", Node: nodeID})
		s.scheduleDemoLocked(nodeID)
		GlobalMetrics.BroadcastEvent("node", nodeID+" disconnected")
		log.Printf("[%s] disconnected from remote %s (conn %d)", s.ID, nodeID, current.connID)
	}
}

func (s *FileServer) Start() error {
	if err := s.Transport.ListenAndAccept(); err != nil {
		return err
	}

	s.bootstrapNetwork()
	go s.startReconnectSupervisor()
	go s.loop()

	return nil
}

func (s *FileServer) Stop() {
	select {
	case <-s.quitch:
		return
	default:
		close(s.quitch)
	}

	s.peerLock.Lock()
	for id, entry := range s.peers {
		if entry != nil && entry.peer != nil {
			_ = entry.peer.Close()
		}
		delete(s.peers, id)
	}
	s.peerLock.Unlock()

	if s.Transport != nil {
		_ = s.Transport.Close()
	}
}

func (s *FileServer) bootstrapNetwork() {
	for _, addr := range s.BootstrapNodes {
		if len(addr) == 0 {
			continue
		}

		go func(addr string) {
			for {
				select {
				case <-s.quitch:
					return
				default:
				}

				s.peerLock.Lock()
				count := len(s.peers)
				s.peerLock.Unlock()

				if count >= 4 {
					log.Printf("[%s] FULL MESH ESTABLISHED (4/4 peers). Ready.", s.ID)
					break
				}

				log.Printf("[%s] Mesh Discovery: %d/4 peers found. Retrying %s...", s.ID, count, addr)
				if err := s.Transport.Dial(addr); err != nil {
					log.Printf("dial error: %v", err)
				}
				time.Sleep(time.Second * 3)
			}
		}(addr)
	}
}

func (s *FileServer) startReconnectSupervisor() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	var backoffMu sync.Mutex
	backoffs := make(map[string]time.Duration)

	for {
		select {
		case <-s.quitch:
			return
		case <-ticker.C:
			connectedAddrs := make(map[string]bool)
			s.peerLock.Lock()
			for _, entry := range s.peers {
				if entry.peer != nil && entry.peer.RemoteAddr() != nil {
					remote := entry.peer.RemoteAddr().String()
					connectedAddrs[remote] = true
					// Compose peers share a listening port but incoming sockets use ephemeral ports.
					host, _, err := net.SplitHostPort(remote)
					_, port, portErr := net.SplitHostPort(s.Transport.Addr())
					if err == nil && portErr == nil && net.ParseIP(host) != nil && !net.ParseIP(host).IsLoopback() {
						connectedAddrs[net.JoinHostPort(host, port)] = true
					}
				}
			}
			s.peerLock.Unlock()

			for _, addr := range s.BootstrapNodes {
				backoffMu.Lock()
				if len(addr) == 0 || connectedAddrs[addr] {
					backoffs[addr] = time.Second
					backoffMu.Unlock()
					continue
				}

				cur := backoffs[addr]
				if cur < time.Second {
					cur = time.Second
				}
				backoffMu.Unlock()

				go func(targetAddr string, d time.Duration) {
					if err := s.Transport.Dial(targetAddr); err != nil {
						next := d * 2
						if next > 30*time.Second {
							next = 30 * time.Second
						}
						backoffMu.Lock()
						backoffs[targetAddr] = next
						backoffMu.Unlock()
					} else {
						backoffMu.Lock()
						backoffs[targetAddr] = time.Second
						backoffMu.Unlock()
					}
				}(addr, cur)
			}
		}
	}
}

func (s *FileServer) OnPeer(p p2p.Peer) error {
	nodeID := p.RemoteNodeID()
	connID := atomic.AddUint64(&s.connCounter, 1)

	s.peerLock.Lock()
	oldEntry, exists := s.peers[nodeID]
	s.peers[nodeID] = &peerEntry{
		peer:     p,
		connID:   connID,
		lastSeen: time.Now(),
	}
	if !exists && s.lab != nil {
		s.lab.add(labEvent{Kind: "online", Node: nodeID})
		if _, ok := s.lab.pending[nodeID]; ok {
			delete(s.lab.pending, nodeID)
			if len(s.lab.pending) == 0 && len(s.peers) < 5 {
				go s.performSelfHealing()
			}
			s.lab.add(labEvent{Kind: "cancelled", Node: nodeID})
		}
	}
	s.peerLock.Unlock()

	if exists && oldEntry != nil && oldEntry.peer != p {
		log.Printf("[%s] closing replaced peer connection to %s (old conn %d)", s.ID, nodeID, oldEntry.connID)
		_ = oldEntry.peer.Close()
	}

	log.Printf("[%s] connected to remote %s (conn %d)", s.ID, nodeID, connID)
	if !exists {
		GlobalMetrics.BroadcastEvent("node", nodeID+" connected")
	}

	// Anti-entropy reconciliation when a peer joins/reconnects
	go s.syncMetadataToPeer(p)

	return nil
}

func (s *FileServer) syncMetadataToPeer(p p2p.Peer) {
	if s.Meta == nil {
		return
	}
	records, err := s.Meta.GetAllWithTombstones()
	if err != nil {
		return
	}
	for _, rec := range records {
		msg := Message{
			Payload: MessageMetadataSync(rec),
		}
		var buf bytes.Buffer
		if err := gob.NewEncoder(&buf).Encode(msg); err == nil {
			_ = sendControlMessage(p, buf.Bytes())
		}
	}
}

func (s *FileServer) loop() {
	defer func() {
		log.Println("file server stopped due to error or quit action")
		s.Transport.Close()
	}()

	ticker := time.NewTicker(time.Second * 30)
	defer ticker.Stop()

	// During a rolling LAN restart the gateway may be healthy before all
	// existing shard holders have completed their first handshake.
	warming := os.Getenv("HYDRA_URL") != ""
	deadline := time.Now().Add(2 * time.Minute)
	heartbeatTicker := time.NewTicker(time.Second * 3)
	defer heartbeatTicker.Stop()

	for {
		select {
		case <-ticker.C:
			if warming && time.Now().Before(deadline) {
				continue
			}
			s.performSelfHealing()
		case <-heartbeatTicker.C:
			if warming && len(s.Peers()) >= 5 {
				warming = false
			}
			s.sendHeartbeatsAndPruneStale()
		case rpc := <-s.Transport.Consume():
			var msg Message
			if err := gob.NewDecoder(bytes.NewReader(rpc.Payload)).Decode(&msg); err != nil {
				log.Printf("decode error: %v", err)
				continue
			}

			if err := s.handleMessage(rpc.From, &msg); err != nil {
				log.Printf("handle message error: %v", err)
			}

		case <-s.quitch:
			return
		}
	}
}

func (s *FileServer) sendHeartbeatsAndPruneStale() {
	s.peerLock.Lock()
	now := time.Now()
	var stalePeers []*peerEntry
	var activePeers []p2p.Peer

	for id, entry := range s.peers {
		if now.Sub(entry.lastSeen) > 15*time.Second {
			log.Printf("[%s] Peer %s unresponsive (last seen %v ago). Pruning connection %d.", s.ID, id, now.Sub(entry.lastSeen), entry.connID)
			stalePeers = append(stalePeers, entry)
			delete(s.peers, id)
			s.lab.add(labEvent{Kind: "timeout", Node: id})
			s.scheduleDemoLocked(id)
			GlobalMetrics.BroadcastEvent("node", id+" heartbeat timeout")
		} else if entry.peer != nil {
			activePeers = append(activePeers, entry.peer)
		}
	}
	s.peerLock.Unlock()

	// Close pruned connections outside of lock
	for _, entry := range stalePeers {
		_ = entry.peer.Close()
	}

	if len(activePeers) == 0 {
		return
	}

	msg := Message{
		Payload: MessageHeartbeatPing{Timestamp: time.Now().UnixNano()},
	}
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(msg); err != nil {
		return
	}
	payloadBytes := buf.Bytes()

	for _, p := range activePeers {
		_ = sendControlMessage(p, payloadBytes)
	}
}

func (s *FileServer) handleMessage(from string, msg *Message) error {
	switch v := msg.Payload.(type) {
	case SweepRequest:
		return s.handleSweep(from, v)
	case SweepResponse:
		var err error
		if v.Error != "" {
			err = fmt.Errorf("%s", v.Error)
		}
		s.dispatchResponse(from, v.ID, "sweep:"+v.ID, []byte(strconv.Itoa(v.Count)), err)
		return nil
	case MessageStoreAck:
		var err error
		if v.Error != "" {
			err = fmt.Errorf("remote store: %s", v.Error)
		}
		s.dispatchResponse(from, v.RequestID, "store:"+v.Key, nil, err)
		return nil
	case MessageStoreFile:
		return s.handleMessageStoreFile(from, v)
	case MessageGetFile:
		return s.handleMessageGetFile(from, v)
	case MessageGetFileResponse:
		decrypted, err := decryptData(s.EncKey, v.Data)
		if err != nil {
			log.Printf("[%s] failed to decrypt remote shard %s (req %s): %v", s.ID, v.Key, v.RequestID, err)
		}
		s.dispatchResponse(from, v.RequestID, v.Key, decrypted, err)
		return err
	case MessageHeartbeatPing:
		resp := Message{
			Payload: MessageHeartbeatPong{
				EchoTimestamp: v.Timestamp,
			},
		}
		var buf bytes.Buffer
		if err := gob.NewEncoder(&buf).Encode(resp); err == nil {
			if peer, ok := s.getPeer(from); ok {
				_ = sendControlMessage(peer, buf.Bytes())
			}
		}
		return nil
	case MessageHeartbeatPong:
		now := time.Now()
		latency := (now.UnixNano() - v.EchoTimestamp) / int64(time.Millisecond)
		if latency < 0 {
			latency = 0
		}
		s.peerLock.Lock()
		if entry, ok := s.peers[from]; ok {
			entry.lastSeen = now
			entry.latencyMs = latency
		}
		s.peerLock.Unlock()
		return nil
	case MessageMetadataSync:
		rec := FileRecord(v)
		applied, err := s.Meta.UpsertRecord(rec)
		if err != nil {
			return err
		}
		if applied {
			log.Printf("[%s] Applied metadata sync for: %s (v%d). Propagating...", s.ID, rec.Key, rec.Version)
			go s.BroadcastMetadata(rec)
		}
		return nil
	case MessageDeleteFile:
		return s.store.Delete(s.ID, v.Key)
	}
	return nil
}

func (s *FileServer) generateRequestID() string {
	n := atomic.AddUint64(&s.reqCounter, 1)
	return fmt.Sprintf("%s-%d-%d", s.ID, time.Now().UnixNano(), n)
}

func (s *FileServer) registerPendingRequest(reqID, key, expectedNodeID string) chan shardResponse {
	ch := make(chan shardResponse, 1)
	req := &pendingRequest{
		reqID:          reqID,
		key:            key,
		expectedNodeID: expectedNodeID,
		ch:             ch,
	}

	s.reqMu.Lock()
	defer s.reqMu.Unlock()

	if reqID != "" {
		s.pendingReqs[reqID] = req
	}
	if key != "" {
		s.legacyReqs[key] = append(s.legacyReqs[key], req)
	}
	return ch
}

func (s *FileServer) unregisterPendingRequest(reqID, key string, ch chan shardResponse) {
	s.reqMu.Lock()
	defer s.reqMu.Unlock()

	if reqID != "" {
		if req, ok := s.pendingReqs[reqID]; ok && req.ch == ch {
			delete(s.pendingReqs, reqID)
		}
	}
	if key != "" {
		s.removeLegacyReqLocked(key, ch)
	}
}

func (s *FileServer) removeLegacyReqLocked(key string, ch chan shardResponse) {
	list := s.legacyReqs[key]
	for i, req := range list {
		if req.ch == ch {
			s.legacyReqs[key] = append(list[:i], list[i+1:]...)
			break
		}
	}
	if len(s.legacyReqs[key]) == 0 {
		delete(s.legacyReqs, key)
	}
}

func (s *FileServer) dispatchResponse(from, reqID, key string, data []byte, err error) {
	s.reqMu.Lock()
	var targetReq *pendingRequest

	if reqID != "" {
		if req, ok := s.pendingReqs[reqID]; ok {
			peerMatches := (req.expectedNodeID == "" || req.expectedNodeID == from)
			cidMatches := (req.key == "" || key == "" || req.key == key)

			if peerMatches && cidMatches {
				targetReq = req
				delete(s.pendingReqs, reqID)
				if key != "" {
					s.removeLegacyReqLocked(key, req.ch)
				}
			} else {
				log.Printf("[%s] rejecting response for req %s: peer match=%v (from %s vs expected %s), CID match=%v (key %s vs expected %s)",
					s.ID, reqID, peerMatches, from, req.expectedNodeID, cidMatches, key, req.key)
			}
		}
	}

	if targetReq == nil && reqID == "" && key != "" {
		list := s.legacyReqs[key]
		for i, req := range list {
			peerMatches := (req.expectedNodeID == "" || req.expectedNodeID == from)
			cidMatches := (req.key == "" || key == "" || req.key == key)
			if peerMatches && cidMatches {
				targetReq = req
				s.legacyReqs[key] = append(list[:i], list[i+1:]...)
				if req.reqID != "" {
					delete(s.pendingReqs, req.reqID)
				}
				break
			}
		}
		if len(s.legacyReqs[key]) == 0 {
			delete(s.legacyReqs, key)
		}
	}
	s.reqMu.Unlock()

	if targetReq != nil && targetReq.ch != nil {
		res := shardResponse{data: data, err: err}
		select {
		case targetReq.ch <- res:
		default:
		}
	}
}

func (s *FileServer) StoreShard(nodeID string, key string, r io.Reader) error {
	shardData, err := io.ReadAll(r)
	if err != nil {
		return err
	}

	if nodeID == s.ID {
		log.Printf("[%s] Storing shard locally: %s", s.ID, key)
		_, err := s.store.Write(s.ID, key, bytes.NewReader(shardData))
		return err
	}

	peer, ok := s.getPeer(nodeID)
	if !ok {
		return fmt.Errorf("node %s not found in mesh", nodeID)
	}

	log.Printf("[%s] Routing shard to remote node %s: %s", s.ID, nodeID, key)
	requestID := s.generateRequestID()
	pendingKey := "store:" + key
	ch := s.registerPendingRequest(requestID, pendingKey, nodeID)
	defer s.unregisterPendingRequest(requestID, pendingKey, ch)
	var buf bytes.Buffer
	msg := Message{
		Payload: MessageStoreFile{
			RequestID: requestID,
			Key:       key,
			Data:      shardData,
		},
	}
	if err := gob.NewEncoder(&buf).Encode(msg); err != nil {
		return err
	}

	if err := sendControlMessage(peer, buf.Bytes()); err != nil {
		return err
	}
	select {
	case result := <-ch:
		return result.err
	case <-time.After(30 * time.Second):
		return fmt.Errorf("store acknowledgement timeout from %s", nodeID)
	}
}

func (s *FileServer) GetShard(nodeID string, key string) ([]byte, error) {
	if nodeID == s.ID {
		_, r, err := s.store.Read(s.ID, key)
		if err != nil {
			return nil, err
		}
		defer r.Close()
		data, err := io.ReadAll(r)
		if err != nil {
			return nil, err
		}
		return decryptData(s.EncKey, data)
	}

	peer, ok := s.getPeer(nodeID)
	if !ok {
		return nil, fmt.Errorf("node %s not found in mesh", nodeID)
	}

	reqID := s.generateRequestID()
	ch := s.registerPendingRequest(reqID, key, nodeID)
	defer s.unregisterPendingRequest(reqID, key, ch)

	msg := Message{
		Payload: MessageGetFile{
			Key:       key,
			RequestID: reqID,
		},
	}

	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(msg); err != nil {
		return nil, err
	}

	if err := sendControlMessage(peer, buf.Bytes()); err != nil {
		return nil, err
	}

	select {
	case res := <-ch:
		if res.err != nil {
			return nil, res.err
		}
		return res.data, nil
	case <-time.After(30 * time.Second):
		return nil, fmt.Errorf("timeout waiting for shard %s (req %s)", key, reqID)
	}
}

func (s *FileServer) BroadcastMetadata(rec FileRecord) error {
	log.Printf("[%s] Gossiping metadata for %s (v%d) to mesh...", s.ID, rec.Key, rec.Version)
	msg := Message{
		Payload: MessageMetadataSync(rec),
	}

	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(msg); err != nil {
		return err
	}

	s.peerLock.Lock()
	peersCopy := make([]p2p.Peer, 0, len(s.peers))
	for _, entry := range s.peers {
		if entry != nil && entry.peer != nil {
			peersCopy = append(peersCopy, entry.peer)
		}
	}
	s.peerLock.Unlock()

	for _, peer := range peersCopy {
		if err := sendControlMessage(peer, buf.Bytes()); err != nil {
			log.Printf("[%s] failed to sync metadata with %s: %v", s.ID, peer.RemoteNodeID(), err)
		}
	}
	return nil
}

func (s *FileServer) handleMessageStoreFile(from string, msg MessageStoreFile) error {
	_, err := s.store.Write(s.ID, msg.Key, bytes.NewReader(msg.Data))
	if msg.RequestID == "" {
		return err
	}
	ack := MessageStoreAck{RequestID: msg.RequestID, Key: msg.Key}
	if err != nil {
		ack.Error = err.Error()
	}
	peer, ok := s.getPeer(from)
	if !ok {
		return fmt.Errorf("peer disconnected: %s", from)
	}
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(Message{Payload: ack}); err != nil {
		return err
	}
	return sendControlMessage(peer, buf.Bytes())
}

func (s *FileServer) handleMessageGetFile(from string, msg MessageGetFile) error {
	if !s.store.Has(s.ID, msg.Key) {
		return fmt.Errorf("file not found: %s", msg.Key)
	}

	_, r, err := s.store.Read(s.ID, msg.Key)
	if err != nil {
		return err
	}
	defer r.Close()

	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}

	resp := Message{
		Payload: MessageGetFileResponse{
			Key:       msg.Key,
			RequestID: msg.RequestID,
			Size:      int64(len(data)),
			Data:      data,
		},
	}

	peer, ok := s.getPeer(from)
	if !ok {
		return fmt.Errorf("peer not found: %s", from)
	}

	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(resp); err != nil {
		return err
	}

	return sendControlMessage(peer, buf.Bytes())
}

// The Compose gateway coordinates repairs. Keep peer responses flowing
// on the transport loop while the recovery worker fetches shards.
func (s *FileServer) performSelfHealing() {
	if s.ID != "node1" || s.Meta == nil || s.demoWaiting() {
		return
	}
	alive := map[string]bool{s.ID: true}
	for _, peer := range s.Peers() {
		alive[peer] = true
	}
	files, err := s.Meta.GetAll()
	if err != nil {
		log.Printf("repair scan: %v", err)
		return
	}
	for _, file := range files {
		if s.lab != nil {
			policy, err := GetProtectionPolicy(file.Policy)
			if err != nil {
				continue
			}
			parts, err := stripes(file, policy)
			if err != nil {
				continue
			}
			for _, part := range parts {
				missing := ""
				used := map[string]bool{}
				for _, sh := range part.Shards {
					if alive[sh.NodeID] {
						used[sh.NodeID] = true
					} else if missing == "" {
						missing = sh.NodeID
					}
				}
				if missing != "" && len(used) < len(alive) {
					_, _ = s.recovery.TriggerRecovery(missing)
					return
				}
			}
			continue
		}
		for _, shard := range file.Shards {
			if !alive[shard.NodeID] {
				if _, err := s.recovery.TriggerRecovery(shard.NodeID); err == nil {
					_, _ = NewAlertManager(s.Meta, GlobalMetrics).TriggerAlert("critical", "node", "Shard holder unavailable", "Starting recovery for "+shard.NodeID, shard.NodeID)
				}
				return
			}
		}
	}
}

type MessageStoreAck struct {
	RequestID string
	Key       string
	Error     string
}

type Message struct {
	Payload any
}

type MessageStoreFile struct {
	RequestID string
	Key       string
	Data      []byte
}

type MessageGetFile struct {
	Key       string
	RequestID string
}

type MessageGetFileResponse struct {
	Key       string
	RequestID string
	Size      int64
	Data      []byte
}

type MessageMetadataSync FileRecord

type MessageHeartbeatPing struct {
	Timestamp int64
}

type MessageHeartbeatPong struct {
	EchoTimestamp int64
}

type MessageDeleteFile struct {
	Key string
}

func (s *FileServer) DeleteShard(nodeID, key string) error {
	if nodeID == s.ID {
		return s.store.Delete(s.ID, key)
	}

	peer, ok := s.getPeer(nodeID)
	if !ok {
		return fmt.Errorf("node %s not found in mesh", nodeID)
	}

	var buf bytes.Buffer
	msg := Message{
		Payload: MessageDeleteFile{Key: key},
	}
	if err := gob.NewEncoder(&buf).Encode(msg); err != nil {
		return err
	}

	return sendControlMessage(peer, buf.Bytes())
}

func init() {
	gob.Register(MessageStoreFile{})
	gob.Register(MessageStoreAck{})
	gob.Register(SweepRequest{})
	gob.Register(SweepResponse{})
	gob.Register(MessageGetFile{})
	gob.Register(MessageGetFileResponse{})
	gob.Register(MessageMetadataSync{})
	gob.Register(MessageHeartbeatPing{})
	gob.Register(MessageHeartbeatPong{})
	gob.Register(MessageDeleteFile{})
}

func sendControlMessage(peer p2p.Peer, payload []byte) error {
	return peer.SendFrame(p2p.IncomingMessage, payload)
}
