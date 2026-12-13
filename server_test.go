package main

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"dfs/p2p"
)

// mockTestPeer implements p2p.Peer for unit tests.
type mockTestPeer struct {
	net.Conn
	id         string
	addr       string
	mu         sync.Mutex
	framesSent [][]byte
}

func newMockTestPeer(id, addr string) *mockTestPeer {
	return &mockTestPeer{
		id:   id,
		addr: addr,
	}
}

func (m *mockTestPeer) RemoteNodeID() string {
	return m.id
}

func (m *mockTestPeer) SetRemoteNodeID(id string) {
	m.id = id
}

func (m *mockTestPeer) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 3000}
}

func (m *mockTestPeer) CloseStream()      {}
func (m *mockTestPeer) PauseDecoder(bool) {}
func (m *mockTestPeer) Close() error      { return nil }

func (m *mockTestPeer) Send(b []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.framesSent = append(m.framesSent, append([]byte(nil), b...))
	return nil
}

func (m *mockTestPeer) SendFrame(msgType byte, payload []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	frame := make([]byte, 1+4+len(payload))
	frame[0] = msgType
	frame[1] = byte(len(payload) >> 24)
	frame[2] = byte(len(payload) >> 16)
	frame[3] = byte(len(payload) >> 8)
	frame[4] = byte(len(payload))
	copy(frame[5:], payload)
	m.framesSent = append(m.framesSent, frame)
	return nil
}

// TestFileServer_RequestRegistration_ImmediateResponse verifies that an immediate response
// is delivered safely to the registered channel without race conditions.
func TestFileServer_RequestRegistration_ImmediateResponse(t *testing.T) {
	s := NewFileServer(FileServerOpts{ID: "node1"})

	reqID := "req-test-1"
	shardKey := "shard-key-abc"

	ch := s.registerPendingRequest(reqID, shardKey, "node2")
	defer s.unregisterPendingRequest(reqID, shardKey, ch)

	// Simulate immediate response dispatch
	expectedData := []byte("reconstructed-shard-data")
	s.dispatchResponse("node2", reqID, shardKey, expectedData, nil)

	select {
	case res := <-ch:
		if res.err != nil {
			t.Fatalf("Unexpected error: %v", res.err)
		}
		if !bytes.Equal(res.data, expectedData) {
			t.Fatalf("Data mismatch: got %q, want %q", res.data, expectedData)
		}
	case <-time.After(time.Second):
		t.Fatal("Timeout waiting for immediate response")
	}
}

// TestFileServer_RequestRegistration_ConcurrentSameKey verifies that multiple concurrent
// requests for the EXACT SAME shard key do not collide or overwrite each other's response channels.
func TestFileServer_RequestRegistration_ConcurrentSameKey(t *testing.T) {
	s := NewFileServer(FileServerOpts{ID: "node1"})
	const numRequests = 25
	const sharedKey = "identical-shard-cid-12345"

	type reqItem struct {
		reqID string
		ch    chan shardResponse
		data  []byte
	}

	requests := make([]reqItem, numRequests)
	for i := 0; i < numRequests; i++ {
		reqID := fmt.Sprintf("req-%d", i)
		data := []byte(fmt.Sprintf("data-payload-for-%d", i))
		ch := s.registerPendingRequest(reqID, sharedKey, "node2")
		requests[i] = reqItem{
			reqID: reqID,
			ch:    ch,
			data:  data,
		}
	}

	// Verify all requests are recorded
	s.reqMu.Lock()
	if len(s.pendingReqs) != numRequests {
		t.Fatalf("Expected %d pending requests, got %d", numRequests, len(s.pendingReqs))
	}
	s.reqMu.Unlock()

	// Dispatch responses concurrently
	var wg sync.WaitGroup
	for _, item := range requests {
		wg.Add(1)
		go func(it reqItem) {
			defer wg.Done()
			s.dispatchResponse("node2", it.reqID, sharedKey, it.data, nil)
		}(item)
	}
	wg.Wait()

	// Verify each channel received its unique payload
	for _, item := range requests {
		defer s.unregisterPendingRequest(item.reqID, sharedKey, item.ch)
		select {
		case res := <-item.ch:
			if res.err != nil {
				t.Errorf("Request %s got error: %v", item.reqID, res.err)
			}
			if !bytes.Equal(res.data, item.data) {
				t.Errorf("Request %s data mismatch: got %q, want %q", item.reqID, res.data, item.data)
			}
		case <-time.After(time.Second):
			t.Fatalf("Timeout waiting for request %s response", item.reqID)
		}
	}

	// Verify that pending requests were cleaned up by dispatch
	s.reqMu.Lock()
	if len(s.pendingReqs) != 0 {
		t.Errorf("Expected 0 pending requests after dispatch, got %d", len(s.pendingReqs))
	}
	s.reqMu.Unlock()
}

