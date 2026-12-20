package pluginrt

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/media"
)

const maxPluginHTTPBodyBytes int64 = 20 << 20 // 20 MiB response body cap

var hopByHopHeaders = map[string]struct{}{
	"connection":          {},
	"keep-alive":          {},
	"proxy-authenticate":  {},
	"proxy-authorization": {},
	"te":                  {},
	"trailer":             {},
	"trailers":            {},
	"transfer-encoding":   {},
	"upgrade":             {},
}

// DefaultHTTPExecutor executes outbound plugin HTTP calls strictly via internal/egress.
func DefaultHTTPExecutor(pool *egress.Pool) HTTPExecutor {
	if pool == nil {
		pool = egress.NewPool(egress.Options{})
	}
	return func(ctx context.Context, input HTTPRequestInput, opts egress.RequestOptions) (HTTPResponseOutput, error) {
		method := strings.ToUpper(strings.TrimSpace(input.Method))
		if method == "" {
			method = http.MethodGet
		}
		switch method {
		case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead:
		default:
			return HTTPResponseOutput{}, fmt.Errorf("%w: unsupported http method %q", domain.ErrPluginError, method)
		}

		var bodyReader io.Reader
		if input.BodyBase64 != "" {
			raw, err := base64.StdEncoding.DecodeString(input.BodyBase64)
			if err != nil {
				return HTTPResponseOutput{}, fmt.Errorf("%w: invalid body_base64", domain.ErrPluginError)
			}
			bodyReader = bytes.NewReader(raw)
		} else if input.Body != "" {
			bodyReader = strings.NewReader(input.Body)
		}

		req, err := http.NewRequestWithContext(ctx, method, strings.TrimSpace(input.URL), bodyReader)
		if err != nil {
			return HTTPResponseOutput{}, fmt.Errorf("%w: invalid request url: %v", domain.ErrPluginError, err)
		}
		for k, v := range input.Headers {
			if _, drop := hopByHopHeaders[strings.ToLower(strings.TrimSpace(k))]; drop {
				continue
			}
			req.Header.Set(k, v)
		}
		if strings.TrimSpace(input.ContentType) != "" && req.Header.Get("Content-Type") == "" {
			req.Header.Set("Content-Type", input.ContentType)
		}

		resp, err := pool.Do(req, opts)
		if err != nil {
			return HTTPResponseOutput{}, err
		}
		defer func() { _ = resp.Body.Close() }()

		rawResp, err := io.ReadAll(io.LimitReader(resp.Body, maxPluginHTTPBodyBytes+1))
		if err != nil {
			return HTTPResponseOutput{}, fmt.Errorf("%w: read upstream response failed", domain.ErrPluginError)
		}
		if int64(len(rawResp)) > maxPluginHTTPBodyBytes {
			return HTTPResponseOutput{}, fmt.Errorf("%w: upstream response exceeds 20 MiB cap", domain.ErrPluginError)
		}

		outHeaders := make(map[string]string, len(resp.Header))
		for k, vals := range resp.Header {
			lk := strings.ToLower(k)
			if _, drop := hopByHopHeaders[lk]; drop {
				continue
			}
			if len(vals) > 0 {
				outHeaders[lk] = vals[0]
			}
		}

		ct := strings.ToLower(outHeaders["content-type"])
		out := HTTPResponseOutput{
			Status:  resp.StatusCode,
			Headers: outHeaders,
		}
		if isBinaryContentType(ct) {
			out.BodyBase64 = base64.StdEncoding.EncodeToString(rawResp)
		} else {
			out.Body = string(rawResp)
		}
		return out, nil
	}
}

