package protocol

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/router"
)

// SessionSeeds lives for one request. Neither the client hints nor these keys are telemetry.
type SessionSeeds struct {
	keyID, explicit, fingerprint, initial, random string
}

func ResolveSession(h http.Header, req CanonicalRequest, keyID string) SessionSeeds {
	var conversation string
	if req.SourceProtocol == domain.ProtocolOpenAIResponses {
		value := req.RawBodyMap["conversation"]
		if obj, ok := value.(map[string]any); ok {
			value = obj["id"]
		}
		conversation = strField(value)
	}
	s := SessionSeeds{keyID: keyID, explicit: router.ExplicitSession(h, req.PromptCacheKey, conversation, req.MetadataUserID)}
	if s.explicit != "" {
		return s
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	s.random = sessionUUID(nonce[:])
	if req.SourceProtocol == domain.ProtocolOpenAIResponses && strings.TrimSpace(strField(req.RawBodyMap["previous_response_id"])) != "" {
		return s
	}
	s.fingerprint, s.initial = sessionFingerprint(req)
	return s
}

func sessionUUID(b []byte) string {
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Length-prefix each field so message boundaries cannot be moved by prompt content.
func sessionFingerprint(req CanonicalRequest) (string, string) {
	h := sha256.New()
	add := func(s string) {
		fmt.Fprintf(h, "%d:", len(s))
		h.Write([]byte(s))
	}
	add(req.Model)
	add(req.System)
	var user, assistant []CanonicalPart
	seenUser := false
	for _, m := range req.Messages {
		if m.Role == "system" || m.Role == "developer" {
			for _, part := range m.Parts {
				if part.Type == "text" {
					add("system")
					add(part.Text)
				}
			}
		}
		if !seenUser && m.Role == "user" {
			user = m.Parts
			seenUser = true
		} else if seenUser && m.Role == "assistant" {
			assistant = m.Parts
			break
		}
	}
	var text strings.Builder
	for _, part := range user {
		if part.Type == "text" {
			text.WriteString(part.Text)
		}
	}
	first := strings.TrimSpace(text.String())
	add("user")
	add(first)
	var initial string
	if len(first) >= 32 {
		initial = hex.EncodeToString(h.Sum(nil))
	}
	reply := false
	for _, part := range assistant {
		switch part.Type {
		case "text":
			if part.Text == "" {
				continue
			}
			add("text")
			add(part.Text)
		case "tool_call":
			add("tool_call")
			add(part.ToolCallID)
			add(part.ToolName)
			add(part.Arguments)
		default:
			continue
		}
		reply = true
	}
	if !reply {
		return initial, ""
	}
	return hex.EncodeToString(h.Sum(nil)), initial
}

func (s SessionSeeds) ApplyAffinity(req *router.SelectRequest) {
	if s.explicit != "" {
		req.SessionHash = router.SessionHash(s.keyID, s.explicit)
	} else if s.fingerprint != "" {
		req.FingerprintOnly = true
		req.SessionHash = router.SessionHash(s.keyID, s.fingerprint)
		req.FirstTurnHash = router.SessionHash(s.keyID, s.initial)
	}
}

// OutboundSession is derived afresh for each attempt; only Source can be persisted.
type OutboundSession struct {
	ID        string `json:"-"`
	Source    string `json:"-"`
	isolation string
	original  map[string]any
}

func (s SessionSeeds) ForProvider(p domain.Provider, raw map[string]any) OutboundSession {
	profile := p.OutboundProfile
	out := OutboundSession{isolation: profile.SessionBodyIsolation, original: raw}
	seed := s.explicit
	switch {
	case seed != "":
		out.Source = domain.SourceExplicit
	case !profile.SessionHeaderEnabled():
		return out
	case profile.SessionIDMode == domain.SessionFingerprint && s.fingerprint != "":
		seed, out.Source = s.fingerprint, domain.SourceFingerprint
	case profile.SessionIDMode == domain.SessionFingerprint || profile.SessionIDMode == domain.SessionRandom:
		seed, out.Source = s.random, domain.SourceRandom
	default:
		return out
	}
	sum := sha256.Sum256([]byte(p.ID + ":" + s.keyID + ":" + seed))
	if out.Source == domain.SourceRandom {
		out.ID = sessionUUID(sum[:16])
	} else {
		out.ID = hex.EncodeToString(sum[:])
	}
	return out
}
