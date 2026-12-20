package egress

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type cloudCredential struct {
	AWSCredentials
	serviceAccount
	NestedAccount *serviceAccount `json:"service_account"`
	APIKey        string          `json:"api_key"`
	AccessToken   string          `json:"access_token"`
	BearerToken   string          `json:"bearer_token"`
	EntraToken    string          `json:"entra_token"`
}

func validHeaderSecret(s string) bool {
	return s != "" && len(s) <= 32768 && strings.TrimSpace(s) == s && !strings.ContainsAny(s, "\r\n\t\x00")
}

func readCloudCredential(p domain.Provider) (cloudCredential, error) {
	var c cloudCredential
	if strings.TrimSpace(p.AuthConfigJSON) == "" || json.Unmarshal([]byte(p.AuthConfigJSON), &c) != nil {
		return c, fmt.Errorf("%w: provider cloud credential is missing or invalid", domain.ErrInvalidConfig)
	}
	if c.NestedAccount != nil {
		c.serviceAccount = *c.NestedAccount
	}
	return c, nil
}

// BindCloudRequest attaches Azure authentication to a Go-owned media request.
// Authorization and its redaction values stay on the host side of the plugin boundary.
func (p *Pool) BindCloudRequest(req *http.Request, provider domain.Provider, opts RequestOptions) (RequestOptions, error) {
	if provider.OutboundProfile.CloudProvider != domain.CloudAzure {
		return opts, domain.ErrUnsupportedProtocol
	}
	cred, err := readCloudCredential(provider)
	if err != nil {
		return opts, err
	}
	return p.bindCloud(req, provider, opts, cred, nil, p.opts.Now())
}

// DoProvider applies native authentication after route selection. Each retry
// uses a fresh request and the same fail-closed proxy and origin.
func (p *Pool) DoProvider(req *http.Request, provider domain.Provider, opts RequestOptions) (*http.Response, error) {
	if provider.OutboundProfile.CloudProvider == "" {
		return p.Do(req, opts)
	}
	cred, err := readCloudCredential(provider)
	if err != nil {
		return nil, err
	}
	now := p.opts.Now()
	first := req.Clone(req.Context())
	bound, err := p.bindCloud(first, provider, opts, cred, nil, now)
	if err != nil {
		return nil, err
	}
	resp, err := p.Do(first, bound)
	if err != nil {
		return nil, safeCloudError(err)
	}
	mode := provider.OutboundProfile.AuthMode
	var rejected *oauthEntry
	retry := false
	if mode == domain.AuthServiceAccount && resp.StatusCode == http.StatusUnauthorized {
		rejected, retry = bound.oauthBound, true
	}
	if mode == domain.AuthSigV4 && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) {
		now, retry = awsRetryClock(resp, p.opts.Now())
	}
	if !retry || (req.Body != nil && req.Body != http.NoBody && req.GetBody == nil) {
		return resp, nil
	}
	_ = resp.Body.Close()
	next := req.Clone(req.Context())
	if req.GetBody != nil {
		next.Body, err = req.GetBody()
		if err != nil {
			return nil, fmt.Errorf("could not replay cloud request")
		}
	}
	bound, err = p.bindCloud(next, provider, opts, cred, rejected, now)
	if err != nil {
		if next.Body != nil {
			_ = next.Body.Close()
		}
		return nil, err
	}
	resp, err = p.Do(next, bound)
	if err != nil {
		return nil, safeCloudError(err)
	}
	return resp, nil
}

