package router

import (
	"net/http"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestM17SessionPriority(t *testing.T) {
	names := []string{"CommandCode-Session-Id", "X-Claude-Code-Session-Id", "Session-Id", "Session_id", "X-Session-Id", "X-Session-Affinity", "X-Deepseek-Harness-Session-Id", "Agent-Session-Id", "X-Conversation-Id", "Conversation-Id"}
	h := http.Header{}
	for _, name := range names {
		h[strings.ToLower(name)] = []string{"  ", "NuLl", "UNDEFINED", "x\x7f", "脏", "bad\nvalue", "  " + name + " "}
	}
	for _, name := range names {
		if v := ExplicitSession(h, "cache", "conv", "user"); v != name {
			t.Fatalf("%s: got %q", name, v)
		}
		delete(h, strings.ToLower(name))
	}
	if ExplicitSession(nil, "cache", "conv", "user") != "cache" || ExplicitSession(nil, " undefined ", "conv", "user") != "conv" || ExplicitSession(nil, "bad\x00", "null", " user ") != "user" || ExplicitSession(nil, "", "  ", "ç") != "" {
		t.Fatal("body priority or filtering")
	}
}

func TestM17FingerprintStickyTransition(t *testing.T) {
	st, r, m, routes := openRouterFixture(t)
	m.RoutingStrategy = domain.RoutingWeighted
	p := routes[1].Provider
	p.OutboundProfile = domain.OutboundProfile{SessionIDHeader: "X-ID", SessionIDMode: domain.SessionFingerprint}
	if _, err := st.UpdateProvider(t.Context(), p, true); err != nil {
		t.Fatal(err)
	}
	r.randFloat = func() float64 { return 0 }
	req := SelectRequest{Model: m, SessionHash: SessionHash("key", "first"), FingerprintOnly: true}
	check := func(name string) []Candidate {
		t.Helper()
		c, err := r.SelectCandidates(t.Context(), req)
		if err != nil || len(c) != 2 || c[0].Provider.Name != name {
			t.Fatalf("want %s first, err=%v", name, err)
		}
		return c
	}
	c := check("p1")
	r.RecordSuccess(t.Context(), c[1], m, req.SessionHash)
	req.FirstTurnHash, req.SessionHash = req.SessionHash, SessionHash("key", "second")
	c = check("p2")
	r.RecordSuccess(t.Context(), c[0], m, req.SessionHash)
	req.FirstTurnHash = ""
	check("p2")
	req.SessionHash = SessionHash("other", "second")
	check("p1")
	p.OutboundProfile.SessionIDMode = domain.SessionRandom
	if _, err := st.UpdateProvider(t.Context(), p, true); err != nil {
		t.Fatal(err)
	}
	req.SessionHash = SessionHash("key", "second")
	check("p1")
}

func TestM17NonConversationAffinityUnchanged(t *testing.T) {
	h := http.Header{"Session-Id": {" null ", "second"}, "Agent-Session-Id": {"agent"}}
	if ExtractSessionHash(h, "", "", "key") != SessionHash("key", "null")[:32] {
		t.Fatal("legacy first header or key width changed")
	}
	delete(h, "Session-Id")
	if ExtractSessionHash(h, " body ", "", "key") != SessionHash("key", "body")[:32] {
		t.Fatal("agent headers affected a non-conversational operation")
	}
}
