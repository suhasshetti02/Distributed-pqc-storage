package p2p

import (
	"bytes"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"
)

// TestPostQuantumHandshake_KeyAgreement verifies that an initiator and responder
// can perform an ML-KEM-768 key exchange with HMAC transcript authentication,
// successfully establishing bidirectional encrypted sessions.
func TestPostQuantumHandshake_KeyAgreement(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	clusterKey := []byte("test_cluster_key_32_bytes_long!")
	var (
		clientRemoteID string
		serverRemoteID string
		clientSession  *SecureSession
		serverSession  *SecureSession
		clientErr      error
		serverErr      error
		wg             sync.WaitGroup
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		clientRemoteID, clientSession, clientErr = PostQuantumHandshake(clientConn, "node-client", clusterKey)
	}()
	go func() {
		defer wg.Done()
		serverRemoteID, serverSession, serverErr = PostQuantumHandshakeResponder(serverConn, "node-server", clusterKey)
	}()

	wg.Wait()

	if clientErr != nil {
		t.Fatalf("Client handshake failed: %v", clientErr)
	}
	if serverErr != nil {
		t.Fatalf("Server handshake failed: %v", serverErr)
	}
	if clientRemoteID != "node-server" {
		t.Fatalf("Client received wrong remote ID: got %q, want 'node-server'", clientRemoteID)
	}
	if serverRemoteID != "node-client" {
		t.Fatalf("Server received wrong remote ID: got %q, want 'node-client'", serverRemoteID)
	}
	if clientSession == nil || serverSession == nil {
		t.Fatal("Expected non-nil secure sessions")
	}

	// 1. Client -> Server encryption test
	plainClient := []byte("Hello from post-quantum client!")
	encryptedClient, err := clientSession.Encrypt(IncomingMessage, plainClient)
	if err != nil {
		t.Fatalf("Client encrypt failed: %v", err)
	}
	decryptedServer, err := serverSession.Decrypt(IncomingMessage, encryptedClient)
	if err != nil {
		t.Fatalf("Server decrypt failed: %v", err)
	}
	if !bytes.Equal(decryptedServer, plainClient) {
		t.Fatalf("Decrypted payload mismatch: got %q, want %q", decryptedServer, plainClient)
	}

	// 2. Server -> Client encryption test (bidirectional)
	plainServer := []byte("Greetings from post-quantum server!")
	encryptedServer, err := serverSession.Encrypt(IncomingMessage, plainServer)
	if err != nil {
		t.Fatalf("Server encrypt failed: %v", err)
	}
	decryptedClient, err := clientSession.Decrypt(IncomingMessage, encryptedServer)
	if err != nil {
		t.Fatalf("Client decrypt failed: %v", err)
	}
	if !bytes.Equal(decryptedClient, plainServer) {
		t.Fatalf("Decrypted payload mismatch: got %q, want %q", decryptedClient, plainServer)
	}
}

// TestPostQuantumTransport_EncryptedRoundTrip verifies full SendFrame and Decode
// round-trip over TCP peers with active SecureSessions.
func TestPostQuantumTransport_EncryptedRoundTrip(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	clusterKey := []byte("transport_roundtrip_cluster_key!")
	var (
		clientSession *SecureSession
		serverSession *SecureSession
		clientErr     error
		serverErr     error
		wg            sync.WaitGroup
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		_, clientSession, clientErr = PostQuantumHandshake(clientConn, "nodeA", clusterKey)
	}()
	go func() {
		defer wg.Done()
		_, serverSession, serverErr = PostQuantumHandshakeResponder(serverConn, "nodeB", clusterKey)
	}()
	wg.Wait()

	if clientErr != nil || serverErr != nil {
		t.Fatalf("Handshake failed: client=%v, server=%v", clientErr, serverErr)
	}

	clientPeer := NewTCPPeer(clientConn, true)
	clientPeer.SetSession(clientSession)

	serverPeer := NewTCPPeer(serverConn, false)
	serverPeer.SetSession(serverSession)

	// Send 10 encrypted frames through SendFrame
	const frameCount = 10
	done := make(chan bool)
	go func() {
		decoder := DefaultDecoder{}
		for i := 0; i < frameCount; i++ {
			var rpc RPC
			if err := decoder.Decode(serverConn, &rpc); err != nil {
				t.Errorf("Decode failed on frame %d: %v", i, err)
				return
			}
			decrypted, err := serverPeer.Session().Decrypt(IncomingMessage, rpc.Payload)
			if err != nil {
				t.Errorf("Decrypt failed on frame %d: %v", i, err)
				return
			}
			expected := []byte(fmt.Sprintf("frame-payload-data-%d", i))
			if !bytes.Equal(decrypted, expected) {
				t.Errorf("Frame %d mismatch: got %q, want %q", i, decrypted, expected)
				return
			}
		}
		done <- true
	}()

	for i := 0; i < frameCount; i++ {
		payload := []byte(fmt.Sprintf("frame-payload-data-%d", i))
		if err := clientPeer.SendFrame(IncomingMessage, payload); err != nil {
			t.Fatalf("SendFrame failed on frame %d: %v", i, err)
		}
	}

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Timeout waiting for encrypted frames")
	}
}