func (p *Pool) bindCloud(req *http.Request, provider domain.Provider, opts RequestOptions, cred cloudCredential, rejected *oauthEntry, now time.Time) (RequestOptions, error) {
	base, err := url.Parse(provider.BaseURL)
	if err != nil || req.URL == nil || req.URL.User != nil || base.User != nil || req.Host != "" && req.Host != req.URL.Host ||
		urlOrigin(base) != urlOrigin(req.URL) {
		return opts, newBlockedError("egress_cloud_origin", "cloud request origin refused", 403, false, nil)
	}
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	for key := range req.Header {
		switch strings.ToLower(key) {
		case "authorization", "proxy-authorization", "api-key", "x-api-key", "x-goog-api-key", "cookie",
			"x-amz-content-sha256", "x-amz-date", "x-amz-security-token":
			delete(req.Header, key)
		}
	}
	opts.NoRedirect = true
	opts.Mode = provider.EgressMode
	opts.ExtraSecrets = append(append([]string(nil), opts.ExtraSecrets...), cred.APIKey, cred.AccessToken,
		cred.BearerToken, cred.EntraToken, cred.AccessKeyID, cred.SecretAccessKey, cred.SessionToken, cred.PrivateKey)
	profile := provider.OutboundProfile
	if err := profile.Validate(); err != nil {
		return opts, err
	}
	switch profile.AuthMode {
	case domain.AuthAPIKey:
		if !validHeaderSecret(cred.APIKey) {
			return opts, fmt.Errorf("%w: invalid cloud API key", domain.ErrInvalidConfig)
		}
		switch profile.CloudProvider {
		case domain.CloudAzure:
			req.Header.Set("api-key", cred.APIKey)
		case domain.CloudVertex:
			req.Header.Set("x-goog-api-key", cred.APIKey)
		case domain.CloudAWS:
			req.Header.Set("Authorization", "Bearer "+cred.APIKey)
		}
	case domain.AuthEntra, domain.AuthBearer:
		token := cred.AccessToken
		if token == "" {
			token = cred.EntraToken
		}
		if token == "" {
			token = cred.BearerToken
		}
		if !validHeaderSecret(token) {
			return opts, fmt.Errorf("%w: invalid Azure bearer token", domain.ErrInvalidConfig)
		}
		req.Header.Set("Authorization", "Bearer "+token)
	case domain.AuthSigV4:
		if profile.AWS == nil || profile.AWS.Region == "" {
			return opts, fmt.Errorf("%w: AWS signing region is required", domain.ErrInvalidConfig)
		}
		service := "bedrock"
		if profile.BedrockAPI() == "mantle" {
			service = "bedrock-mantle"
		}
		if err := SignAWSRequest(req, cred.AWSCredentials, profile.AWS.Region, service, now, profile.AWS.SigningPath == "standard"); err != nil {
			return opts, fmt.Errorf("%w: AWS request signing failed", domain.ErrInvalidConfig)
		}
		opts.ExtraSecrets = append(opts.ExtraSecrets, req.Header.Get("Authorization"))
	case domain.AuthServiceAccount:
		if profile.Vertex == nil || profile.Vertex.Project == "" {
			return opts, fmt.Errorf("%w: Vertex project is required", domain.ErrInvalidConfig)
		}
		entry, err := p.vertexToken(req.Context(), provider, cred.serviceAccount, opts, rejected)
		if err != nil {
			return opts, err
		}
		opts.oauthBound = entry
		req.Header.Set("Authorization", "Bearer "+entry.token)
		if req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/models") {
			req.Header.Set("x-goog-user-project", profile.Vertex.Project)
		}
		opts.ExtraSecrets = append(opts.ExtraSecrets, entry.token)
	default:
		return opts, domain.ErrInvalidConfig
	}
	return opts, nil
}

func safeCloudError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var blocked *BlockedError
	if errors.As(err, &blocked) {
		return newBlockedError(blocked.Code, "cloud egress request was blocked", blocked.Status, blocked.Retryable, nil)
	}
	return fmt.Errorf("cloud egress request failed")
}

// CloudResponseGuard rejects exact credential echoes before a cloud reply
// is relayed to a customer or exported to a media plugin.
func CloudResponseGuard(provider domain.Provider, sent *http.Request) func(string) bool {
	if provider.OutboundProfile.CloudProvider == "" {
		return nil
	}
	c, _ := readCloudCredential(provider)
	secrets := []string{c.APIKey, c.AccessToken, c.BearerToken, c.EntraToken,
		c.AccessKeyID, c.SecretAccessKey, c.SessionToken, c.PrivateKey}
	if c.PrivateKey != "" {
		secrets = append(secrets, "-----BEGIN PRIVATE KEY-----", "-----BEGIN RSA PRIVATE KEY-----")
	}
	if sent != nil {
		secrets = append(secrets, strings.TrimPrefix(sent.Header.Get("Authorization"), "Bearer "),
			sent.Header.Get("api-key"), sent.Header.Get("x-goog-api-key"))
	}
	needles := make([]string, 0, len(secrets)*2)
	for _, s := range secrets {
		// Avoid matching trivial mock placeholders such as "key" in normal text.
		if len(s) >= 4 {
			needles = append(needles, s)
			b, _ := json.Marshal(s)
			if escaped := string(b[1 : len(b)-1]); escaped != s {
				needles = append(needles, escaped)
			}
		}
	}
	return func(raw string) bool {
		for _, token := range needles {
			if strings.Contains(raw, token) {
				return false
			}
		}
		return true
	}
}

func usableClockSkew(delta time.Duration) bool {
	delta = delta.Abs()
	return delta > 30*time.Second && delta <= time.Hour
}

type replayReadCloser struct {
	io.Reader
	io.Closer
}

func awsRetryClock(resp *http.Response, now time.Time) (time.Time, bool) {
	kind := resp.Header.Get("x-amzn-errortype")
	if kind == "" {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
		resp.Body = replayReadCloser{io.MultiReader(bytes.NewReader(raw), resp.Body), resp.Body}
		var wire struct {
			Type string `json:"__type"`
			Code string `json:"code"`
		}
		if json.Unmarshal(raw, &wire) == nil {
			kind = wire.Type
			if kind == "" {
				kind = wire.Code
			}
		}
	}
	kind, _, _ = strings.Cut(kind, ":")
	if _, name, ok := strings.Cut(kind, "#"); ok {
		kind = name
	}
	switch kind {
	case "RequestTimeTooSkewed", "RequestExpired", "SignatureDoesNotMatch", "InvalidSignatureException",
		"SignatureExpired", "RequestInTheFuture":
		date, err := http.ParseTime(resp.Header.Get("Date"))
		if err == nil && usableClockSkew(date.Sub(now)) {
			now = date
		}
		return now, true
	default:
		return now, false
	}
}
