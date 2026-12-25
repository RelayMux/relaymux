package egress

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestResponseHeaderBudgetAndHTTP2(t *testing.T) {
	up := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/headers-stall" {
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
			return
		}
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(400 * time.Millisecond):
			_, _ = io.WriteString(w, "body after header budget")
		}
	}))
	up.EnableHTTP2 = true
	up.StartTLS()
	defer up.Close()
	pool := NewPool(Options{
		SSRF: SSRFPolicy{AllowLoopback: true}, TLSConfig: up.Client().Transport.(*http.Transport).TLSClientConfig.Clone(),
		ResponseHeaderTimeout: time.Second, HTTP2ReadIdleTimeout: 40 * time.Millisecond, HTTP2PingTimeout: 100 * time.Millisecond,
	})
	defer pool.CloseIdleConnections()
	info, err := ParseProxyURL("http://127.0.0.1:7777")
	if err != nil {
		t.Fatal(err)
	}
	for _, tr := range []*http.Transport{pool.directTr, pool.getOrCreateProxyTransport(info)} {
		if !tr.ForceAttemptHTTP2 || tr.ResponseHeaderTimeout != time.Second || tr.HTTP2 == nil ||
			tr.HTTP2.SendPingTimeout != 40*time.Millisecond || tr.HTTP2.PingTimeout != 100*time.Millisecond {
			t.Fatalf("unexpected transport options: %+v", tr.HTTP2)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, up.URL+"/headers-stall", nil)
	if response, err := pool.Do(req, RequestOptions{ResponseHeaderTimeout: 150 * time.Millisecond}); response != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stalled response headers: %v, %v", response, err)
	}
	req, _ = http.NewRequestWithContext(ctx, http.MethodGet, up.URL+"/headers-first", nil)
	resp, err := pool.Do(req, RequestOptions{ResponseHeaderTimeout: 250 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.ProtoMajor != 2 || string(body) != "body after header budget" {
		t.Fatalf("response body outliving the header timer: %s %q %v", resp.Proto, body, err)
	}
}

func TestParseProxyURLUpgradesSocks5AndScrubsCredentials(t *testing.T) {
	info, err := ParseProxyURL("socks5://alice:super-secret-pass@proxy.example.test:1080")
	if err != nil {
		t.Fatalf("ParseProxyURL failed: %v", err)
	}
	if info.Scheme != "socks5h" {
		t.Fatalf("Scheme = %q, want socks5h", info.Scheme)
	}
	if strings.Contains(info.MaskedURL, "super-secret-pass") || strings.Contains(info.MaskedURL, "alice") {
		t.Fatalf("MaskedURL leaked credentials: %q", info.MaskedURL)
	}

	if _, err := ParseProxyURL("ftp://proxy.example.test:21"); !IsBlocked(err) {
		t.Fatalf("expected unsupported scheme to be blocked, got %v", err)
	}
	if _, err := ParseProxyURL("http://proxy.example.test:8080\r\nX-Inject: 1"); !IsBlocked(err) {
		t.Fatalf("expected control char URL to be blocked, got %v", err)
	}

	scrubbed := ScrubCredentials(
		"dial socks5h://bob:mySecret99@1.2.3.4:1080 failed Authorization: Bearer sk-rm-topsecret ?key=AIzaSecret123",
		"mySecret99", "sk-rm-topsecret",
	)
	for _, secret := range []string{"bob", "mySecret99", "sk-rm-topsecret", "AIzaSecret123"} {
		if strings.Contains(scrubbed, secret) {
			t.Fatalf("ScrubCredentials leaked %q in %q", secret, scrubbed)
		}
	}
}

func TestFailClosedProxyRequiredZeroBytesDirect(t *testing.T) {
	var directHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	pool := NewPool(Options{SSRF: SSRFPolicy{AllowLoopback: true}})
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, target.URL, nil)

	// Missing proxy in proxy_required mode must fail closed with 0 bytes direct.
	if _, err := pool.Do(req, RequestOptions{Mode: domain.EgressProxyRequired}); !IsBlocked(err) {
		t.Fatalf("expected BlockedError for missing required proxy, got %v", err)
	}
	// Disabled proxy record must fail closed with 0 bytes direct.
	disabledProxy := &domain.EgressProxy{Name: "disabled", Protocol: "http", Host: "127.0.0.1", Port: 1, Enabled: false}
	if _, err := pool.Do(req, RequestOptions{Mode: domain.EgressProxyRequired, ProxyRecord: disabledProxy}); !IsBlocked(err) {
		t.Fatalf("expected BlockedError for disabled proxy, got %v", err)
	}
	// Unreachable proxy must fail closed and scrub credentials from error.
	_, err := pool.Do(req, RequestOptions{
		Mode:         domain.EgressProxyRequired,
		ProxyURL:     "http://user1:topSecretPass42@127.0.0.1:1",
		ExtraSecrets: []string{"sk-provider-secret-999"},
	})
	if !IsBlocked(err) {
		t.Fatalf("expected BlockedError for unreachable proxy, got %v", err)
	}
	if strings.Contains(err.Error(), "topSecretPass42") || strings.Contains(err.Error(), "user1") {
		t.Fatalf("error leaked proxy credentials: %v", err)
	}
	if directHits.Load() != 0 {
		t.Fatalf("fail-closed violated: target received %d direct hits", directHits.Load())
	}
}

