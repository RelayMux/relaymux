package egress

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestBedrockSigV4Golden(t *testing.T) {
	var fixture struct {
		URL, Body   string
		Credentials AWSCredentials
		Double      string `json:"double_auth"`
		Standard    string `json:"standard_auth"`
	}
	data, err := os.ReadFile("../../tests/golden/cloud/bedrock_sigv4.json")
	if err != nil || json.Unmarshal(data, &fixture) != nil {
		t.Fatal("read signature fixture", err)
	}
	now := time.Date(2026, 12, 20, 1, 23, 45, 0, time.UTC)
	req, err := http.NewRequest(http.MethodPost, fixture.URL, strings.NewReader(fixture.Body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "discard-old-signature")
	req.Header.Set("X-Amz-Security-Token", "discard-old-session")
	for _, tc := range []struct {
		single bool
		want   string
	}{{false, fixture.Double}, {true, fixture.Standard}} {
		if err := SignAWSRequest(req, fixture.Credentials, "us-west-2", "bedrock", now, tc.single); err != nil {
			t.Fatal(err)
		}
		if req.Header.Get("Authorization") != tc.want || req.Header.Get("X-Amz-Security-Token") != fixture.Credentials.SessionToken {
			t.Fatal("SigV4 signature or session did not match the independent fixture")
		}
	}
	fixture.Credentials.SessionToken = ""
	if err := SignAWSRequest(req, fixture.Credentials, "us-west-2", "bedrock", now.Add(time.Hour), false); err != nil ||
		req.Header.Get("X-Amz-Security-Token") != "" || req.Header.Get("X-Amz-Date") != "20261220T022345Z" {
		t.Fatal("old signature state survived signing", err)
	}
}

func TestVertexServiceAccountSingleFlightRefreshAndProxy(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	email := "fixture@example.invalid"
	baseTime := time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC)
	var current atomic.Int64
	current.Store(baseTime.Unix())
	var exchanges, inferences atomic.Int32
	var reject atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil || r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
			t.Error("invalid token request form")
		}
		verifyAssertion(t, r.Form.Get("assertion"), &key.PublicKey, email, "http://"+r.Host+"/token", current.Load())
		n := exchanges.Add(1)
		_, _ = fmt.Fprintf(w, `{"access_token":"fixture-access-%d","token_type":"Bearer","expires_in":120}`, n)
	})
	mux.HandleFunc("/infer", func(w http.ResponseWriter, r *http.Request) {
		inferences.Add(1)
		auth := r.Header.Get("Authorization")
		if reject.Load() && auth == "Bearer fixture-access-1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if !strings.HasPrefix(auth, "Bearer fixture-access-") {
			t.Error("Vertex token missing")
			w.WriteHeader(401)
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	cfg, _ := json.Marshal(serviceAccount{Type: "service_account", ClientEmail: email, PrivateKeyID: "fixture-key-id",
		PrivateKey: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), TokenURI: srv.URL + "/token"})
	provider := domain.Provider{ID: "vertex-fixture", BaseURL: srv.URL, AuthConfigJSON: string(cfg), EgressMode: domain.EgressDirect,
		OutboundProfile: domain.OutboundProfile{CloudProvider: domain.CloudVertex, AuthMode: domain.AuthServiceAccount,
			Vertex: &domain.VertexOutbound{Project: "project-fixture", Location: "global"}}}
	pool := NewPool(Options{SSRF: SSRFPolicy{AllowLoopback: true}, Now: func() time.Time { return time.Unix(current.Load(), 0) }})
	call := func(prov domain.Provider) {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/infer", strings.NewReader("{}"))
		res, err := pool.DoProvider(req, prov, RequestOptions{})
		if err != nil {
			t.Error(err)
			return
		}
		_ = res.Body.Close()
		if res.StatusCode != 200 {
			t.Error("unexpected inference status", res.StatusCode)
		}
	}
	parallel := func() {
		var wg sync.WaitGroup
		for range 16 {
			wg.Go(func() { call(provider) })
		}
		wg.Wait()
	}
	parallel()
	if exchanges.Load() != 1 {
		t.Fatal("concurrent misses did not share the exchange", exchanges.Load())
	}
	reject.Store(true)
	parallel()
	if exchanges.Load() != 2 {
		t.Fatal("concurrent 401s refreshed more than once", exchanges.Load())
	}
	current.Add(115)
	parallel()
	if exchanges.Load() != 3 {
		t.Fatal("expiry refresh incorrect", exchanges.Load())
	}
	other := provider
	v := *provider.OutboundProfile.Vertex
	v.Project, v.Location = "other-project", "us-central1"
	other.OutboundProfile.Vertex = &v
	call(other)
	if exchanges.Load() != 4 {
		t.Fatal("scope isolation incorrect", exchanges.Load())
	}
	before := inferences.Load()
	provider.EgressMode = domain.EgressProxyRequired
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/infer", strings.NewReader("{}"))
	if res, err := pool.DoProvider(req, provider, RequestOptions{}); res != nil || !IsBlocked(err) || exchanges.Load() != 4 || inferences.Load() != before {
		t.Fatal("missing proxy binding did not fail closed", err)
	}
}