// TestFileServer_RequestRegistration_TimeoutCleanup verifies that pending requests are
// cleaned up properly upon timeout or failure.
func TestFileServer_RequestRegistration_TimeoutCleanup(t *testing.T) {
	s := NewFileServer(FileServerOpts{ID: "node1"})

	reqID := "req-timeout"
	key := "shard-timeout"

	ch := s.registerPendingRequest(reqID, key, "node2")

	s.reqMu.Lock()
	if _, ok := s.pendingReqs[reqID]; !ok {
		t.Fatal("Request was not registered in pendingReqs")
	}
	s.reqMu.Unlock()

	// Simulate timeout and unregister
	s.unregisterPendingRequest(reqID, key, ch)

	s.reqMu.Lock()
	if _, ok := s.pendingReqs[reqID]; ok {
		t.Fatal("Request was not cleaned up from pendingReqs")
	}
	if len(s.legacyReqs[key]) != 0 {
		t.Fatal("Request was not cleaned up from legacyReqs")
	}
	s.reqMu.Unlock()

	// Late response after cleanup must be dropped without panic
	s.dispatchResponse("node2", reqID, key, []byte("late-data"), nil)

	select {
	case res := <-ch:
		t.Fatalf("Unexpected response received after cleanup: %v", res)
	default:
		// Passed - no data sent
	}
}

// TestFileServer_DispatchResponse_DecryptionError verifies that decryption errors
// are returned immediately to the waiting channel instead of hanging.
func TestFileServer_DispatchResponse_DecryptionError(t *testing.T) {
	s := NewFileServer(FileServerOpts{ID: "node1"})

	reqID := "req-err-1"
	key := "shard-err-1"

	ch := s.registerPendingRequest(reqID, key, "node2")
	defer s.unregisterPendingRequest(reqID, key, ch)

	expectedErr := errors.New("cipher: message authentication failed")
	s.dispatchResponse("node2", reqID, key, nil, expectedErr)

	select {
	case res := <-ch:
		if res.err == nil {
			t.Fatal("Expected error, got nil")
		}
		if res.err.Error() != expectedErr.Error() {
			t.Fatalf("Error mismatch: got %v, want %v", res.err, expectedErr)
		}
	case <-time.After(time.Second):
		t.Fatal("Timeout waiting for error response")
	}
}

// TestFileServer_DispatchResponse_UnexpectedPeerRejection verifies that responses from
// an unexpected peer are rejected and not delivered to the request channel.
func TestFileServer_DispatchResponse_UnexpectedPeerRejection(t *testing.T) {
	s := NewFileServer(FileServerOpts{ID: "node1"})

	reqID := "req-peer-check-1"
	key := "shard-peer-check-1"

	ch := s.registerPendingRequest(reqID, key, "node2")
	defer s.unregisterPendingRequest(reqID, key, ch)

	// Simulate response from rogue or unexpected peer "node99"
	s.dispatchResponse("node99", reqID, key, []byte("spoofed-data"), nil)

	// The channel should not receive the spoofed response
	select {
	case res := <-ch:
		t.Fatalf("Unexpected response delivered from wrong peer: %v", res)
	case <-time.After(50 * time.Millisecond):
		// Expected - request still pending
	}

	// Verify request is still pending
	s.reqMu.Lock()
	if _, ok := s.pendingReqs[reqID]; !ok {
		t.Fatal("Request should still be pending after rejection of unexpected peer response")
	}
	s.reqMu.Unlock()

	// Legitimate response from "node2" should succeed
	legitData := []byte("legitimate-data")
	s.dispatchResponse("node2", reqID, key, legitData, nil)

	select {
	case res := <-ch:
		if !bytes.Equal(res.data, legitData) {
			t.Fatalf("Data mismatch: got %q, want %q", res.data, legitData)
		}
	case <-time.After(time.Second):
		t.Fatal("Timeout waiting for legitimate response")
	}
}

