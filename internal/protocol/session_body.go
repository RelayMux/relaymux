package protocol

import (
	"maps"

	"github.com/RelayMux/relaymux/internal/domain"
)

// Only edit fresh encoder-owned objects. The decoded source is shared by all retries.
func (s OutboundSession) applyBody(dst map[string]any, target domain.ProtocolType) {
	if s.isolation != domain.SessionRewrite && s.isolation != domain.SessionStrip {
		return
	}
	sourceMeta, _ := s.original["metadata"].(map[string]any)
	meta, _ := dst["metadata"].(map[string]any)
	// Cross-protocol encoders normally omit metadata. Carry siblings only on
	// supported targets when isolating an existing user_id.
	_, hasUser := sourceMeta["user_id"]
	if meta == nil && hasUser && target != domain.ProtocolGemini {
		meta = maps.Clone(sourceMeta)
		dst["metadata"] = meta
	}
	delete(dst, "prompt_cache_key")
	if _, ok := meta["user_id"]; ok {
		delete(meta, "user_id")
		if len(meta) == 0 {
			delete(dst, "metadata")
		}
	}
	if s.isolation == domain.SessionStrip || s.ID == "" {
		return
	}

	_, hasCache := s.original["prompt_cache_key"]
	if !hasCache && !hasUser {
		return
	}
	switch target {
	case domain.ProtocolOpenAIChat, domain.ProtocolOpenAIResponses:
		dst["prompt_cache_key"] = s.ID
	case domain.ProtocolAnthropic:
		if meta == nil {
			meta = map[string]any{}
		}
		meta["user_id"] = s.ID
		dst["metadata"] = meta
	}
}

// Same-protocol Responses can echo session fields in JSON or nested SSE envelopes.
func (s OutboundSession) restoreEcho(obj map[string]any) bool {
	if s.ID == "" || s.isolation != domain.SessionRewrite {
		return false
	}
	changed := false
	response, _ := obj["response"].(map[string]any)
	msg, _ := obj["message"].(map[string]any)
	originalMeta, _ := s.original["metadata"].(map[string]any)
	restore := func(dst, src map[string]any, key string) {
		if dst[key] != s.ID {
			return
		}
		if v, ok := src[key]; ok {
			dst[key] = v
		} else {
			delete(dst, key)
		}
		changed = true
	}
	for _, item := range []map[string]any{obj, response, msg} {
		restore(item, s.original, "prompt_cache_key")
		meta, _ := item["metadata"].(map[string]any)
		restore(meta, originalMeta, "user_id")
	}
	return changed
}
