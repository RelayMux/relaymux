package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

const (
	pbkdf2Iterations = 210_000
	pbkdf2SaltBytes  = 16
	pbkdf2KeyBytes   = 32
	pbkdf2Scheme     = "pbkdf2_sha256"
)

// HashPassword produces a salted PBKDF2-HMAC-SHA256 hash using Go stdlib.
func HashPassword(password string) (string, error) {
	if len(password) < 6 {
		return "", fmt.Errorf("password must be at least 6 characters")
	}
	salt := make([]byte, pbkdf2SaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	dk, err := pbkdf2.Key(sha256.New, password, salt, pbkdf2Iterations, pbkdf2KeyBytes)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s$%d$%s$%s",
		pbkdf2Scheme,
		pbkdf2Iterations,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(dk),
	), nil
}

// VerifyPassword compares plaintext against an encoded PBKDF2 hash in constant time.
func VerifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != pbkdf2Scheme {
		return false
	}
	iters, err := strconv.Atoi(parts[1])
	if err != nil || iters < 10_000 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil || len(salt) == 0 {
		return false
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(expected) == 0 {
		return false
	}
	actual, err := pbkdf2.Key(sha256.New, password, salt, iters, len(expected))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

// DummyVerifyPassword performs the same derivation as a current account hash for a missing account.
func DummyVerifyPassword(password string) {
	var salt [pbkdf2SaltBytes]byte
	_, _ = pbkdf2.Key(sha256.New, password, salt[:], pbkdf2Iterations, pbkdf2KeyBytes)
}

// VerifyCSRFToken checks that both tokens are present and compares their contents in constant time.
func VerifyCSRFToken(got, expected string) bool {
	return got != "" && expected != "" && subtle.ConstantTimeCompare([]byte(got), []byte(expected)) == 1
}

// HashSecret returns a lowercase SHA-256 hex digest for API keys and session tokens.
func HashSecret(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// GenerateAPIKey creates a virtual key (sk-rm-...) along with its display prefix and SHA-256 hash.
func GenerateAPIKey() (rawKey, prefixMask, keyHash string, err error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", "", err
	}
	token := base64.RawURLEncoding.EncodeToString(buf)
	rawKey = "sk-rm-" + token
	prefixMask = rawKey[:12] + "..." + rawKey[len(rawKey)-4:]
	keyHash = HashSecret(rawKey)
	return rawKey, prefixMask, keyHash, nil
}

// GenerateSessionSecret creates an opaque random token and its SHA-256 hash.
func GenerateSessionSecret() (rawToken, tokenHash string, err error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	rawToken = base64.RawURLEncoding.EncodeToString(buf)
	return rawToken, HashSecret(rawToken), nil
}
