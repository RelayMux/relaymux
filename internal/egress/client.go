package egress

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const (
	defaultMaxPooledProxies    = 256
	defaultMaxIdleConns        = 256
	defaultMaxIdleConnsPerHost = 128
	maxSameOriginRedirects     = 5
	defaultDialTimeout         = 15 * time.Second
)

// Options configures a Pool's direct SSRF policy, transport timeouts, and connection pools.
type Options struct {
	SSRF                  SSRFPolicy
	DialTimeout           time.Duration
	ResponseHeaderTimeout time.Duration
	HTTP2ReadIdleTimeout  time.Duration
	HTTP2PingTimeout      time.Duration
	MaxIdleConns          int
	MaxIdleConnsPerHost   int
	MaxPooledProxies      int
	TLSConfig             *tls.Config
	Now                   func() time.Time
}

// RequestOptions controls per-call egress isolation, proxy selection, and credential scrubbing.
type RequestOptions struct {
	Mode                  domain.EgressMode
	ProxyURL              string
	ProxyRecord           *domain.EgressProxy
	ExtraSecrets          []string
	NoRedirect            bool
	ResponseHeaderTimeout time.Duration
	oauthBound            *oauthEntry
}

type poolEntry struct {
	key        string
	maskedURL  string
	transport  *http.Transport
	lastUsedAt time.Time
}

// Pool manages isolated per-proxy HTTP transports and a direct SSRF-guarded transport.
// It never consults process-level HTTP_PROXY/HTTPS_PROXY environment variables.
type Pool struct {
	opts      Options
	directTr  *http.Transport
	mu        sync.Mutex
	proxyPool map[string]*poolEntry
	oauthMu   sync.Mutex
	oauth     map[[32]byte]*oauthEntry
}