func verifyAssertion(t *testing.T, assertion string, public *rsa.PublicKey, email, endpoint string, now int64) {
	t.Helper()
	tokens := strings.Split(assertion, ".")
	if len(tokens) != 3 {
		t.Error("JWT assertion invalid")
		return
	}
	sig, err := base64.RawURLEncoding.DecodeString(tokens[2])
	digest := sha256.Sum256([]byte(tokens[0] + "." + tokens[1]))
	if err != nil || rsa.VerifyPKCS1v15(public, crypto.SHA256, digest[:], sig) != nil {
		t.Error("invalid JWT assertion signature")
	}
	raw, _ := base64.RawURLEncoding.DecodeString(tokens[1])
	var claims struct {
		Iss, Aud, Scope string
		Iat, Exp        int64
	}
	if json.Unmarshal(raw, &claims) != nil ||
		claims.Iss != email || claims.Aud != endpoint || claims.Scope != vertexScope ||
		claims.Iat != now-30 || claims.Exp-claims.Iat != 3600 {
		t.Error("invalid Vertex assertion claims")
	}
}

func TestBedrockClockRetryReplaysBody(t *testing.T) {
	now := time.Date(2026, 12, 20, 13, 0, 0, 0, time.UTC)
	shifted := now.Add(2 * time.Minute)
	var hits atomic.Int32
	var previous string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		b, _ := io.ReadAll(r.Body)
		auth := r.Header.Get("Authorization")
		if string(b) != "test-body" || r.Header.Get("X-Amz-Security-Token") != "fixture-session" || !strings.Contains(auth, "/us-east-1/bedrock/aws4_request") {
			t.Error("incorrect signed request")
		}
		if n == 1 {
			previous = auth
			w.Header().Set("Date", shifted.Format(http.TimeFormat))
			w.Header().Set("X-Amzn-Errortype", "RequestTimeTooSkewed")
			w.WriteHeader(403)
		} else if n == 2 && (auth == previous || r.Header.Get("X-Amz-Date") != shifted.Format("20060102T150405Z")) {
			t.Error("retry did not re-sign with server clock")
			w.WriteHeader(400)
		}
	}))
	defer up.Close()
	p := domain.Provider{BaseURL: up.URL, AuthConfigJSON: `{"access_key_id":"fixture-key","secret_access_key":"fixture-secret","session_token":"fixture-session"}`,
		OutboundProfile: domain.OutboundProfile{CloudProvider: domain.CloudAWS, AuthMode: domain.AuthSigV4, AWS: &domain.AWSOutbound{Region: "us-east-1"}}}
	pool := NewPool(Options{SSRF: SSRFPolicy{AllowLoopback: true}, Now: func() time.Time { return now }})
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, up.URL+"/model/test/converse", strings.NewReader("test-body"))
	resp, err := pool.DoProvider(req, p, RequestOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if hits.Load() != 2 || resp.StatusCode != 200 {
		t.Fatal("expected a single approved signature retry", hits.Load(), resp.StatusCode)
	}
}

func TestBedrockSignatureRejectionStaysRejected(t *testing.T) {
	var hits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
			t.Error("signature retry changed authentication modes")
		}
		w.Header().Set("X-Amzn-Errortype", "SignatureDoesNotMatch")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer up.Close()
	p := domain.Provider{BaseURL: up.URL, AuthConfigJSON: `{"access_key_id":"fixture-key","secret_access_key":"fixture-secret","api_key":"unused-key"}`,
		OutboundProfile: domain.OutboundProfile{CloudProvider: domain.CloudAWS, AuthMode: domain.AuthSigV4, AWS: &domain.AWSOutbound{Region: "us-east-1"}}}
	pool := NewPool(Options{SSRF: SSRFPolicy{AllowLoopback: true}})
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, up.URL+"/model/test/converse", strings.NewReader("{}"))
	resp, err := pool.DoProvider(req, p, RequestOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if hits.Load() != 2 || resp.StatusCode != http.StatusForbidden {
		t.Fatal("invalid signature did not stop after its bounded retry")
	}
}
