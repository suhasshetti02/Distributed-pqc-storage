package p2p

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"sync"
	"time"
)

// TCPPeer represents the remote node over a TCP established connection.
type TCPPeer struct {
	net.Conn
	outbound     bool
	remoteNodeID string
	session      *SecureSession
	mu           sync.Mutex
}

func NewTCPPeer(conn net.Conn, outbound bool) *TCPPeer {
	return &TCPPeer{
		Conn:     conn,
		outbound: outbound,
	}
}

func (p *TCPPeer) RemoteNodeID() string {
	return p.remoteNodeID
}

func (p *TCPPeer) SetRemoteNodeID(id string) {
	p.remoteNodeID = id
}

func (p *TCPPeer) Session() *SecureSession {
	return p.session
}

func (p *TCPPeer) SetSession(s *SecureSession) {
	p.session = s
}

func (p *TCPPeer) CloseStream()            {}
func (p *TCPPeer) PauseDecoder(pause bool) {}

// Write provides thread-safe write access to the underlying connection,
// ensuring that any direct writes or io.Writer operations on Peer are synchronized.
func (p *TCPPeer) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.writeAll(b)
}

// Send sends raw bytes with thread safety, handling partial writes.
func (p *TCPPeer) Send(b []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, err := p.writeAll(b)
	return err
}

// SendFrame formats and sends an entire protocol frame ([type][4-byte len][payload])
// under a single lock acquisition, preventing concurrent frame interleaving.
// If a SecureSession is active, the payload is authenticated and encrypted before framing.
func (p *TCPPeer) SendFrame(msgType byte, payload []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	wirePayload := payload
	if p.session != nil {
		encrypted, err := p.session.Encrypt(msgType, payload)
		if err != nil {
			return fmt.Errorf("transport encryption failed: %w", err)
		}
		wirePayload = encrypted
	}

	if len(wirePayload) > MaxFramePayloadSize || uint64(len(wirePayload)) > uint64(^uint32(0)) {
		return fmt.Errorf("payload length %d exceeds maximum frame size %d", len(wirePayload), MaxFramePayloadSize)
	}

	// Apply write deadline to prevent indefinite hanging during network stalls
	if p.Conn != nil {
		_ = p.Conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		defer func() {
			_ = p.Conn.SetWriteDeadline(time.Time{})
		}()
	}

	frame := make([]byte, 1+4+len(wirePayload))
	frame[0] = msgType
	binary.BigEndian.PutUint32(frame[1:5], uint32(len(wirePayload)))
	copy(frame[5:], wirePayload)

	_, err := p.writeAll(frame)
	return err
}

// writeAll guarantees all bytes are written to the underlying connection or an error is returned.
// Closes the connection on failure to ensure partially written frames do not leave the socket in a corrupted state.
// Must be called with p.mu held.
func (p *TCPPeer) writeAll(b []byte) (int, error) {
	total := 0
	for total < len(b) {
		n, err := p.Conn.Write(b[total:])
		total += n
		if err != nil {
			if p.Conn != nil {
				_ = p.Conn.Close()
			}
			return total, err
		}
		if n == 0 {
			if p.Conn != nil {
				_ = p.Conn.Close()
			}
			return total, io.ErrShortWrite
		}
	}
	return total, nil
}

type TCPTransportOpts struct {
	NodeID       string
	ListenAddr   string
	ClusterKey   []byte
	Decoder      Decoder
	OnPeer       func(Peer) error
	OnDisconnect func(Peer)
}

type TCPTransport struct {
	TCPTransportOpts
	listener net.Listener
	rpcch    chan RPC
}

func NewTCPTransport(opts TCPTransportOpts) *TCPTransport {
	return &TCPTransport{
		TCPTransportOpts: opts,
		rpcch:            make(chan RPC, 1024),
	}
}

func (t *TCPTransport) Addr() string {
	return t.ListenAddr
}

func (t *TCPTransport) Consume() <-chan RPC {
	return t.rpcch
}

func (t *TCPTransport) Close() error {
	if t.listener != nil {
		return t.listener.Close()
	}
	return nil
}

func (t *TCPTransport) Dial(addr string) error {
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		return err
	}
	go t.handleConn(conn, true)
	return nil
}

func (t *TCPTransport) ListenAndAccept() error {
	var err error
	t.listener, err = net.Listen("tcp", t.ListenAddr)
	if err != nil {
		return err
	}
	go t.startAcceptLoop()
	log.Printf("TCP transport listening on port: %s\n", t.ListenAddr)
	return nil
}

func (t *TCPTransport) startAcceptLoop() {
	for {
		conn, err := t.listener.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			fmt.Printf("TCP accept error: %s\n", err)
		}
		go t.handleConn(conn, false)
	}
}

func (t *TCPTransport) handleConn(conn net.Conn, outbound bool) {
	peer := NewTCPPeer(conn, outbound)
	defer func() {
		conn.Close()
		if t.OnDisconnect != nil && peer.RemoteNodeID() != "" {
			t.OnDisconnect(peer)
		}
	}()

	clusterKey := t.ClusterKey
	if len(clusterKey) == 0 {
		clusterKey = DefaultClusterKey()
	}

	// 5-second handshake deadline to avoid slow-loris connection hanging
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	var (
		remoteID string
		session  *SecureSession
		err      error
	)

	if outbound {
		remoteID, session, err = PostQuantumHandshake(conn, t.NodeID, clusterKey)
	} else {
		remoteID, session, err = PostQuantumHandshakeResponder(conn, t.NodeID, clusterKey)
	}

	if err != nil {
		log.Printf("[%s] PQ handshake failed: %v", t.NodeID, err)
		return
	}

	// Clear handshake deadline for normal streaming operation
	_ = conn.SetDeadline(time.Time{})

	log.Printf("[%s] PQ handshake success with %s. Secure transport session established.", t.NodeID, remoteID)
	peer.SetRemoteNodeID(remoteID)
	peer.SetSession(session)

	if t.OnPeer != nil {
		if err = t.OnPeer(peer); err != nil {
			return
		}
	}

	for {
		rpc := RPC{}
		err = t.Decoder.Decode(conn, &rpc)
		if err != nil {
			return
		}
		if peer.session != nil {
			plaintext, err := peer.session.Decrypt(IncomingMessage, rpc.Payload)
			if err != nil {
				log.Printf("[%s] Decrypt error from %s: %v", t.NodeID, peer.RemoteNodeID(), err)
				return // Terminate connection immediately on authentication/decryption failure
			}
			rpc.Payload = plaintext
		}
		rpc.From = peer.RemoteNodeID()
		rpc.Peer = peer
		t.rpcch <- rpc
	}
}
