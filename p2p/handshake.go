package p2p

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"

	"crypto/hkdf"
)

const (
	HandshakeInitMagic = "HYDRA-PQC-INIT-V1"
	HandshakeRespMagic = "HYDRA-PQC-RESP-V1"
	NoncePrefixSize    = 4
	SequenceNumberSize = 8
	NonceSize          = NoncePrefixSize + SequenceNumberSize // 12 bytes for AES-GCM
)

// Security Model & Architectural Limitation:
// Hydra-PQC 2.0 uses a shared cluster authentication key (DFS_CLUSTER_KEY) with HMAC transcript authentication
// over NIST FIPS 203 ML-KEM-768 key exchanges.
// Limitation: A shared symmetric cluster key establishes authenticated cluster membership and protects
// against external eavesdroppers and man-in-the-middle adversaries, but it does NOT establish independent
// per-node cryptographic identities. Any node possessing DFS_CLUSTER_KEY can impersonate another NodeID.
// For true zero-trust per-node identities with non-repudiation, post-quantum digital signatures (such as
// NIST FIPS 204 ML-DSA) should be implemented.
//
// DefaultClusterKey returns the cluster authentication key from environment or fallback
func DefaultClusterKey() []byte {
	if k := os.Getenv("DFS_CLUSTER_KEY"); k != "" {
		return []byte(k)
	}
	if m := os.Getenv("DFS_MASTER_KEY"); len(m) == 32 {
		return []byte(m)
	}
	return []byte("12345678901234567890123456789012")
}

// SecureSession manages authenticated post-quantum transport encryption using independent
// directional AES-256-GCM session keys, unique nonces, and strict replay protection.
type SecureSession struct {
	txGCM    cipher.AEAD
	rxGCM    cipher.AEAD
	txSalt   [NoncePrefixSize]byte
	rxSalt   [NoncePrefixSize]byte
	txSeq    uint64
	rxSeq    uint64
	rxMu     sync.Mutex
	isClient bool
}

// Encrypt seals plaintext using AES-256-GCM with a monotonically increasing sequence nonce
func (s *SecureSession) Encrypt(msgType byte, plaintext []byte) ([]byte, error) {
	seq := atomic.AddUint64(&s.txSeq, 1)

	var nonce [NonceSize]byte
	copy(nonce[:NoncePrefixSize], s.txSalt[:])
	binary.BigEndian.PutUint64(nonce[NoncePrefixSize:], seq)

	ad := []byte{msgType}
	ciphertext := s.txGCM.Seal(nil, nonce[:], plaintext, ad)

	// Wire payload: [12 bytes nonce][ciphertext + tag]
	out := make([]byte, NonceSize+len(ciphertext))
	copy(out[:NonceSize], nonce[:])
	copy(out[NonceSize:], ciphertext)
	return out, nil
}

// Decrypt verifies and unseals an incoming record, strictly enforcing monotonic replay protection
func (s *SecureSession) Decrypt(msgType byte, framePayload []byte) ([]byte, error) {
	if len(framePayload) < NonceSize+s.rxGCM.Overhead() {
		return nil, errors.New("frame payload too short for authenticated record")
	}

	var nonce [NonceSize]byte
	copy(nonce[:], framePayload[:NonceSize])

	// Validate nonce salt prefix matches peer's derived salt
	if !bytes.Equal(nonce[:NoncePrefixSize], s.rxSalt[:]) {
		return nil, errors.New("nonce salt mismatch: record from unauthorized stream")
	}

	seq := binary.BigEndian.Uint64(nonce[NoncePrefixSize:])

	// Replay Protection: sequence number must strictly increase
	s.rxMu.Lock()
	if seq <= s.rxSeq {
		s.rxMu.Unlock()
		return nil, fmt.Errorf("replay attack detected: incoming sequence %d <= last seen %d", seq, s.rxSeq)
	}
	s.rxSeq = seq
	s.rxMu.Unlock()

	ad := []byte{msgType}
	ciphertext := framePayload[NonceSize:]
	plaintext, err := s.rxGCM.Open(nil, nonce[:], ciphertext, ad)
	if err != nil {
		return nil, fmt.Errorf("record authentication failed: %w", err)
	}

	return plaintext, nil
}

