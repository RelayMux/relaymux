package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const encPrefix = "v1:"

func deriveSecretKey(explicit string) [32]byte {
	raw := strings.TrimSpace(explicit)
	if raw == "" {
		raw = strings.TrimSpace(os.Getenv("RELAYMUX_SECRET_KEY"))
	}
	if raw == "" {
		raw = "relaymux-local-dev-secret-key-change-in-production"
	}
	return sha256.Sum256([]byte(raw))
}

// DeriveSubkey returns a domain-separated 32-byte key derived from the master secret.
func (s *Store) DeriveSubkey(purpose string) []byte {
	mac := hmac.New(sha256.New, s.secretKey[:])
	_, _ = mac.Write([]byte("relaymux:"))
	_, _ = mac.Write([]byte(strings.TrimSpace(purpose)))
	return mac.Sum(nil)
}

func (s *Store) encryptSecret(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	block, err := aes.NewCipher(s.secretKey[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ciphertext := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return encPrefix + base64.StdEncoding.EncodeToString(ciphertext), nil
}

func (s *Store) decryptSecret(encoded string) (string, error) {
	if encoded == "" {
		return "", nil
	}
	if !strings.HasPrefix(encoded, encPrefix) {
		return encoded, nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(encoded, encPrefix))
	if err != nil {
		return "", fmt.Errorf("decode encrypted secret: %w", err)
	}
	block, err := aes.NewCipher(s.secretKey[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	ns := gcm.NonceSize()
	if len(raw) < ns {
		return "", fmt.Errorf("corrupt encrypted secret")
	}
	plain, err := gcm.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", fmt.Errorf("decrypt secret: %w", err)
	}
	return string(plain), nil
}

func newID(prefix string) string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

func (s *Store) nowParam(t time.Time) any {
	utc := t.UTC()
	if s.driver == DriverPostgres {
		return utc
	}
	return utc.Format(time.RFC3339Nano)
}

func (s *Store) nullableTimeParam(t *time.Time) any {
	if t == nil {
		return nil
	}
	return s.nowParam(*t)
}

func parseSQLTime(raw any) time.Time {
	switch v := raw.(type) {
	case time.Time:
		return v.UTC()
	case string:
		return parseTimeString(v)
	case []byte:
		return parseTimeString(string(v))
	default:
		return time.Time{}
	}
}

func parseNullableSQLTime(raw any) *time.Time {
	if raw == nil {
		return nil
	}
	t := parseSQLTime(raw)
	if t.IsZero() {
		return nil
	}
	return &t
}

func parseTimeString(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		time.DateOnly,
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func marshalStringSlice(items []string, fallback []string) string {
	if len(items) == 0 {
		items = fallback
	}
	b, err := json.Marshal(items)
	if err != nil {
		return `["*"]`
	}
	return string(b)
}

func unmarshalStringSlice(raw string, fallback []string) []string {
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil || len(out) == 0 {
		cp := make([]string, len(fallback))
		copy(cp, fallback)
		return cp
	}
	return out
}

func unmarshalStrictStringSlice(raw string) []string {
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return []string{}
	}
	if out == nil {
		return []string{}
	}
	return out
}

func marshalStringMap(m map[string]string) string {
	if len(m) == 0 {
		return "{}"
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func unmarshalStringMap(raw string) map[string]string {
	out := map[string]string{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func classifyDBErr(err error) error {
	if err == nil {
		return nil
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "unique constraint") || strings.Contains(msg, "duplicate key") || strings.Contains(msg, "sqlstate 23505") {
		return fmt.Errorf("%w: %v", domain.ErrConflict, err)
	}
	if strings.Contains(msg, "foreign key constraint") || strings.Contains(msg, "sqlstate 23503") {
		return fmt.Errorf("%w: %v", domain.ErrConflict, err)
	}
	return err
}