// NewPool creates an isolated egress client pool.
func NewPool(opts Options) *Pool {
	if opts.DialTimeout <= 0 {
		opts.DialTimeout = defaultDialTimeout
	}
	if opts.ResponseHeaderTimeout <= 0 {
		opts.ResponseHeaderTimeout = 10 * time.Minute
	}
	if opts.HTTP2ReadIdleTimeout <= 0 {
		opts.HTTP2ReadIdleTimeout = 30 * time.Second
	}
	if opts.HTTP2PingTimeout <= 0 {
		opts.HTTP2PingTimeout = 15 * time.Second
	}
	if opts.MaxIdleConnsPerHost <= 0 {
		opts.MaxIdleConnsPerHost = defaultMaxIdleConnsPerHost
	}
	if opts.MaxIdleConns <= 0 {
		opts.MaxIdleConns = max(defaultMaxIdleConns, opts.MaxIdleConnsPerHost)
	}
	if opts.MaxIdleConns < opts.MaxIdleConnsPerHost {
		opts.MaxIdleConns = opts.MaxIdleConnsPerHost
	}
	if opts.MaxPooledProxies <= 0 {
		opts.MaxPooledProxies = defaultMaxPooledProxies
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	directDialer := &net.Dialer{
		Timeout:   opts.DialTimeout,
		KeepAlive: 30 * time.Second,
		Control:   opts.SSRF.DialControl(),
	}
	directTr := &http.Transport{
		Proxy:                 nil, // Explicitly ignore process-level proxy env vars.
		DialContext:           directDialer.DialContext,
		ForceAttemptHTTP2:     true,
		HTTP2:                 opts.http2Config(),
		ResponseHeaderTimeout: opts.ResponseHeaderTimeout,
		MaxIdleConns:          opts.MaxIdleConns,
		MaxIdleConnsPerHost:   opts.MaxIdleConnsPerHost,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		TLSClientConfig:       opts.transportTLS(),
	}
	return &Pool{
		opts:      opts,
		directTr:  directTr,
		proxyPool: make(map[string]*poolEntry),
		oauth:     make(map[[32]byte]*oauthEntry),
	}
}

// Do executes req under the requested isolation mode with fail-closed proxy enforcement,
// same-origin redirect enforcement, and credential scrubbing on all errors.
func (p *Pool) Do(req *http.Request, opts RequestOptions) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, newBlockedError("egress_invalid_target_url", "request URL is required", 400, false, nil)
	}
	scheme := strings.ToLower(req.URL.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, newBlockedError("egress_invalid_target_url", fmt.Sprintf("unsupported target scheme %q", scheme), 400, false, nil)
	}

	mode := opts.Mode
	if mode == "" {
		mode = domain.EgressDirect
	}
	if mode != domain.EgressDirect && mode != domain.EgressProxyRequired {
		return nil, newBlockedError("egress_invalid_mode", fmt.Sprintf("unknown egress mode %q", mode), 400, false, nil)
	}

	var (
		useProxy  bool
		proxyInfo ProxyInfo
		err       error
	)

	if opts.ProxyRecord != nil {
		useProxy = true
		proxyInfo, err = BuildProxyURL(*opts.ProxyRecord)
		if err != nil {
			return nil, err
		}
	} else if strings.TrimSpace(opts.ProxyURL) != "" {
		useProxy = true
		proxyInfo, err = ParseProxyURL(opts.ProxyURL)
		if err != nil {
			return nil, err
		}
	} else if mode == domain.EgressProxyRequired {
		return nil, newBlockedError("egress_proxy_required", "provider requires isolated egress proxy but none is configured", 503, true, nil)
	}

	var tr *http.Transport
	secrets := make([]string, 0, len(opts.ExtraSecrets)+len(proxyInfo.Secrets))
	secrets = append(secrets, opts.ExtraSecrets...)
	if useProxy {
		secrets = append(secrets, proxyInfo.Secrets...)
		tr = p.getOrCreateProxyTransport(proxyInfo)
	} else {
		tr = p.directTr
	}

	origin := urlOrigin(req.URL)
	client := &http.Client{
		Transport: tr,
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if opts.NoRedirect {
				return http.ErrUseLastResponse
			}
			if len(via) > maxSameOriginRedirects {
				return newBlockedError("egress_too_many_redirects", fmt.Sprintf("exceeded %d same-origin redirects", maxSameOriginRedirects), 502, false, nil, secrets...)
			}
			if urlOrigin(next.URL) != origin {
				return newBlockedError("egress_cross_origin_redirect", fmt.Sprintf("blocked cross-origin redirect from %s to %s", origin, urlOrigin(next.URL)), 502, false, nil, secrets...)
			}
			return nil
		},
	}

	resp, err := doWithHeaderBudget(client, req, opts.ResponseHeaderTimeout)
	if err != nil {
		return nil, p.wrapError(err, useProxy, proxyInfo, secrets)
	}
	return resp, nil
}

func (o Options) http2Config() *http.HTTP2Config {
	return &http.HTTP2Config{SendPingTimeout: o.HTTP2ReadIdleTimeout, PingTimeout: o.HTTP2PingTimeout}
}

func (o Options) transportTLS() *tls.Config {
	cfg := o.TLSConfig.Clone()
	if cfg != nil {
		cfg.NextProtos = slices.Clone(cfg.NextProtos)
	}
	return cfg
}