// PostQuantumHandshake executes initiator side of NIST FIPS 203 ML-KEM-768 key exchange
func PostQuantumHandshake(conn io.ReadWriter, localID string, clusterKey []byte) (string, *SecureSession, error) {
	// 1. Generate FIPS 203 ML-KEM-768 keypair
	dk, err := mlkem.GenerateKey768()
	if err != nil {
		return "", nil, fmt.Errorf("failed to generate ML-KEM-768 key: %w", err)
	}
	ek := dk.EncapsulationKey()
	ekBytes := ek.Bytes()

	// 2. Generate initiator nonce (16 bytes)
	var nonceA [16]byte
	if _, err := io.ReadFull(rand.Reader, nonceA[:]); err != nil {
		return "", nil, err
	}

	// 3. Authenticate transcript: HMAC(ClusterKey, Magic || localID || nonceA || ekBytes)
	mac := hmac.New(sha256.New, clusterKey)
	mac.Write([]byte(HandshakeInitMagic))
	mac.Write([]byte(localID))
	mac.Write(nonceA[:])
	mac.Write(ekBytes)
	authA := mac.Sum(nil)

	// Send initiator message: [ID_LEN (1B)][localID][nonceA (16B)][ekBytes (1184B)][authA (32B)]
	idBytes := []byte(localID)
	initMsg := make([]byte, 1+len(idBytes)+16+mlkem.EncapsulationKeySize768+32)
	initMsg[0] = byte(len(idBytes))
	offset := 1
	copy(initMsg[offset:], idBytes)
	offset += len(idBytes)
	copy(initMsg[offset:], nonceA[:])
	offset += 16
	copy(initMsg[offset:], ekBytes)
	offset += mlkem.EncapsulationKeySize768
	copy(initMsg[offset:], authA)

	if _, err := conn.Write(initMsg); err != nil {
		return "", nil, fmt.Errorf("failed to send handshake init: %w", err)
	}

	// 4. Receive responder message: [ID_LEN (1B)][remoteID][nonceB (16B)][ctBytes (1088B)][authB (32B)]
	respHeader := make([]byte, 1)
	if _, err := io.ReadFull(conn, respHeader); err != nil {
		return "", nil, fmt.Errorf("failed to read responder ID length: %w", err)
	}
	remoteIDLen := int(respHeader[0])
	if remoteIDLen == 0 || remoteIDLen > 128 {
		return "", nil, errors.New("invalid responder NodeID length")
	}

	respPayload := make([]byte, remoteIDLen+16+mlkem.CiphertextSize768+32)
	if _, err := io.ReadFull(conn, respPayload); err != nil {
		return "", nil, fmt.Errorf("failed to read responder handshake payload: %w", err)
	}

	remoteID := string(respPayload[:remoteIDLen])
	var nonceB [16]byte
	copy(nonceB[:], respPayload[remoteIDLen:remoteIDLen+16])
	ctBytes := respPayload[remoteIDLen+16 : remoteIDLen+16+mlkem.CiphertextSize768]
	authB := respPayload[remoteIDLen+16+mlkem.CiphertextSize768:]

	// 5. Decapsulate post-quantum shared secret
	sharedSecret, err := dk.Decapsulate(ctBytes)
	if err != nil {
		return "", nil, fmt.Errorf("ML-KEM-768 decapsulation failed: %w", err)
	}

	// 6. Verify responder authentication
	macB := hmac.New(sha256.New, clusterKey)
	macB.Write([]byte(HandshakeRespMagic))
	macB.Write([]byte(remoteID))
	macB.Write([]byte(localID))
	macB.Write(nonceB[:])
	macB.Write(ctBytes)
	macB.Write(sharedSecret)
	expectedAuthB := macB.Sum(nil)

	if !hmac.Equal(authB, expectedAuthB) {
		return "", nil, errors.New("untrusted peer: responder handshake authentication failed")
	}

	// 7. Derive directional session keys via HKDF
	session, err := deriveSessionKeys(sharedSecret, nonceA[:], nonceB[:], true)
	if err != nil {
		return "", nil, fmt.Errorf("session key derivation failed: %w", err)
	}

	return remoteID, session, nil
}