// TestFileServer_OnPeer_ReplacesStaleConnection verifies that when a new connection
// arrives for an existing nodeID, the old connection is properly closed.
func TestFileServer_OnPeer_ReplacesStaleConnection(t *testing.T) {
	s := NewFileServer(FileServerOpts{ID: "node1"})

	closed := false
	serverConn, clientConn := net.Pipe()
	defer clientConn.Close()

	// Wrap serverConn to detect close
	oldPeer := &mockCloseDetectingPeer{
		mockTestPeer: newMockTestPeer("node2", "127.0.0.1:3000"),
		onClose: func() {
			closed = true
			_ = serverConn.Close()
		},
	}

	_ = s.OnPeer(oldPeer)

	// New connection arrives for same nodeID
	newPeer := newMockTestPeer("node2", "127.0.0.1:3001")
	_ = s.OnPeer(newPeer)

	if !closed {
		t.Fatal("Expected old peer connection to be closed when replaced")
	}

	currentPeer, ok := s.getPeer("node2")
	if !ok || currentPeer != newPeer {
		t.Fatal("Expected current peer to be the newly connected peer")
	}
}

type mockCloseDetectingPeer struct {
	*mockTestPeer
	onClose func()
}

func (m *mockCloseDetectingPeer) Close() error {
	if m.onClose != nil {
		m.onClose()
	}
	return nil
}

// TestFileServer_PeerMapConcurrency verifies that concurrent operations on peer map
// (OnPeer, OnDisconnect, Peers, PeerInfos, getPeer, BroadcastMetadata) are completely thread-safe.
func TestFileServer_PeerMapConcurrency(t *testing.T) {
	s := NewFileServer(FileServerOpts{ID: "node1"})

	var wg sync.WaitGroup
	const iterations = 50

	// Concurrent peer add/remove
	for i := 0; i < iterations; i++ {
		wg.Add(4)
		nodeID := fmt.Sprintf("node-%d", i%5)
		peer := newMockTestPeer(nodeID, fmt.Sprintf("10.5.0.%d:3000", (i%5)+10))

		go func() {
			defer wg.Done()
			_ = s.OnPeer(peer)
		}()

		go func() {
			defer wg.Done()
			_ = s.Peers()
		}()

		go func() {
			defer wg.Done()
			_ = s.PeerInfos()
		}()

		go func() {
			defer wg.Done()
			_, _ = s.getPeer(nodeID)
		}()
	}

	wg.Wait()

	// Verify disconnect cleanup
	for i := 0; i < iterations; i++ {
		wg.Add(1)
		nodeID := fmt.Sprintf("node-%d", i%5)
		peer := newMockTestPeer(nodeID, fmt.Sprintf("10.5.0.%d:3000", (i%5)+10))
		go func() {
			defer wg.Done()
			s.OnDisconnect(peer)
		}()
	}
	wg.Wait()
}

// TestSendControlMessage_AtomicFraming verifies that sendControlMessage frames
// the message atomically via SendFrame.
func TestSendControlMessage_AtomicFraming(t *testing.T) {
	peer := newMockTestPeer("node2", "127.0.0.1:3000")
	payload := []byte("atomic-control-message-payload")

	err := sendControlMessage(peer, payload)
	if err != nil {
		t.Fatalf("sendControlMessage failed: %v", err)
	}

	peer.mu.Lock()
	defer peer.mu.Unlock()
	if len(peer.framesSent) != 1 {
		t.Fatalf("Expected exactly 1 atomic frame, got %d", len(peer.framesSent))
	}

	frame := peer.framesSent[0]
	if frame[0] != p2p.IncomingMessage {
		t.Fatalf("Invalid frame header byte: got 0x%02x, want 0x%02x", frame[0], p2p.IncomingMessage)
	}

	decoder := p2p.DefaultDecoder{}
	rpc := p2p.RPC{}
	if err := decoder.Decode(bytes.NewReader(frame), &rpc); err != nil {
		t.Fatalf("Failed to decode framed control message: %v", err)
	}

	if !bytes.Equal(rpc.Payload, payload) {
		t.Fatalf("Decoded payload mismatch: got %q, want %q", rpc.Payload, payload)
	}
}
