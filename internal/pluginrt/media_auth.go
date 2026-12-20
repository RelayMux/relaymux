package pluginrt

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/media"
)

// ConfigureMediaAuth resolves a fixed credential binding. The media service
// and egress also enforce origin on requests and redirects.
func ConfigureMediaAuth(req *media.StageURLRequest, p ProviderConfig, mode, header string) error {
	if req.PostJSON != "" {
		if !media.SameOriginURL(req.SourceURL, p.BaseURL) {
			return domain.ErrEgressBlocked
		}
		req.AllowedOrigin = p.BaseURL
	}
	header = http.CanonicalHeaderKey(strings.TrimSpace(header))
	switch strings.TrimSpace(mode) {
	case "", "none":
		if header != "" {
			return domain.ErrInvalidConfig
		}
		return nil
	case "provider_bearer":
		if header != "" && header != "Authorization" {
			return domain.ErrInvalidConfig
		}
		req.AuthHeaderName, req.AuthHeader = "Authorization", "Bearer "+p.APIKey
	case "provider_key":
		if header != "" && header != "Authorization" {
			return domain.ErrInvalidConfig
		}
		req.AuthHeaderName, req.AuthHeader = "Authorization", "Key "+p.APIKey
	case "x-goog-api-key", "xi-api-key":
		name := http.CanonicalHeaderKey(mode)
		if header != "" && header != name {
			return domain.ErrInvalidConfig
		}
		req.AuthHeaderName, req.AuthHeader = name, p.APIKey
	case "provider_api_key":
		switch header {
		case "Api-Key", "X-Api-Key", "X-Goog-Api-Key", "Xi-Api-Key", "X-Ark-Api-Key":
		default:
			return domain.ErrInvalidConfig
		}
		req.AuthHeaderName, req.AuthHeader = header, p.APIKey
	default:
		return domain.ErrInvalidConfig
	}
	base, err := url.Parse(p.BaseURL)
	if err != nil || base.Host == "" || base.User != nil || strings.TrimSpace(p.APIKey) == "" {
		return domain.ErrInvalidConfig
	}
	if !media.SameOriginURL(req.SourceURL, p.BaseURL) {
		return domain.ErrEgressBlocked
	}
	req.AllowedOrigin = p.BaseURL
	return nil
}
