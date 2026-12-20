package egress

import (
	"context"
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
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const vertexScope = "https://www.googleapis.com/auth/cloud-platform"

type serviceAccount struct {
	Type         string `json:"type"`
	ClientEmail  string `json:"client_email"`
	PrivateKey   string `json:"private_key"`
	PrivateKeyID string `json:"private_key_id"`
	TokenURI     string `json:"token_uri"`
}

type oauthEntry struct {
	token   string
	refresh time.Time
	done    chan struct{}
	err     error
}

func (p *Pool) vertexToken(ctx context.Context, provider domain.Provider, sa serviceAccount, opts RequestOptions, rejected *oauthEntry) (*oauthEntry, error) {
	scope := provider.OutboundProfile.Vertex.Scope
	if scope == "" {
		scope = vertexScope
	}
	proxyScope := opts.ProxyURL
	if opts.ProxyRecord != nil {
		// Binding the entry to the proxy revision prevents reuse across egress configurations.
		proxyScope = opts.ProxyRecord.ID + opts.ProxyRecord.UpdatedAt.Format(time.RFC3339Nano)
	}
	v := provider.OutboundProfile.Vertex
	cacheKey := sha256.Sum256([]byte(strings.Join([]string{provider.ID, provider.BaseURL,
		provider.AuthConfigJSON, scope, v.Project, v.Location, string(opts.Mode), proxyScope}, "\x00")))
	for {
		now := p.opts.Now()
		p.oauthMu.Lock()
		entry := p.oauth[cacheKey]
		if entry != nil && entry.done != nil {
			done := entry.done
			p.oauthMu.Unlock()
			select {
			case <-done:
				if entry.err != nil {
					return nil, entry.err
				}
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if entry != nil && now.Before(entry.refresh) && entry != rejected {
			p.oauthMu.Unlock()
			return entry, nil
		}
		if entry == nil && len(p.oauth) >= 256 {
			var oldest [32]byte
			var earliest time.Time
			evict := false
			for k, candidate := range p.oauth {
				if candidate.done == nil && (!evict || candidate.refresh.Before(earliest)) {
					oldest, earliest, evict = k, candidate.refresh, true
				}
			}
			if !evict {
				p.oauthMu.Unlock()
				return nil, fmt.Errorf("Vertex token refresh capacity exceeded")
			}
			delete(p.oauth, oldest)
		}
		entry = &oauthEntry{done: make(chan struct{})}
		p.oauth[cacheKey] = entry
		p.oauthMu.Unlock()

		token, ttl, err := p.exchangeVertexToken(ctx, sa, scope, opts)
		p.oauthMu.Lock()
		entry.token, entry.err = token, err
		entry.refresh = p.opts.Now().Add(ttl - min(time.Minute, ttl/5))
		close(entry.done)
		entry.done = nil
		if err != nil {
			delete(p.oauth, cacheKey)
		}
		p.oauthMu.Unlock()
		return entry, err
	}
}

func (p *Pool) exchangeVertexToken(ctx context.Context, sa serviceAccount, scope string, opts RequestOptions) (string, time.Duration, error) {
	if sa.Type != "" && sa.Type != "service_account" {
		return "", 0, fmt.Errorf("invalid Vertex service account type")
	}
	if sa.TokenURI == "" {
		sa.TokenURI = "https://oauth2.googleapis.com/token"
	}
	uri, err := url.Parse(sa.TokenURI)
	if err != nil || !allowedTokenURI(uri) || !strings.Contains(sa.ClientEmail, "@") || strings.TrimSpace(scope) == "" {
		return "", 0, fmt.Errorf("invalid Vertex token exchange configuration")
	}
	block, rest := pem.Decode([]byte(sa.PrivateKey))
	if block == nil || len(strings.TrimSpace(string(rest))) != 0 {
		return "", 0, fmt.Errorf("invalid Vertex service account private key")
	}
	var key *rsa.PrivateKey
	if block.Type == "RSA PRIVATE KEY" {
		key, err = x509.ParsePKCS1PrivateKey(block.Bytes)
	} else if block.Type == "PRIVATE KEY" {
		var parsed any
		parsed, err = x509.ParsePKCS8PrivateKey(block.Bytes)
		key, _ = parsed.(*rsa.PrivateKey)
	}
	if err != nil || key == nil || key.N.BitLen() < 2048 {
		return "", 0, fmt.Errorf("invalid Vertex service account RSA key")
	}

	tokenCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	opts.NoRedirect = true
	now := p.opts.Now()
	for attempt := range 2 {
		jwt, err := vertexAssertion(sa, key, scope, now)
		if err != nil {
			return "", 0, err
		}
		form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {jwt}}
		req, err := http.NewRequestWithContext(tokenCtx, http.MethodPost, uri.String(), strings.NewReader(form.Encode()))
		if err != nil {
			return "", 0, fmt.Errorf("invalid Vertex token request")
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		callOpts := opts
		callOpts.ExtraSecrets = append(append([]string(nil), opts.ExtraSecrets...), jwt)
		resp, err := p.Do(req, callOpts)
		if err != nil {
			return "", 0, safeCloudError(err)
		}
		var wire struct {
			Token   string `json:"access_token"`
			Expires int64  `json:"expires_in"`
			Type    string `json:"token_type"`
			Error   string `json:"error"`
		}
		decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&wire)
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK && decodeErr == nil && validHeaderSecret(wire.Token) &&
			wire.Expires > 0 && wire.Expires <= 86400 && (wire.Type == "" || strings.EqualFold(wire.Type, "Bearer")) {
			return wire.Token, time.Duration(wire.Expires) * time.Second, nil
		}
		date, dateErr := http.ParseTime(resp.Header.Get("Date"))
		if attempt == 0 && wire.Error == "invalid_grant" && dateErr == nil && usableClockSkew(date.Sub(now)) {
			now = date
			continue
		}
		return "", 0, fmt.Errorf("Vertex token exchange rejected")
	}
	return "", 0, fmt.Errorf("Vertex token exchange rejected")
}

func allowedTokenURI(u *url.URL) bool {
	if u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.Opaque != "" {
		return false
	}
	if u.Scheme == "https" && (u.Host == "oauth2.googleapis.com" && u.Path == "/token" ||
		u.Host == "accounts.google.com" && u.Path == "/o/oauth2/token") {
		return true
	}
	// Loopback token emulators still require the configured Pool to allow loopback.
	addr, err := netip.ParseAddr(u.Hostname())
	return err == nil && addr.IsLoopback() && (u.Scheme == "http" || u.Scheme == "https")
}

func vertexAssertion(sa serviceAccount, key *rsa.PrivateKey, scope string, now time.Time) (string, error) {
	header := map[string]string{"alg": "RS256", "typ": "JWT"}
	if sa.PrivateKeyID != "" {
		header["kid"] = sa.PrivateKeyID
	}
	issued := now.Add(-30 * time.Second)
	claims := map[string]any{"iss": sa.ClientEmail, "aud": sa.TokenURI, "scope": scope,
		"iat": issued.Unix(), "exp": issued.Add(time.Hour).Unix()}
	h, _ := json.Marshal(header)
	c, _ := json.Marshal(claims)
	enc := base64.RawURLEncoding
	data := enc.EncodeToString(h) + "." + enc.EncodeToString(c)
	digest := sha256.Sum256([]byte(data))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("could not sign Vertex assertion")
	}
	return data + "." + enc.EncodeToString(sig), nil
}
