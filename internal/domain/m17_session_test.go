package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestM17VersionPrefix(t *testing.T) {
	for _, prefix := range []string{"/provider/v1", "/custom/provider/v1", "/tenant/bridge/v8"} {
		p := OutboundProfile{PathMode: PathPrefix, VersionPrefix: prefix}
		for _, base := range []string{"https://example.test/team" + prefix + "/", "https://example.test/team/v2", "https://example.test/team/provider/v1"} {
			got, err := p.Endpoint(base, ProtocolOpenAIChat, OpChat, "")
			if err != nil || got != "https://example.test/team"+prefix+"/chat/completions" {
				t.Errorf("prefix %s on %s -> %s %v", prefix, base, got, err)
			}
		}
	}
}

func TestM17ProfileValidation(t *testing.T) {
	check := func(h, m, b string, valid bool) {
		t.Helper()
		raw, _ := json.Marshal(map[string]string{"session_id_header": h, "session_id_mode": m, "session_body_isolation": b})
		var p OutboundProfile
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		if (p.Validate() == nil) != valid {
			t.Errorf("validation mismatch on %q / %q / %q", h, m, b)
		}
	}
	for _, h := range []string{"Authorization", "Proxy-Authorization", "Host", "Content-Type", "Content-Length", "Transfer-Encoding", "Connection", "Cookie", "X-Api-Key", "X-Goog-Api-Key", "Anthropic-Version", "X_session", "X:A", "Bad Header", "中文", "x\r\n", strings.Repeat("s", 65)} {
		check(strings.ToLower(h), "off", "", false)
	}
	for _, mode := range []string{"forward", "auto_fingerprint", "auto_random"} {
		check("", mode, "", false)
		for _, b := range []string{"", "preserve", "rewrite", "strip"} {
			check(strings.Repeat("s", 64), mode, b, true)
		}
	}
	check("", "", "", true)
	check("", "off", "rewrite", true)
	check("X-Session", "unknown", "", false)
	check("", "", "bad", false)
}
