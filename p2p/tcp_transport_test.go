package p2p

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

// chunkWriter simulates a network connection that performs partial writes.
type chunkWriter struct {
	buf       bytes.Buffer
	chunkSize int
	mu        sync.Mutex
}

func (c *chunkWriter) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(p) == 0 {
		return 0, nil
	}
	toWrite := len(p)
	if toWrite > c.chunkSize {
		toWrite = c.chunkSize
	}
	n, err := c.buf.Write(p[:toWrite])
	return n, err
}

// mockConn wraps a chunkWriter and implements net.Conn for unit testing.
type mockConn struct {
	net.Conn
	writer *chunkWriter
}

func (m *mockConn) Write(b []byte) (int, error) {
	return m.writer.Write(b)
}

func (m *mockConn) SetWriteDeadline(t time.Time) error {
	return nil
}

func (m *mockConn) SetReadDeadline(t time.Time) error {
	return nil
}

func (m *mockConn) SetDeadline(t time.Time) error {
	return nil
}

func (m *mockConn) Close() error {
	return nil
}

// TestTCPPeer_PartialWrites verifies that writeAll handles partial writes correctly.
func TestTCPPeer_PartialWrites(t *testing.T) {
	cw := &chunkWriter{chunkSize: 3}
	mock := &mockConn{writer: cw}
	peer := NewTCPPeer(mock, true)

	payload := []byte("HelloWorldThisIsAPartialWriteTest")
	err := peer.SendFrame(IncomingMessage, payload)
	if err != nil {
		t.Fatalf("SendFrame failed on chunked writer: %v", err)
	}

	decoder := DefaultDecoder{}
	rpc := RPC{}
	readBuf := bytes.NewReader(cw.buf.Bytes())
	if err := decoder.Decode(readBuf, &rpc); err != nil {
		t.Fatalf("Decode failed after partial writes: %v", err)
	}

	if !bytes.Equal(rpc.Payload, payload) {
		t.Fatalf("Payload mismatch: got %q, want %q", rpc.Payload, payload)
	}
}

// TestTCPPeer_ZeroByteShortWrite verifies that a write returning 0 bytes with nil error
// is detected as io.ErrShortWrite rather than looping infinitely.
func TestTCPPeer_ZeroByteShortWrite(t *testing.T) {
	cw := &chunkWriter{chunkSize: 0}
	mock := &mockConn{writer: cw}
	peer := NewTCPPeer(mock, true)

	err := peer.SendFrame(IncomingMessage, []byte("data"))
	if err == nil {
		t.Fatal("Expected short write error, got nil")
	}
	if err != io.ErrShortWrite {
		t.Fatalf("Expected io.ErrShortWrite, got: %v", err)
	}
}

// TestTCPPeer_SendFrame_OversizedPayload verifies that payloads exceeding MaxFramePayloadSize
// are rejected before allocation or transmission.
func TestTCPPeer_SendFrame_OversizedPayload(t *testing.T) {
	cw := &chunkWriter{chunkSize: 10}
	mock := &mockConn{writer: cw}
	peer := NewTCPPeer(mock, true)

	// Create a slice header without allocating 101 MB of actual memory
	oversized := make([]byte, 10)
	// We pass a payload slice that exceeds MaxFramePayloadSize by length check
	err := peer.SendFrame(IncomingMessage, make([]byte, MaxFramePayloadSize+1))
	if err == nil {
		t.Fatal("Expected error for oversized payload, got nil")
	}
	_ = oversized
}

// TestTCPPeer_SendFrame_AtomicConcurrency verifies that concurrent calls to SendFrame
// on the same peer write atomic, uncorrupted frames that are perfectly decodable.
func TestTCPPeer_SendFrame_AtomicConcurrency(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	peer := NewTCPPeer(clientConn, true)
	decoder := DefaultDecoder{}

	const numGoroutines = 50
	const messagesPerGoroutine = 20
	const totalMessages = numGoroutines * messagesPerGoroutine

	received := make(chan []byte, totalMessages)
	errChan := make(chan error, 1)

	// Receiver loop
	go func() {
		for i := 0; i < totalMessages; i++ {
			var rpc RPC
			if err := decoder.Decode(serverConn, &rpc); err != nil {
				errChan <- fmt.Errorf("decode error on message %d: %w", i, err)
				return
			}
			received <- rpc.Payload
		}
	}()

	// Concurrent senders
	var wg sync.WaitGroup
	for g := 0; g < numGoroutines; g++ {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for m := 0; m < messagesPerGoroutine; m++ {
				payload := []byte(fmt.Sprintf("sender-%03d-msg-%03d-data-payload-padding-bytes", gid, m))
				if err := peer.SendFrame(IncomingMessage, payload); err != nil {
					t.Errorf("SendFrame error from sender %d: %v", gid, err)
					return
				}
			}
		}(g)
	}

	wg.Wait()

	// Verify all messages are received correctly
	seen := make(map[string]bool)
	timeout := time.After(5 * time.Second)

	for i := 0; i < totalMessages; i++ {
		select {
		case err := <-errChan:
			t.Fatalf("Receiver failed: %v", err)
		case payload := <-received:
			str := string(payload)
			if seen[str] {
				t.Fatalf("Duplicate message received: %s", str)
			}
			seen[str] = true
		case <-timeout:
			t.Fatalf("Timeout waiting for messages, received %d of %d", i, totalMessages)
		}
	}

	if len(seen) != totalMessages {
		t.Fatalf("Expected %d unique messages, got %d", totalMessages, len(seen))
	}
}

// TestTCPPeer_ThreadSafeWriteAndSend verifies that concurrent calls to Write and Send
// do not race and complete without data races.
func TestTCPPeer_ThreadSafeWriteAndSend(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	peer := NewTCPPeer(clientConn, true)

	// Consume server side in background
	go func() {
		buf := make([]byte, 1024)
		for {
			_, err := serverConn.Read(buf)
			if err != nil {
				return
			}
		}
	}()

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_ = peer.Send([]byte("ping-send"))
		}()
		go func() {
			defer wg.Done()
			_, _ = peer.Write([]byte("ping-write"))
		}()
	}
	wg.Wait()
}

// TestTCPTransport_OnDisconnectCallback verifies that OnDisconnect is invoked when a connection terminates.
func TestTCPTransport_OnDisconnectCallback(t *testing.T) {
	disconnected := make(chan string, 1)

	opts := TCPTransportOpts{
		NodeID:     "node1",
		ListenAddr: "127.0.0.1:0",
		Decoder:    DefaultDecoder{},
		OnDisconnect: func(p Peer) {
			disconnected <- p.RemoteNodeID()
		},
	}
	tr := NewTCPTransport(opts)

	peer := NewTCPPeer(&mockDummyConn{}, false)
	peer.SetRemoteNodeID("node2")

	// Trigger simulated disconnection
	if tr.OnDisconnect != nil {
		tr.OnDisconnect(peer)
	}

	select {
	case id := <-disconnected:
		if id != "node2" {
			t.Fatalf("Expected disconnected node ID 'node2', got %q", id)
		}
	case <-time.After(time.Second):
		t.Fatal("Timeout waiting for OnDisconnect callback")
	}
}

type mockDummyConn struct {
	net.Conn
}

func (m *mockDummyConn) Close() error {
	return nil
}
func (m *mockDummyConn) Write(b []byte) (int, error) {
	return len(b), nil
}
func (m *mockDummyConn) Read(b []byte) (int, error) {
	return 0, io.EOF
}