func doWithHeaderBudget(client *http.Client, req *http.Request, budget time.Duration) (*http.Response, error) {
	if budget <= 0 {
		return client.Do(req)
	}
	ctx, cancel := context.WithCancel(req.Context())
	expired := make(chan struct{})
	timer := time.AfterFunc(budget, func() {
		cancel()
		close(expired)
	})
	resp, err := client.Do(req.WithContext(ctx))
	if !timer.Stop() {
		<-expired
		if resp != nil {
			_ = resp.Body.Close()
		}
		if parentErr := req.Context().Err(); parentErr != nil {
			return nil, parentErr
		}
		return nil, context.DeadlineExceeded
	}
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = &cancelOnClose{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelOnClose) Close() error {
	defer b.cancel()
	return b.ReadCloser.Close()
}

func (p *Pool) wrapError(err error, useProxy bool, proxyInfo ProxyInfo, secrets []string) error {
	var blocked *BlockedError
	if errors.As(err, &blocked) {
		blocked.Message = ScrubCredentials(blocked.Message, secrets...)
		return blocked
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	if useProxy {
		return newBlockedError(
			"egress_proxy_request_failed",
			fmt.Sprintf("proxied request via %s failed: %v", proxyInfo.MaskedURL, err),
			503,
			true,
			err,
			secrets...,
		)
	}
	return fmt.Errorf("egress request failed: %s", ScrubCredentials(err.Error(), secrets...))
}

func (p *Pool) getOrCreateProxyTransport(info ProxyInfo) *http.Transport {
	sum := sha256.Sum256([]byte(info.NormalizedURL))
	key := hex.EncodeToString(sum[:])

	p.mu.Lock()
	defer p.mu.Unlock()

	if hit, ok := p.proxyPool[key]; ok {
		hit.lastUsedAt = time.Now()
		return hit.transport
	}

	if len(p.proxyPool) >= p.opts.MaxPooledProxies {
		var oldestKey string
		var oldestTime time.Time
		for k, entry := range p.proxyPool {
			if oldestKey == "" || entry.lastUsedAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = entry.lastUsedAt
			}
		}
		if oldestKey != "" {
			p.proxyPool[oldestKey].transport.CloseIdleConnections()
			delete(p.proxyPool, oldestKey)
		}
	}

	tr := &http.Transport{
		MaxIdleConns:          p.opts.MaxIdleConns,
		MaxIdleConnsPerHost:   p.opts.MaxIdleConnsPerHost,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		TLSClientConfig:       p.opts.transportTLS(),
		ForceAttemptHTTP2:     true,
		HTTP2:                 p.opts.http2Config(),
		ResponseHeaderTimeout: p.opts.ResponseHeaderTimeout,
	}
	if info.Scheme == "socks5h" {
		tr.Proxy = nil
		tr.DialContext = func(ctx context.Context, _, addr string) (net.Conn, error) {
			return dialSOCKS5h(ctx, info, addr, p.opts.DialTimeout)
		}
	} else {
		proxyDialer := &net.Dialer{Timeout: p.opts.DialTimeout, KeepAlive: 30 * time.Second}
		tr.DialContext = proxyDialer.DialContext
		tr.Proxy = http.ProxyURL(info.ParsedURL)
	}

	p.proxyPool[key] = &poolEntry{
		key:        key,
		maskedURL:  info.MaskedURL,
		transport:  tr,
		lastUsedAt: time.Now(),
	}
	return tr
}

// PoolStats reports live isolated egress pool sizing and idle connection configuration.
type PoolStats struct {
	ActiveProxyPools    int `json:"active_proxy_pools"`
	MaxPooledProxies    int `json:"max_pooled_proxies"`
	MaxIdleConns        int `json:"max_idle_conns"`
	MaxIdleConnsPerHost int `json:"max_idle_conns_per_host"`
	IdleConnTimeoutSec  int `json:"idle_conn_timeout_sec"`
}

// PoolCount returns the number of active isolated proxy pools (for diagnostics & tests).
func (p *Pool) PoolCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.proxyPool)
}

// Stats returns a pure in-memory snapshot of egress proxy pools and HTTP transport limits.
func (p *Pool) Stats() PoolStats {
	if p == nil {
		return PoolStats{}
	}
	p.mu.Lock()
	active := len(p.proxyPool)
	p.mu.Unlock()
	idleSec := 0
	if p.directTr != nil {
		idleSec = int(p.directTr.IdleConnTimeout.Seconds())
	}
	return PoolStats{
		ActiveProxyPools:    active,
		MaxPooledProxies:    p.opts.MaxPooledProxies,
		MaxIdleConns:        p.opts.MaxIdleConns,
		MaxIdleConnsPerHost: p.opts.MaxIdleConnsPerHost,
		IdleConnTimeoutSec:  idleSec,
	}
}

// CloseIdleConnections releases idle sockets across direct and proxied pools.
func (p *Pool) CloseIdleConnections() {
	p.directTr.CloseIdleConnections()
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, entry := range p.proxyPool {
		entry.transport.CloseIdleConnections()
	}
}

func urlOrigin(u *url.URL) string {
	if u == nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" || (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		return scheme + "://" + host
	}
	return scheme + "://" + net.JoinHostPort(host, port)
}
