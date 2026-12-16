package ops

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
)

const emptyPayloadSHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// ObjectStream represents a readable S3/R2 object body with metadata.
type ObjectStream struct {
	Body          io.ReadCloser
	ContentType   string
	ContentLength int64
}

// S3Client is a pure-Go AWS Signature Version 4 client for S3/R2 object storage.
// All HTTP calls traverse internal/egress for SSRF protection and credential scrubbing.
type S3Client struct {
	cfg    domain.S3Config
	egress *egress.Pool
	nowFn  func() time.Time
}

// NewS3Client validates cfg and builds a SigV4 S3/R2 client.
func NewS3Client(cfg domain.S3Config, pool *egress.Pool) (*S3Client, error) {
	cfg = cfg.Normalized()
	if !cfg.Enabled {
		return nil, fmt.Errorf("%w: s3 storage is disabled", domain.ErrMediaUnavailable)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if pool == nil {
		pool = egress.NewPool(egress.Options{})
	}
	return &S3Client{
		cfg:    cfg,
		egress: pool,
		nowFn:  func() time.Time { return time.Now().UTC() },
	}, nil
}

// BuildKey combines the configured prefix with a relative object path.
func (c *S3Client) BuildKey(rel string) string {
	rel = strings.TrimLeft(strings.TrimSpace(rel), "/")
	if c.cfg.Prefix == "" {
		return rel
	}
	if rel == "" {
		return c.cfg.Prefix
	}
	return c.cfg.Prefix + "/" + rel
}

// PutObject uploads a stream with known size and SHA-256 hex digest using SigV4.
func (c *S3Client) PutObject(ctx context.Context, key string, body io.Reader, size int64, contentType, payloadSHA256 string) error {
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("%w: object key is required", domain.ErrInvalidConfig)
	}
	if payloadSHA256 == "" {
		if body == nil {
			payloadSHA256 = emptyPayloadSHA256
		} else {
			raw, err := io.ReadAll(body)
			if err != nil {
				return fmt.Errorf("read s3 put body: %w", err)
			}
			sum := sha256.Sum256(raw)
			payloadSHA256 = hex.EncodeToString(sum[:])
			size = int64(len(raw))
			body = bytes.NewReader(raw)
		}
	}
	targetURL, err := c.objectURL(key)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, targetURL, body)
	if err != nil {
		return err
	}
	req.ContentLength = size
	if strings.TrimSpace(contentType) != "" {
		req.Header.Set("Content-Type", contentType)
	}
	c.signRequest(req, payloadSHA256)

	resp, err := c.egress.Do(req, egress.RequestOptions{
		Mode:         domain.EgressDirect,
		ExtraSecrets: []string{c.cfg.SecretAccessKey, c.cfg.AccessKeyID},
	})
	if err != nil {
		return fmt.Errorf("%w: s3 put failed: %v", domain.ErrMediaUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("%w: s3 put status %d: %s", domain.ErrMediaUnavailable, resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	return nil
}

// GetObject opens a streaming download from S3/R2. Caller must close Body.
func (c *S3Client) GetObject(ctx context.Context, key string) (*ObjectStream, error) {
	if strings.TrimSpace(key) == "" {
		return nil, fmt.Errorf("%w: object key is required", domain.ErrInvalidConfig)
	}
	targetURL, err := c.objectURL(key)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	c.signRequest(req, emptyPayloadSHA256)

	resp, err := c.egress.Do(req, egress.RequestOptions{
		Mode:         domain.EgressDirect,
		ExtraSecrets: []string{c.cfg.SecretAccessKey, c.cfg.AccessKeyID},
	})
	if err != nil {
		return nil, fmt.Errorf("%w: s3 get failed: %v", domain.ErrMediaUnavailable, err)
	}
	if resp.StatusCode == http.StatusNotFound {
		_ = resp.Body.Close()
		return nil, domain.ErrNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		_ = resp.Body.Close()
		return nil, fmt.Errorf("%w: s3 get status %d: %s", domain.ErrMediaUnavailable, resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	return &ObjectStream{
		Body:          resp.Body,
		ContentType:   resp.Header.Get("Content-Type"),
		ContentLength: resp.ContentLength,
	}, nil
}

// DeleteObject removes an object from S3/R2 (treating 404 as idempotent success).
func (c *S3Client) DeleteObject(ctx context.Context, key string) error {
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("%w: object key is required", domain.ErrInvalidConfig)
	}
	targetURL, err := c.objectURL(key)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, targetURL, nil)
	if err != nil {
		return err
	}
	c.signRequest(req, emptyPayloadSHA256)

	resp, err := c.egress.Do(req, egress.RequestOptions{
		Mode:         domain.EgressDirect,
		ExtraSecrets: []string{c.cfg.SecretAccessKey, c.cfg.AccessKeyID},
	})
	if err != nil {
		return fmt.Errorf("%w: s3 delete failed: %v", domain.ErrMediaUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound || (resp.StatusCode >= 200 && resp.StatusCode < 300) {
		return nil
	}
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	return fmt.Errorf("%w: s3 delete status %d: %s", domain.ErrMediaUnavailable, resp.StatusCode, strings.TrimSpace(string(snippet)))
}

func (c *S3Client) objectURL(key string) (string, error) {
	u, err := url.Parse(c.cfg.Endpoint)
	if err != nil {
		return "", fmt.Errorf("%w: invalid s3 endpoint: %v", domain.ErrInvalidConfig, err)
	}
	cleanKey := strings.TrimLeft(key, "/")
	basePath := strings.TrimRight(u.Path, "/")
	if c.cfg.ForcePathStyle {
		u.Path = basePath + "/" + c.cfg.Bucket + "/" + cleanKey
	} else {
		u.Host = c.cfg.Bucket + "." + u.Host
		u.Path = basePath + "/" + cleanKey
	}
	return u.String(), nil
}

func (c *S3Client) signRequest(req *http.Request, payloadHash string) {
	now := c.nowFn().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")

	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	host := req.Host
	if host == "" {
		host = req.URL.Host
	}

	headersToSign := map[string]string{
		"host":                 host,
		"x-amz-content-sha256": payloadHash,
		"x-amz-date":           amzDate,
	}
	if ct := strings.TrimSpace(req.Header.Get("Content-Type")); ct != "" {
		headersToSign["content-type"] = ct
	}

	authHeader := BuildSigV4Authorization(
		req.Method,
		req.URL,
		headersToSign,
		payloadHash,
		c.cfg.AccessKeyID,
		c.cfg.SecretAccessKey,
		c.cfg.Region,
		"s3",
		amzDate,
		dateStamp,
	)
	req.Header.Set("Authorization", authHeader)
}

// BuildSigV4Authorization computes an AWS4-HMAC-SHA256 Authorization header value.
func BuildSigV4Authorization(
	method string,
	u *url.URL,
	headers map[string]string,
	payloadHash string,
	accessKeyID string,
	secretAccessKey string,
	region string,
	service string,
	amzDate string,
	dateStamp string,
) string {
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, strings.ToLower(k))
	}
	sort.Strings(keys)

	var canonHeaders strings.Builder
	for _, k := range keys {
		canonHeaders.WriteString(k)
		canonHeaders.WriteByte(':')
		canonHeaders.WriteString(strings.TrimSpace(headers[k]))
		canonHeaders.WriteByte('\n')
	}
	signedHeaders := strings.Join(keys, ";")

	canonURI := awsCanonicalURI(u.Path)
	canonQuery := awsCanonicalQuery(u.Query())
	canonReq := strings.Join([]string{
		method,
		canonURI,
		canonQuery,
		canonHeaders.String(),
		signedHeaders,
		payloadHash,
	}, "\n")

	canonHash := sha256.Sum256([]byte(canonReq))
	scope := fmt.Sprintf("%s/%s/%s/aws4_request", dateStamp, region, service)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		hex.EncodeToString(canonHash[:]),
	}, "\n")

	kDate := hmacSHA256([]byte("AWS4"+secretAccessKey), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, service)
	kSigning := hmacSHA256(kService, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))

	return fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		accessKeyID, scope, signedHeaders, signature)
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(data))
	return mac.Sum(nil)
}

