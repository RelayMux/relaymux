package protocol

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/router"
)

func m17Provider(proto domain.ProtocolType, mode, isolation string) domain.Provider {
	return domain.Provider{ID: "provider", ProtocolType: proto, BaseURL: "https://example.test", APIKey: "fixture", ExtraHeaders: map[string]string{"x-id": "static"},
		OutboundProfile: domain.OutboundProfile{SessionIDHeader: "X-ID", SessionIDMode: mode, SessionBodyIsolation: isolation}}
}

func m17Decode(t *testing.T, proto domain.ProtocolType, raw string) CanonicalRequest {
	t.Helper()
	r, err := DecodeRequest(proto, []byte(raw), "public", false)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestM17InferenceMatrix(t *testing.T) {
	cases := map[domain.ProtocolType]string{
		domain.ProtocolOpenAIChat:      `{"messages":[{"role":"user","content":"hello"}],"prompt_cache_key":"client"}`,
		domain.ProtocolOpenAIResponses: `{"input":"hello","prompt_cache_key":"client","conversation":"conversation"}`,
		domain.ProtocolAnthropic:       `{"metadata":{"user_id":"client","keep":"yes"},"messages":[{"role":"user","content":"hello"}]}`,
		domain.ProtocolGemini:          `{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`,
	}
	const original = "client"
	for from, raw := range cases {
		for to := range cases {
			for _, stream := range []bool{false, true} {
				for _, isolation := range []string{"preserve", "strip", "rewrite"} {
					name := fmt.Sprintf("%s-%s/%t/%s", from, to, stream, isolation)
					t.Run(name, func(t *testing.T) {
						req := m17Decode(t, from, raw)
						req.Stream = stream
						p := m17Provider(to, "forward", isolation)
						before, _ := json.Marshal(req.RawBodyMap)
						seeds := ResolveSession(http.Header{"Session-Id": {original}}, req, "key")
						out := seeds.ForProvider(p, req.RawBodyMap)
						b, _, headers, err := PrepareInferenceUpstream(p, req, []byte(raw), "raw", out)
						if err != nil {
							t.Fatal(err)
						}
						want := fmt.Sprintf("%x", sha256.Sum256([]byte("provider:key:client")))
						if headers.Get("X-ID") != want || out.Source != "explicit" {
							t.Fatal("not provider salted")
						}
						var m map[string]any
						if err := json.Unmarshal(b, &m); err != nil {
							t.Fatal(err)
						}
						meta, _ := m["metadata"].(map[string]any)
						gotCache, gotUser := m["prompt_cache_key"], meta["user_id"]
						var cache, user any
						if isolation == "preserve" && from == to {
							cache = req.RawBodyMap["prompt_cache_key"]
							if from == domain.ProtocolAnthropic {
								user = original
							}
						}
						if isolation == "rewrite" && from != domain.ProtocolGemini {
							switch to {
							case domain.ProtocolOpenAIChat, domain.ProtocolOpenAIResponses:
								cache = want
							case domain.ProtocolAnthropic:
								user = want
							}
						}
						if gotCache != cache || gotUser != user {
							t.Fatalf("wrong session body: %s", b)
						}
						if from == domain.ProtocolAnthropic && to != domain.ProtocolGemini && (to == from || isolation != "preserve") && meta["keep"] != "yes" {
							t.Error("lost metadata")
						}
						if from == to && from == domain.ProtocolOpenAIResponses && m["conversation"] != "conversation" {
							t.Error("lost conversation")
						}
						after, _ := json.Marshal(req.RawBodyMap)
						if !bytes.Equal(before, after) {
							t.Error("polluted next attempt")
						}
					})
				}
			}
		}
	}
}

func TestM17FallbackAndFingerprint(t *testing.T) {
	proto := domain.ProtocolOpenAIResponses
	p := m17Provider(proto, "auto_fingerprint", "rewrite")
	uuid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	long := strings.Repeat("a", 32)
	resolve := func(raw string) OutboundSession {
		req := m17Decode(t, proto, raw)
		return ResolveSession(nil, req, "key").ForProvider(p, req.RawBodyMap)
	}
	for _, raw := range []string{
		`{"input":"hello"}`,
		`{"input":" ` + long[1:] + ` "}`,
		`{"input":"` + long + `","previous_response_id":"prev","conversation":"NULL"}`,
	} {
		a, b := resolve(raw), resolve(raw)
		if a.Source != "random" || !uuid.MatchString(a.ID) || a.ID == b.ID {
			t.Error("expected fresh random UUID", raw)
		}
	}
	for _, input := range []string{long, strings.Repeat("中", 11)} {
		raw := `{"input":"` + input + `"}`
		a, b := resolve(raw), resolve(raw)
		if a.Source != "fingerprint" || a.ID != b.ID || a.ID == resolve(`{"instructions":"sys","input":"`+input+`"}`).ID {
			t.Error("unstable long fingerprint")
		}
	}
	for _, conv := range []string{`"conv"`, `{"id":"conv"}`} {
		a := resolve(`{"input":"ok","previous_response_id":"prev","conversation":` + conv + `,"metadata":{"user_id":"user"}}`)
		if a.Source != "explicit" || a.ID != fmt.Sprintf("%x", sha256.Sum256([]byte("provider:key:conv"))) {
			t.Fatal("conversation precedence")
		}
	}
	p.OutboundProfile.SessionIDMode = "auto_random"
	if a := resolve(`{"input":"` + long + `"}`); a.Source != "random" || !uuid.MatchString(a.ID) {
		t.Fatal("auto_random")
	}
	if a := resolve(`{"input":"hi","prompt_cache_key":"explicit"}`); a.Source != "explicit" {
		t.Fatal("explicit lost")
	}
}

func TestM17FirstReplyDisambiguatesTools(t *testing.T) {
	for proto, body := range map[domain.ProtocolType]string{
		domain.ProtocolOpenAIChat:      `{"messages":[{"role":"user","content":"hi"},{"role":"assistant","tool_calls":[{"id":"1","function":{"name":"look","arguments":"args1"}}]},{"role":"user","content":"later"}]}`,
		domain.ProtocolOpenAIResponses: `{"input":[{"role":"user","content":"hi"},{"type":"function_call","call_id":"1","name":"look","arguments":"args1"},{"role":"user","content":"later"}]}`,
		domain.ProtocolAnthropic:       `{"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":[{"type":"tool_use","id":"1","name":"look","input":{"arg":"args1"}}]},{"role":"user","content":"later"}]}`,
		domain.ProtocolGemini:          `{"contents":[{"parts":[{"text":"hi"}]},{"role":"model","parts":[{"functionCall":{"name":"look","args":{"arg":"args1"}}}]},{"parts":[{"text":"later"}]}]}`,
	} {
		fingerprint := func(raw string) string {
			req := m17Decode(t, proto, raw)
			s := ResolveSession(nil, req, "key")
			var r router.SelectRequest
			s.ApplyAffinity(&r)
			if s.fingerprint == "" || !r.FingerprintOnly || r.SessionHash != router.SessionHash("key", s.fingerprint) {
				t.Fatal("no shared fingerprint", proto)
			}
			out := s.ForProvider(m17Provider(proto, "auto_fingerprint", "strip"), req.RawBodyMap)
			if out.ID != fmt.Sprintf("%x", sha256.Sum256([]byte("provider:key:"+s.fingerprint))) {
				t.Fatal("drift")
			}
			return out.ID
		}
		if fingerprint(body) != fingerprint(strings.ReplaceAll(body, "later", "later still")) || fingerprint(body) == fingerprint(strings.ReplaceAll(body, "args1", "args2")) || fingerprint(body) == fingerprint(strings.ReplaceAll(body, "look", "edit")) {
			t.Fatal("tool fingerprint collision or drift", proto)
		}
	}
}

func TestM17HeaderBoundaries(t *testing.T) {
	p := m17Provider(domain.ProtocolOpenAIChat, "forward", "strip")
	raw := `{"messages":[],"metadata":{"user_id":"null"}}`
	req := m17Decode(t, p.ProtocolType, raw)
	seeds := ResolveSession(nil, req, "key")
	b, _, h, err := PrepareInferenceUpstream(p, req, []byte(raw), "up", seeds.ForProvider(p, req.RawBodyMap))
	if err != nil || h.Get("X-ID") != "" || strings.Contains(string(b), "metadata") || h.Get("Authorization") != "Bearer fixture" {
		t.Fatal("static collision or empty object", err)
	}
	p.OutboundProfile.SessionIDMode = "off"
	_, _, h, err = PrepareInferenceUpstream(p, req, []byte(raw), "up", seeds.ForProvider(p, req.RawBodyMap))
	if err != nil || h.Get("X-ID") != "static" {
		t.Fatal("off changed headers")
	}
	p.OutboundProfile.SessionIDMode = "auto_random"
	p.ExtraHeaders = nil
	_, h, err = buildOutboundEndpoint(p, "up", domain.OpEmbeddings)
	if err != nil || h.Get("X-ID") != "" {
		t.Fatal("embedding injection")
	}
	p.OutboundProfile.CloudProvider = domain.CloudAzure
	p.OutboundProfile.AuthMode = domain.AuthAPIKey
	p.OutboundProfile.Azure = &domain.AzureOutbound{API: "v1"}
	_, _, h, err = PrepareInferenceUpstream(p, req, []byte(raw), "up", ResolveSession(http.Header{"Session-Id": {"value"}}, req, "key").ForProvider(p, req.RawBodyMap))
	if err != nil || h.Get("X-ID") != "" {
		t.Fatal("cloud injection", err)
	}
}

func TestM17ConcurrentProbes(t *testing.T) {
	req := m17Decode(t, domain.ProtocolOpenAIChat, `{"messages":[{"role":"user","content":"hi"}]}`)
	p := m17Provider(req.SourceProtocol, "auto_fingerprint", "strip")
	var wg sync.WaitGroup
	var ids sync.Map
	for range 64 {
		wg.Go(func() {
			seeds := ResolveSession(nil, req, "key")
			a := seeds.ForProvider(p, req.RawBodyMap)
			if a.ID != seeds.ForProvider(p, req.RawBodyMap).ID {
				t.Error("retry drift")
			}
			if _, exists := ids.LoadOrStore(a.ID, true); exists {
				t.Error("probe ID reused")
			}
		})
	}
	wg.Wait()
}

func TestM17SessionEcho(t *testing.T) {
	s := OutboundSession{ID: "derived", isolation: "rewrite", original: map[string]any{"prompt_cache_key": "original"}}
	raw := `{"response":{"prompt_cache_key":"derived","model":"internal"}}`
	got, _, err := RestoreModelAndExtractUsage(domain.ProtocolOpenAIResponses, []byte(raw), "public", s)
	if err != nil || !bytes.Contains(got, []byte("original")) || bytes.Contains(got, []byte("derived")) {
		t.Fatal("JSON echo", err)
	}
	var buf bytes.Buffer
	_, err = RelaySessionStream(t.Context(), &buf, nil, strings.NewReader("data: "+raw+"\n\n"), domain.ProtocolOpenAIResponses, domain.ProtocolOpenAIResponses, "public", time.Now(), nil, s)
	if err != nil || !strings.Contains(buf.String(), "original") || strings.Contains(buf.String(), "derived") {
		t.Fatal("SSE echo", err)
	}
}

func TestM17TextBranchesAndKeyIsolation(t *testing.T) {
	proto := domain.ProtocolOpenAIChat
	p := m17Provider(proto, "auto_fingerprint", "preserve")
	const raw = `{"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"A"},{"role":"user","content":"later"}]}`
	branch := func(body, key string) string {
		req := m17Decode(t, proto, body)
		out := ResolveSession(nil, req, key).ForProvider(p, req.RawBodyMap)
		if out.Source != "fingerprint" || out.ID == "" {
			t.Fatal("missing text fingerprint")
		}
		return out.ID
	}
	a := branch(raw, "key")
	if a != branch(strings.ReplaceAll(raw, "later", "another"), "key") ||
		a == branch(strings.ReplaceAll(raw, "A", "B"), "key") || a == branch(raw, "other") {
		t.Fatal("first assistant reply or API key boundary lost")
	}
}

func TestM17BodyIsolationWithHeaderOff(t *testing.T) {
	const raw = `{"messages":[],"metadata":{"user_id":"client","keep":true}}`
	p := m17Provider(domain.ProtocolAnthropic, "off", "rewrite")
	p.ExtraHeaders = nil
	p.OutboundProfile.SessionIDHeader = ""
	req := m17Decode(t, p.ProtocolType, raw)
	seeds := ResolveSession(nil, req, "key")
	for _, id := range []string{"first", "second"} {
		p.ID = id
		s := seeds.ForProvider(p, req.RawBodyMap)
		b, _, h, err := PrepareInferenceUpstream(p, req, []byte(raw), "up", s)
		want := fmt.Sprintf("%x", sha256.Sum256([]byte(id+":key:client")))
		if err != nil || h.Get("X-ID") != "" || h.Get("") != "" || !bytes.Contains(b, []byte(want)) || !bytes.Contains(b, []byte(`"keep":true`)) || bytes.Contains(b, []byte("client")) {
			t.Fatal("failed body-only isolation", err)
		}
	}
}