// PostQuantumHandshakeResponder executes responder side of NIST FIPS 203 ML-KEM-768 key exchange
func PostQuantumHandshakeResponder(conn io.ReadWriter, localID string, clusterKey []byte) (string, *SecureSession, error) {
	// 1. Receive initiator message header: [ID_LEN (1B)]
	initHeader := make([]byte, 1)
	if _, err := io.ReadFull(conn, initHeader); err != nil {
		return "", nil, fmt.Errorf("failed to read initiator ID length: %w", err)
	}
	remoteIDLen := int(initHeader[0])
	if remoteIDLen == 0 || remoteIDLen > 128 {
		return "", nil, errors.New("invalid initiator NodeID length")
	}

	initPayload := make([]byte, remoteIDLen+16+mlkem.EncapsulationKeySize768+32)
	if _, err := io.ReadFull(conn, initPayload); err != nil {
		return "", nil, fmt.Errorf("failed to read initiator handshake payload: %w", err)
	}

	remoteID := string(initPayload[:remoteIDLen])
	var nonceA [16]byte
	copy(nonceA[:], initPayload[remoteIDLen:remoteIDLen+16])
	ekBytes := initPayload[remoteIDLen+16 : remoteIDLen+16+mlkem.EncapsulationKeySize768]
	authA := initPayload[remoteIDLen+16+mlkem.EncapsulationKeySize768:]

	// 2. Verify initiator authentication
	macA := hmac.New(sha256.New, clusterKey)
	macA.Write([]byte(HandshakeInitMagic))
	macA.Write([]byte(remoteID))
	macA.Write(nonceA[:])
	macA.Write(ekBytes)
	expectedAuthA := macA.Sum(nil)

	if !hmac.Equal(authA, expectedAuthA) {
		return "", nil, errors.New("untrusted peer: initiator handshake authentication failed")
	}

	// 3. Encapsulate post-quantum shared secret for received public key
	ek, err := mlkem.NewEncapsulationKey768(ekBytes)
	if err != nil {
		return "", nil, fmt.Errorf("invalid ML-KEM-768 encapsulation key: %w", err)
	}
	sharedSecret, ctBytes := ek.Encapsulate()

	// 4. Generate responder nonce (16 bytes)
	var nonceB [16]byte
	if _, err := io.ReadFull(rand.Reader, nonceB[:]); err != nil {
		return "", nil, err
	}

	// 5. Compute responder authentication tag
	macB := hmac.New(sha256.New, clusterKey)
	macB.Write([]byte(HandshakeRespMagic))
	macB.Write([]byte(localID))
	macB.Write([]byte(remoteID))
	macB.Write(nonceB[:])
	macB.Write(ctBytes)
	macB.Write(sharedSecret)
	authB := macB.Sum(nil)

	// Send responder message: [ID_LEN (1B)][localID][nonceB (16B)][ctBytes (1088B)][authB (32B)]
	idBytes := []byte(localID)
	respMsg := make([]byte, 1+len(idBytes)+16+mlkem.CiphertextSize768+32)
	respMsg[0] = byte(len(idBytes))
	offset := 1
	copy(respMsg[offset:], idBytes)
	offset += len(idBytes)
	copy(respMsg[offset:], nonceB[:])
	offset += 16
	copy(respMsg[offset:], ctBytes)
	offset += mlkem.CiphertextSize768
	copy(respMsg[offset:], authB)

	if _, err := conn.Write(respMsg); err != nil {
		return "", nil, fmt.Errorf("failed to send handshake response: %w", err)
	}

	// 6. Derive directional session keys via HKDF
	session, err := deriveSessionKeys(sharedSecret, nonceA[:], nonceB[:], false)
	if err != nil {
		return "", nil, fmt.Errorf("session key derivation failed: %w", err)
	}

	return remoteID, session, nil
}

func deriveSessionKeys(sharedSecret, nonceA, nonceB []byte, isInitiator bool) (*SecureSession, error) {
	salt := append(nonceA, nonceB...)

	// Derive 32B clientKey, 32B serverKey, 4B clientSalt, 4B serverSalt = 72 bytes
	clientKey, err := hkdf.Key(sha256.New, sharedSecret, salt, "hydra-pqc-v1-client-key", 32)
	if err != nil {
		return nil, err
	}
	serverKey, err := hkdf.Key(sha256.New, sharedSecret, salt, "hydra-pqc-v1-server-key", 32)
	if err != nil {
		return nil, err
	}
	clientSalt, err := hkdf.Key(sha256.New, sharedSecret, salt, "hydra-pqc-v1-client-salt", NoncePrefixSize)
	if err != nil {
		return nil, err
	}
	serverSalt, err := hkdf.Key(sha256.New, sharedSecret, salt, "hydra-pqc-v1-server-salt", NoncePrefixSize)
	if err != nil {
		return nil, err
	}

	clientBlock, err := aes.NewCipher(clientKey)
	if err != nil {
		return nil, err
	}
	clientGCM, err := cipher.NewGCM(clientBlock)
	if err != nil {
		return nil, err
	}

	serverBlock, err := aes.NewCipher(serverKey)
	if err != nil {
		return nil, err
	}
	serverGCM, err := cipher.NewGCM(serverBlock)
	if err != nil {
		return nil, err
	}

	session := &SecureSession{
		isClient: isInitiator,
	}

	if isInitiator {
		session.txGCM = clientGCM
		session.rxGCM = serverGCM
		copy(session.txSalt[:], clientSalt)
		copy(session.rxSalt[:], serverSalt)
	} else {
		session.txGCM = serverGCM
		session.rxGCM = clientGCM
		copy(session.txSalt[:], serverSalt)
		copy(session.rxSalt[:], clientSalt)
	}

	return session, nil
}
