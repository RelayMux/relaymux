package catalog

import (
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestM17CommandCodePreset(t *testing.T) {
	p, ok := LookupOutboundPreset("commandcode")
	got, err := p.Profile.Endpoint(p.BaseURL, p.Protocol, domain.OpChat, "")
	if !ok || err != nil || got != "https://api.commandcode.ai/provider/v1/chat/completions" || p.Profile.SessionIDHeader != "CommandCode-Session-Id" || p.Profile.SessionIDMode != "auto_fingerprint" || p.Profile.SessionBodyIsolation != "strip" || p.Profile.PathMode != "prefix" || p.Profile.VersionPrefix != "/provider/v1" {
		t.Fatalf("invalid preset: %+v %v", p, err)
	}
}
