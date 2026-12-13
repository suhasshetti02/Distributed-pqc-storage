package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v4"
)

// TestAuth_BcryptVerification verifies that passwords are properly hashed with bcrypt
// and verified accurately.
func TestAuth_BcryptVerification(t *testing.T) {
	mgr := &AuthManager{
		users:       make(map[string]User),
		rateLimiter: NewLoginRateLimiter(10, time.Minute),
	}

	err := mgr.AddUser("admin", "SuperSecurePassword123!", "admin")
	if err != nil {
		t.Fatalf("AddUser failed: %v", err)
	}

	// Stored password must be a bcrypt hash, not plaintext
	user := mgr.users["admin"]
	if user.PasswordHash == "SuperSecurePassword123!" {
		t.Fatal("Password was stored in plaintext, not hashed with bcrypt")
	}
	if !strings.HasPrefix(user.PasswordHash, "$2a$") && !strings.HasPrefix(user.PasswordHash, "$2b$") {
		t.Fatalf("Password hash does not look like a bcrypt hash: %s", user.PasswordHash)
	}

	// Valid login
	role, err := mgr.Authenticate("admin", "SuperSecurePassword123!")
	if err != nil || role != "admin" {
		t.Fatalf("Valid authentication failed: role=%s, err=%v", role, err)
	}

	// Invalid password
	_, err = mgr.Authenticate("admin", "WrongPassword!")
	if err == nil {
		t.Fatal("Expected authentication failure for wrong password, got nil")
	}

	// Non-existent user
	_, err = mgr.Authenticate("ghost", "any")
	if err == nil {
		t.Fatal("Expected authentication failure for non-existent user, got nil")
	}
}

// TestAuth_RoleHierarchy verifies that admin > writer > reader role permissions work correctly.
func TestAuth_RoleHierarchy(t *testing.T) {
	// Writer endpoints allow admin and writer, but forbid reader
	writerAllowed := []string{"writer"}
	if !RoleSatisfies("admin", writerAllowed) {
		t.Fatal("Admin should be authorized for writer endpoint")
	}
	if !RoleSatisfies("writer", writerAllowed) {
		t.Fatal("Writer should be authorized for writer endpoint")
	}
	if RoleSatisfies("reader", writerAllowed) {
		t.Fatal("Reader should be forbidden on writer endpoint")
	}

	// Reader endpoints allow admin, writer, and reader
	readerAllowed := []string{"reader"}
	if !RoleSatisfies("admin", readerAllowed) {
		t.Fatal("Admin should be authorized for reader endpoint")
	}
	if !RoleSatisfies("writer", readerAllowed) {
		t.Fatal("Writer should be authorized for reader endpoint")
	}
	if !RoleSatisfies("reader", readerAllowed) {
		t.Fatal("Reader should be authorized for reader endpoint")
	}
}

// TestAuth_JWTSecurityValidation verifies that JWT signature tampering, algorithm spoofing,
// and token expiration are rejected safely.
func TestAuth_JWTSecurityValidation(t *testing.T) {
	secret := "secure-test-jwt-secret-key-32chars!"
	initJWTSecret(secret)

	// Valid token
	token, err := GenerateJWT("alice", "writer")
	if err != nil {
		t.Fatalf("GenerateJWT failed: %v", err)
	}

	req := httptest.NewRequest("GET", "/v1/files", nil)
	req.Header.Set("Authorization", "Bearer "+token)

	role, err := getRoleFromRequest(req)
	if err != nil || role != "writer" {
		t.Fatalf("Failed to parse valid token: role=%s, err=%v", role, err)
	}

	// 1. Tampered token signature
	tamperedReq := httptest.NewRequest("GET", "/v1/files", nil)
	tamperedReq.Header.Set("Authorization", "Bearer "+token+"tampered")
	if _, err := getRoleFromRequest(tamperedReq); err == nil {
		t.Fatal("Expected error on tampered signature, got nil")
	}

	// 2. Algorithm 'none' attack simulation
	unsignedToken := jwt.NewWithClaims(jwt.SigningMethodNone, jwt.MapClaims{
		"sub":  "attacker",
		"role": "admin",
		"exp":  time.Now().Add(time.Hour).Unix(),
	})
	unsignedTokenStr, _ := unsignedToken.SignedString(jwt.UnsafeAllowNoneSignatureType)

	noneReq := httptest.NewRequest("GET", "/v1/files", nil)
	noneReq.Header.Set("Authorization", "Bearer "+unsignedTokenStr)
	if _, err := getRoleFromRequest(noneReq); err == nil {
		t.Fatal("Expected error on 'none' algorithm token, got nil")
	}

	// 3. Expired token simulation
	expiredToken := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub":  "bob",
		"role": "reader",
		"exp":  time.Now().Add(-time.Hour).Unix(),
	})
	expiredTokenStr, _ := expiredToken.SignedString([]byte(secret))

	expiredReq := httptest.NewRequest("GET", "/v1/files", nil)
	expiredReq.Header.Set("Authorization", "Bearer "+expiredTokenStr)
	if _, err := getRoleFromRequest(expiredReq); err == nil {
		t.Fatal("Expected error on expired token, got nil")
	}
}