func TestSSRFBlocksLoopbackAndMetadataByDefault(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	// Production default SSRF policy blocks loopback.
	pool := NewPool(Options{DialTimeout: 2 * time.Second})
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, target.URL, nil)
	if _, err := pool.Do(req, RequestOptions{Mode: domain.EgressDirect}); !IsBlocked(err) {
		t.Fatalf("expected SSRF BlockedError on loopback, got %v", err)
	}

	// Metadata IP check directly on policy.
	reqMeta, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://169.254.169.254/latest/meta-data/", nil)
	if _, err := pool.Do(reqMeta, RequestOptions{Mode: domain.EgressDirect}); !IsBlocked(err) {
		t.Fatalf("expected SSRF BlockedError on metadata IP, got %v", err)
	}
}

func TestBlocksCrossOriginRedirect(t *testing.T) {
	targetB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer targetB.Close()

	targetA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, targetB.URL+"/steal", http.StatusFound)
	}))
	defer targetA.Close()

	pool := NewPool(Options{SSRF: SSRFPolicy{AllowLoopback: true}})
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, targetA.URL, nil)
	if _, err := pool.Do(req, RequestOptions{Mode: domain.EgressDirect}); !IsBlocked(err) {
		t.Fatalf("expected cross-origin redirect BlockedError, got %v", err)
	}
}

func TestSOCKS5hRemoteDNSAndAuth(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("proxied-ok"))
	}))
	defer target.Close()
	_, targetPortStr, _ := net.SplitHostPort(strings.TrimPrefix(target.URL, "http://"))

	// Minimal local SOCKS5h server asserting ATYP=0x03 domain name and auth credentials.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen socks5: %v", err)
	}
	defer func() { _ = ln.Close() }()

	var receivedDomain atomic.Value
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer func() { _ = conn.Close() }()
				var head [2]byte
				if _, err := io.ReadFull(conn, head[:]); err != nil {
					return
				}
				methods := make([]byte, head[1])
				if _, err := io.ReadFull(conn, methods); err != nil {
					return
				}
				// Require username/password auth (0x02).
				_, _ = conn.Write([]byte{0x05, 0x02})
				var ah [2]byte
				if _, err := io.ReadFull(conn, ah[:]); err != nil {
					return
				}
				u := make([]byte, ah[1])
				_, _ = io.ReadFull(conn, u)
				var pl [1]byte
				_, _ = io.ReadFull(conn, pl[:])
				pw := make([]byte, pl[0])
				_, _ = io.ReadFull(conn, pw)
				if string(u) != "u1" || string(pw) != "p1secret" {
					_, _ = conn.Write([]byte{0x01, 0x01})
					return
				}
				_, _ = conn.Write([]byte{0x01, 0x00})

				var reqH [4]byte
				if _, err := io.ReadFull(conn, reqH[:]); err != nil {
					return
				}
				if reqH[3] != 0x03 {
					_, _ = conn.Write([]byte{0x05, 0x08, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					return
				}
				var dl [1]byte
				_, _ = io.ReadFull(conn, dl[:])
				dom := make([]byte, dl[0])
				_, _ = io.ReadFull(conn, dom)
				var pb [2]byte
				_, _ = io.ReadFull(conn, pb[:])
				port := binary.BigEndian.Uint16(pb[:])
				receivedDomain.Store(string(dom))

				// Dial actual local test HTTP server on 127.0.0.1:<port>.
				up, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", targetPortStr))
				if err != nil || port == 0 {
					_, _ = conn.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					return
				}
				defer func() { _ = up.Close() }()
				_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
				go func() { _, _ = io.Copy(up, conn) }()
				_, _ = io.Copy(conn, up)
			}(c)
		}
	}()

	pool := NewPool(Options{DialTimeout: 3 * time.Second})
	// Use an unresolvable fake hostname so local DNS cannot possibly succeed — proves remote DNS via ATYP=0x03!
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://remote-only.relaymux.invalid:"+targetPortStr+"/ping", nil)
	resp, err := pool.Do(req, RequestOptions{
		Mode:     domain.EgressProxyRequired,
		ProxyURL: "socks5://u1:p1secret@" + ln.Addr().String(),
	})
	if err != nil {
		t.Fatalf("SOCKS5h request failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "proxied-ok" {
		t.Fatalf("body = %q, want proxied-ok", string(body))
	}
	if got := receivedDomain.Load(); got != "remote-only.relaymux.invalid" {
		t.Fatalf("SOCKS5h proxy received domain %v, want remote-only.relaymux.invalid", got)
	}
	if pool.PoolCount() != 1 {
		t.Fatalf("PoolCount = %d, want 1", pool.PoolCount())
	}
}
