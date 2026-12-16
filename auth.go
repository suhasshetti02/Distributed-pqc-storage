package main

import (
	"errors"
	"fmt"
	"github.com/google/uuid"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v4"
	"golang.org/x/crypto/bcrypt"
)

var (
	jwtSecretMu sync.RWMutex
	jwtSecret   []byte
)

type User struct {
	Username     string
	PasswordHash string
	Role         string
}

type AuthManager struct {
	mu          sync.RWMutex
	users       map[string]User
	rateLimiter *LoginRateLimiter
}

var globalAuth *AuthManager

func initAuth() error {
	secretStr := strings.TrimSpace(os.Getenv("DFS_JWT_SECRET"))
	if secretStr == "" {
		// In production, an empty secret must fail safely
		if strings.EqualFold(os.Getenv("ENV"), "production") {
			return errors.New("FATAL: DFS_JWT_SECRET must be set in production mode")
		}
		// Fallback for local testing / non-production with warning
		secretStr = "hydra-pqc-default-insecure-dev-jwt-secret-key-32chars!"
	}
	if len(secretStr) < 16 {
		return errors.New("FATAL: DFS_JWT_SECRET must be at least 16 characters long")
	}

	initJWTSecret(secretStr)

	mgr := &AuthManager{
		users:       make(map[string]User),
		rateLimiter: NewLoginRateLimiter(5, time.Minute), // 5 attempts per minute per IP
	}

	// Configure credentials from environment variables
	adminUser := getEnv("DFS_ADMIN_USERNAME", "admin")
	adminPass := getEnv("DFS_ADMIN_PASSWORD", "adminpass")
	readerUser := getEnv("DFS_READER_USERNAME", "reader")
	readerPass := getEnv("DFS_READER_PASSWORD", "readerpass")

	if err := mgr.AddUser(adminUser, adminPass, "admin"); err != nil {
		return fmt.Errorf("failed to initialize admin user: %w", err)
	}
	if err := mgr.AddUser(readerUser, readerPass, "reader"); err != nil {
		return fmt.Errorf("failed to initialize reader user: %w", err)
	}

	// Also support an optional writer user
	writerUser := getEnv("DFS_WRITER_USERNAME", "writer")
	writerPass := getEnv("DFS_WRITER_PASSWORD", "writerpass")
	if writerPass != "" {
		_ = mgr.AddUser(writerUser, writerPass, "writer")
	}

	globalAuth = mgr
	return nil
}

func initJWTSecret(secret string) {
	jwtSecretMu.Lock()
	defer jwtSecretMu.Unlock()
	jwtSecret = []byte(secret)
}

func getJWTSecret() []byte {
	jwtSecretMu.RLock()
	defer jwtSecretMu.RUnlock()
	return jwtSecret
}

func (a *AuthManager) AddUser(username, password, role string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	a.users[username] = User{
		Username:     username,
		PasswordHash: string(hash),
		Role:         role,
	}
	return nil
}

func (a *AuthManager) Authenticate(username, password string) (string, error) {
	a.mu.RLock()
	user, exists := a.users[username]
	a.mu.RUnlock()

	if !exists {
		return "", errors.New("invalid credentials")
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return "", errors.New("invalid credentials")
	}

	return user.Role, nil
}

func GenerateJWT(username, role string) (string, error) {
	secret := getJWTSecret()
	if len(secret) == 0 {
		return "", errors.New("JWT secret not initialized")
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"jti":      uuid.NewString(),
		"sub":      username,
		"username": username,
		"role":     role,
		"exp":      time.Now().Add(time.Hour * 24).Unix(),
		"iat":      time.Now().Unix(),
	})

	return token.SignedString(secret)
}

func getRoleFromRequest(r *http.Request) (string, error) {
	identity, err := verifiedIdentity(r)
	return identity.Role, err
}

type sessionIdentity struct {
	Username string `json:"username"`
	Role     string `json:"role"`
}

func verifiedIdentity(r *http.Request) (sessionIdentity, error) {
	authHeader := r.Header.Get("Authorization")
	if authHeader == "" {
		return sessionIdentity{}, fmt.Errorf("missing authorization header")
	}

	parts := strings.Split(authHeader, " ")
	if len(parts) != 2 || parts[0] != "Bearer" {
		return sessionIdentity{}, fmt.Errorf("invalid authorization header format")
	}

	tokenStr := parts[1]
	secret := getJWTSecret()

	token, err := jwt.Parse(tokenStr, func(token *jwt.Token) (interface{}, error) {
		// Validate HMAC signing algorithm strictly (prevent alg:none and RSA confusion)
		if token.Method.Alg() != jwt.SigningMethodHS256.Alg() {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return secret, nil
	})

	if err != nil {
		return sessionIdentity{}, err
	}

	if claims, ok := token.Claims.(jwt.MapClaims); ok && token.Valid {
		// Validate expiration
		if exp, ok := claims["exp"].(float64); !ok {
			return sessionIdentity{}, errors.New("missing expiry")
		} else {
			if time.Now().Unix() > int64(exp) {
				return sessionIdentity{}, fmt.Errorf("token expired")
			}
		}

		role, ok := claims["role"].(string)
		if !ok || role == "" {
			return sessionIdentity{}, fmt.Errorf("role claim not found in token")
		}

		// Ensure role is a recognized role
		if role != "admin" && role != "writer" && role != "reader" {
			return sessionIdentity{}, fmt.Errorf("invalid role claim: %s", role)
		}

		username, _ := claims["sub"].(string)
		return sessionIdentity{Username: username, Role: role}, nil
	}

	return sessionIdentity{}, fmt.Errorf("invalid token")
}

func RoleSatisfies(userRole string, allowedRoles []string) bool {
	for _, ar := range allowedRoles {
		if userRole == ar {
			return true
		}
		// Role hierarchy: admin > writer > reader
		if userRole == "admin" && (ar == "writer" || ar == "reader") {
			return true
		}
		if userRole == "writer" && ar == "reader" {
			return true
		}
	}
	return false
}

// LoginRateLimiter implements thread-safe in-memory rate limiting for login attempts
type LoginRateLimiter struct {
	mu       sync.Mutex
	attempts map[string][]time.Time
	limit    int
	window   time.Duration
}

func NewLoginRateLimiter(limit int, window time.Duration) *LoginRateLimiter {
	return &LoginRateLimiter{
		attempts: make(map[string][]time.Time),
		limit:    limit,
		window:   window,
	}
}

func (l *LoginRateLimiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	cutoff := now.Add(-l.window)

	var valid []time.Time
	for _, t := range l.attempts[key] {
		if t.After(cutoff) {
			valid = append(valid, t)
		}
	}

	if len(valid) >= l.limit {
		l.attempts[key] = valid
		return false
	}

	l.attempts[key] = append(valid, now)
	return true
}