// TestAuth_RateLimiter verifies that repeated failed login attempts trigger HTTP 429 rate limiting.
func TestAuth_RateLimiter(t *testing.T) {
	limiter := NewLoginRateLimiter(3, 100*time.Millisecond)
	ip := "192.168.1.50"

	if !limiter.Allow(ip) {
		t.Fatal("Attempt 1 should be allowed")
	}
	if !limiter.Allow(ip) {
		t.Fatal("Attempt 2 should be allowed")
	}
	if !limiter.Allow(ip) {
		t.Fatal("Attempt 3 should be allowed")
	}

	// 4th attempt exceeds limit of 3
	if limiter.Allow(ip) {
		t.Fatal("Attempt 4 should have been blocked by rate limiter")
	}

	// Wait for window to expire
	time.Sleep(120 * time.Millisecond)
	if !limiter.Allow(ip) {
		t.Fatal("Attempt should be allowed after rate limit window has expired")
	}
}

// TestAuth_XSSPrevention verifies that user-supplied keys and parameters are escaped
// before rendering into the HTML dashboard.
func TestAuth_XSSPrevention(t *testing.T) {
	tempDir := t.TempDir()
	meta, err := NewMetadataStore(tempDir + "/test_xss.db")
	if err != nil {
		t.Fatalf("NewMetadataStore failed: %v", err)
	}
	defer meta.Close()

	// Store file with malicious XSS payload in key
	xssKey := "<script>alert('pwned')</script>"
	_ = meta.UpsertFile(xssKey, "abcdef1234567890abcdef1234567890", 1024, []ShardMeta{})

	fs := NewFileServer(FileServerOpts{
		ID:   "node1",
		Meta: meta,
	})

	api := NewAPIServer(":0", fs, meta)

	req := httptest.NewRequest("GET", "/", nil)
	w := httptest.NewRecorder()
	api.handleRoot(w, req)

	respBody := w.Body.String()
	// Raw unescaped script tag must NOT be present
	if strings.Contains(respBody, "<script>alert('pwned')</script>") {
		t.Fatal("XSS vulnerability detected: raw unescaped script tag rendered in HTML dashboard")
	}

	// Properly escaped entity must be present
	if !strings.Contains(respBody, "&lt;script&gt;alert(&#39;pwned&#39;)&lt;/script&gt;") {
		t.Fatal("Expected HTML-escaped key in response body")
	}
}

// TestAuth_UploadLimitEnforcement verifies that uploads exceeding maxUploadSize are rejected
// with HTTP 413 Payload Too Large.
func TestAuth_UploadLimitEnforcement(t *testing.T) {
	tempDir := t.TempDir()
	meta, err := NewMetadataStore(tempDir + "/test_limit.db")
	if err != nil {
		t.Fatalf("NewMetadataStore failed: %v", err)
	}
	defer meta.Close()

	fs := NewFileServer(FileServerOpts{
		ID:   "node1",
		Meta: meta,
	})

	api := NewAPIServer(":0", fs, meta)
	api.maxUploadSize = 100 // Set small 100-byte limit for testing

	// Upload 200 bytes
	oversizedBody := bytes.Repeat([]byte("A"), 200)
	req := httptest.NewRequest("POST", "/v1/files?key=largefile.bin", bytes.NewReader(oversizedBody))
	req.Header.Set("Content-Type", "application/octet-stream")
	w := httptest.NewRecorder()

	api.handleUpload(w, req)

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("Expected HTTP 413 StatusRequestEntityTooLarge, got: %d", w.Code)
	}
}

// TestAuth_SafeFailureMissingSecret verifies that startup fails safely in production
// if DFS_JWT_SECRET is unset or too short.
func TestAuth_SafeFailureMissingSecret(t *testing.T) {
	_ = os.Setenv("ENV", "production")
	_ = os.Unsetenv("DFS_JWT_SECRET")
	defer func() {
		_ = os.Unsetenv("ENV")
	}()

	err := initAuth()
	if err == nil {
		t.Fatal("Expected initAuth to fail in production with missing DFS_JWT_SECRET, got nil")
	}

	// Too short secret
	_ = os.Setenv("DFS_JWT_SECRET", "short")
	err = initAuth()
	if err == nil {
		t.Fatal("Expected initAuth to fail with secret shorter than 16 bytes, got nil")
	}
}