func awsCanonicalURI(path string) string {
	if path == "" {
		return "/"
	}
	parts := strings.Split(path, "/")
	for i, seg := range parts {
		parts[i] = awsURIEncode(seg)
	}
	res := strings.Join(parts, "/")
	if !strings.HasPrefix(res, "/") {
		res = "/" + res
	}
	return res
}

func awsCanonicalQuery(q url.Values) string {
	if len(q) == 0 {
		return ""
	}
	type pair struct{ k, v string }
	var pairs []pair
	for k, vals := range q {
		ek := awsURIEncode(k)
		if len(vals) == 0 {
			pairs = append(pairs, pair{ek, ""})
			continue
		}
		for _, v := range vals {
			pairs = append(pairs, pair{ek, awsURIEncode(v)})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].k != pairs[j].k {
			return pairs[i].k < pairs[j].k
		}
		return pairs[i].v < pairs[j].v
	})
	var b strings.Builder
	for i, p := range pairs {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(p.k)
		b.WriteByte('=')
		b.WriteString(p.v)
	}
	return b.String()
}

func awsURIEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') ||
			ch == '-' || ch == '_' || ch == '.' || ch == '~' {
			b.WriteByte(ch)
		} else {
			fmt.Fprintf(&b, "%%%02X", ch)
		}
	}
	return b.String()
}