// DefaultMediaStager wires host.media.stage to internal/media S3/R2 custody.
func DefaultMediaStager(mediaSvc *media.Service, taskID, userID string) MediaStager {
	return func(ctx context.Context, input StageMediaInput, opts egress.RequestOptions) (StageMediaOutput, error) {
		if mediaSvc == nil {
			return StageMediaOutput{}, domain.ErrMediaUnavailable
		}
		var (
			staged media.StagedAsset
			err    error
		)
		if input.PostJSON != "" {
			if input.DataBase64 != "" || (input.AuthMode != "provider_bearer" && input.AuthMode != "none") ||
				len(input.PostJSON) > 1<<20 || !json.Valid([]byte(input.PostJSON)) || !strings.HasPrefix(input.ContentType, "audio/") {
				return StageMediaOutput{}, fmt.Errorf("%w: invalid authenticated audio staging request", domain.ErrPluginError)
			}
			var authorization string
			if input.AuthMode == "provider_bearer" {
				if input.Provider.APIKey == "" {
					return StageMediaOutput{}, fmt.Errorf("%w: audio provider credential unavailable", domain.ErrPluginError)
				}
				authorization = "Bearer " + input.Provider.APIKey
			}
			staged, err = mediaSvc.StageFromURL(ctx, media.StageURLRequest{
				TaskID: taskID, UserID: userID, SourceURL: input.URL, ContentType: input.ContentType,
				PostJSON: input.PostJSON, AllowedOrigin: input.Provider.BaseURL,
				AuthHeader: authorization, EgressOpts: opts,
			})
		} else if strings.TrimSpace(input.DataBase64) != "" {
			raw, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(input.DataBase64))
			if decErr != nil {
				return StageMediaOutput{}, fmt.Errorf("%w: invalid media data_base64", domain.ErrPluginError)
			}
			staged, err = mediaSvc.StageBytes(ctx, media.StageBytesRequest{
				TaskID:      taskID,
				UserID:      userID,
				Data:        raw,
				ContentType: input.ContentType,
			})
		} else if strings.TrimSpace(input.URL) != "" {
			staged, err = mediaSvc.StageFromURL(ctx, media.StageURLRequest{
				TaskID:       taskID,
				UserID:       userID,
				SourceURL:    input.URL,
				ContentType:  input.ContentType,
				FilenameHint: input.FilenameHint,
				EgressOpts:   opts,
			})
		} else {
			return StageMediaOutput{}, fmt.Errorf("%w: media.stage requires url or data_base64", domain.ErrPluginError)
		}
		if err != nil {
			return StageMediaOutput{}, err
		}
		return StageMediaOutput{
			AssetID:     staged.Asset.ID,
			URL:         staged.SignedPath,
			ContentType: staged.Asset.ContentType,
			SizeBytes:   staged.Asset.SizeBytes,
			SHA256:      staged.Asset.SHA256,
		}, nil
	}
}

func isBinaryContentType(ct string) bool {
	return strings.HasPrefix(ct, "image/") ||
		strings.HasPrefix(ct, "video/") ||
		strings.HasPrefix(ct, "audio/") ||
		strings.HasPrefix(ct, "application/octet-stream")
}

// Crypto helpers exposed via host.crypto.
func cryptoSHA256Hex(data string) string {
	sum := sha256.Sum256([]byte(data))
	return hex.EncodeToString(sum[:])
}

func cryptoHMACSHA256Hex(key, data string) string {
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write([]byte(data))
	return hex.EncodeToString(mac.Sum(nil))
}

func cryptoJWTHS256(secret string, header map[string]any, payload map[string]any) (string, error) {
	if header == nil {
		header = map[string]any{"alg": "HS256", "typ": "JWT"}
	}
	if _, ok := header["alg"]; !ok {
		header["alg"] = "HS256"
	}
	if _, ok := header["typ"]; !ok {
		header["typ"] = "JWT"
	}
	hBytes, err := json.Marshal(header)
	if err != nil {
		return "", err
	}
	pBytes, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	signingInput := base64.RawURLEncoding.EncodeToString(hBytes) + "." + base64.RawURLEncoding.EncodeToString(pBytes)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(signingInput))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return signingInput + "." + sig, nil
}

// ValidateNoUpstreamLeak ensures plugin output never leaks upstream vendor hosts, raw http(s) URLs, or secrets.
func ValidateNoUpstreamLeak(result map[string]any, provider ProviderConfig) error {
	if len(result) == 0 {
		return nil
	}
	var forbidden []string
	if u, err := url.Parse(strings.TrimSpace(provider.BaseURL)); err == nil && u.Host != "" {
		forbidden = append(forbidden, strings.ToLower(u.Hostname()))
	}
	if key := strings.TrimSpace(provider.APIKey); len(key) >= 4 {
		forbidden = append(forbidden, strings.ToLower(key))
	}
	return scanValueForLeaks("", result, forbidden)
}

func scanValueForLeaks(key string, v any, forbidden []string) error {
	switch val := v.(type) {
	case map[string]any:
		for k, child := range val {
			if err := scanValueForLeaks(strings.ToLower(k), child, forbidden); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range val {
			if err := scanValueForLeaks(key, child, forbidden); err != nil {
				return err
			}
		}
	case string:
		lower := strings.ToLower(strings.TrimSpace(val))
		for _, bad := range forbidden {
			if bad != "" && strings.Contains(lower, bad) {
				return fmt.Errorf("%w: plugin output leaked upstream host or credential", domain.ErrPluginError)
			}
		}
		if (key == "url" || strings.HasSuffix(key, "_url")) &&
			(strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "//")) {
			return fmt.Errorf("%w: plugin returned un-staged external media URL", domain.ErrPluginError)
		}
	}
	return nil
}
