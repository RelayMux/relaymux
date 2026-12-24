package router

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

var agentSessionHeaders = []string{
	"CommandCode-Session-Id", "X-Claude-Code-Session-Id", "Session-Id", "Session_id",
	"X-Session-Id", "X-Session-Affinity", "X-Deepseek-Harness-Session-Id",
	"Agent-Session-Id", "X-Conversation-Id", "Conversation-Id",
}

func cleanSessionHint(value string) string {
	value = strings.TrimSpace(value)
	if strings.EqualFold(value, "null") || strings.EqualFold(value, "undefined") {
		return ""
	}
	for i := 0; i < len(value); i++ {
		if value[i] < 0x20 || value[i] > 0x7e {
			return ""
		}
	}
	return value
}

// ExplicitSession takes the first usable hint, including when an earlier header is dirty.
func ExplicitSession(headers http.Header, cache, conversation, metadata string) string {
	for _, name := range agentSessionHeaders {
		values := headers.Values(name)
		if values == nil {
			// A manually constructed http.Header may have non-canonical keys.
			for k, vs := range headers {
				if strings.EqualFold(k, name) {
					values = vs
					break
				}
			}
		}
		for _, value := range values {
			if v := cleanSessionHint(value); v != "" {
				return v
			}
		}
	}
	for _, value := range []string{cache, conversation, metadata} {
		if v := cleanSessionHint(value); v != "" {
			return v
		}
	}
	return ""
}

func SessionHash(keyID, seed string) string {
	if seed == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(keyID + ":" + seed))
	return hex.EncodeToString(sum[:])
}

// Non-conversational operations keep their previous header set and sticky key width.
func ExtractSessionHash(headers http.Header, promptCacheKey, metadataUserID, apiKeyID string) string {
	names := []string{"Session-Id", "X-Session-Id", "X-Session-Affinity", "X-Conversation-Id", "Conversation-Id"}
	for _, name := range names {
		if raw := strings.TrimSpace(headers.Get(name)); raw != "" {
			return SessionHash(apiKeyID, raw)[:32]
		}
	}
	for _, field := range []string{promptCacheKey, metadataUserID} {
		if raw := strings.TrimSpace(field); raw != "" {
			return SessionHash(apiKeyID, raw)[:32]
		}
	}
	return ""
}

// The first reply strengthens a fingerprint. Only fall back to the initial binding
// on a miss, never overwrite that binding with another branch's route.
func (r *Router) lookupSticky(req SelectRequest, now time.Time) (string, stickyEntry, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, hash := range []string{req.SessionHash, req.FirstTurnHash} {
		if hash == "" {
			continue
		}
		key := req.Model.ID + ":" + hash
		if entry, ok := r.sticky[key]; ok {
			if now.Before(entry.expiresAt) {
				return key, entry, true
			}
			delete(r.sticky, key)
		}
	}
	return "", stickyEntry{}, false
}

func acceptsFingerprint(p domain.Provider) bool {
	return p.OutboundProfile.SessionHeaderEnabled() && p.OutboundProfile.SessionIDMode == domain.SessionFingerprint
}