// TestPostQuantumTransport_TamperRejection verifies that tampered records are
// rejected by GCM authentication and return an error.
func TestPostQuantumTransport_TamperRejection(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	clusterKey := []byte("tamper_test_cluster_secret_key32")
	var (
		clientSession *SecureSession
		serverSession *SecureSession
		wg            sync.WaitGroup
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		_, clientSession, _ = PostQuantumHandshake(clientConn, "nodeA", clusterKey)
	}()
	go func() {
		defer wg.Done()
		_, serverSession, _ = PostQuantumHandshakeResponder(serverConn, "nodeB", clusterKey)
	}()
	wg.Wait()

	plain := []byte("Sensitive post-quantum cluster payload")
	ciphertext, err := clientSession.Encrypt(IncomingMessage, plain)
	if err != nil {
		t.Fatalf("Encrypt failed: %v", err)
	}

	// Tamper with the ciphertext byte
	tampered := make([]byte, len(ciphertext))
	copy(tampered, ciphertext)
	tampered[len(tampered)-1] ^= 0xFF

	_, err = serverSession.Decrypt(IncomingMessage, tampered)
	if err == nil {
		t.Fatal("Expected decryption error for tampered ciphertext, but got nil")
	}
}

// TestPostQuantumTransport_UntrustedPeerRejection verifies that peers with mismatched
// cluster authentication keys cannot complete the handshake.
func TestPostQuantumTransport_UntrustedPeerRejection(t *testing.T) {
	clientConn, serverConn := net.Pipe()

	keyValid := []byte("valid_cluster_key_32_bytes_long!")
	keyAttacker := []byte("attacker_fake_key_32_bytes_long!")

	var (
		serverErr error
		wg        sync.WaitGroup
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		defer clientConn.Close()
		_, _, _ = PostQuantumHandshake(clientConn, "client", keyAttacker)
	}()
	go func() {
		defer wg.Done()
		defer serverConn.Close()
		_, _, serverErr = PostQuantumHandshakeResponder(serverConn, "server", keyValid)
	}()
	wg.Wait()

	if serverErr == nil {
		t.Fatal("Expected server handshake to fail when receiving attacker HMAC, got nil")
	}
}

// TestPostQuantumTransport_ReplayProtection verifies that duplicate or replayed frames
// are detected and rejected by the monotonic sequence counter.
func TestPostQuantumTransport_ReplayProtection(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	clusterKey := []byte("replay_protection_cluster_key32!")
	var (
		clientSession *SecureSession
		serverSession *SecureSession
		wg            sync.WaitGroup
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		_, clientSession, _ = PostQuantumHandshake(clientConn, "nodeA", clusterKey)
	}()
	go func() {
		defer wg.Done()
		_, serverSession, _ = PostQuantumHandshakeResponder(serverConn, "nodeB", clusterKey)
	}()
	wg.Wait()

	msg1 := []byte("First message (sequence 1)")
	frame1, err := clientSession.Encrypt(IncomingMessage, msg1)
	if err != nil {
		t.Fatalf("Encrypt 1 failed: %v", err)
	}

	// First reception must succeed
	decrypted1, err := serverSession.Decrypt(IncomingMessage, frame1)
	if err != nil {
		t.Fatalf("First decrypt failed: %v", err)
	}
	if !bytes.Equal(decrypted1, msg1) {
		t.Fatalf("Payload mismatch: got %q, want %q", decrypted1, msg1)
	}

	// Immediate replay of frame1 must be rejected
	_, err = serverSession.Decrypt(IncomingMessage, frame1)
	if err == nil {
		t.Fatal("Expected replay attack error for duplicate frame, got nil")
	}

	// Send message 2
	msg2 := []byte("Second message (sequence 2)")
	frame2, err := clientSession.Encrypt(IncomingMessage, msg2)
	if err != nil {
		t.Fatalf("Encrypt 2 failed: %v", err)
	}
	decrypted2, err := serverSession.Decrypt(IncomingMessage, frame2)
	if err != nil {
		t.Fatalf("Decrypt 2 failed: %v", err)
	}
	if !bytes.Equal(decrypted2, msg2) {
		t.Fatalf("Payload mismatch: got %q, want %q", decrypted2, msg2)
	}

	// Replay of frame1 again (old sequence 1 < 2) must be rejected
	_, err = serverSession.Decrypt(IncomingMessage, frame1)
	if err == nil {
		t.Fatal("Expected replay attack error for historical frame 1, got nil")
	}
}
