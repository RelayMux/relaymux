package protocol

import (
	"net/http"

	"github.com/RelayMux/relaymux/internal/domain"
)

// BuildUpstreamEndpoint returns an empty endpoint for invalid provider configuration.
// Dispatch callers use ResolveUpstreamEndpoint to distinguish configuration errors.
func BuildUpstreamEndpoint(p domain.Provider, upstreamModel string, isStream bool) (string, http.Header) {
	target, headers, _ := ResolveUpstreamEndpoint(p, upstreamModel, isStream)
	return target, headers
}

func ResolveUpstreamEndpoint(p domain.Provider, upstreamModel string, isStream bool) (string, http.Header, error) {
	op := domain.OpChat
	switch p.ProtocolType {
	case domain.ProtocolOpenAIResponses:
		op = domain.OpResponses
	case domain.ProtocolAnthropic:
		op = domain.OpMessages
	case domain.ProtocolGemini:
		op = domain.OpGenerate
		if isStream {
			op = domain.OpStreamGenerate
		}
	}
	return buildOutboundEndpoint(p, upstreamModel, op)
}

func buildOutboundEndpoint(p domain.Provider, upstreamModel string, op domain.OutboundOperation) (string, http.Header, error) {
	target, err := p.OutboundProfile.Endpoint(p.BaseURL, p.ProtocolType, op, upstreamModel)
	if err != nil {
		return "", nil, err
	}
	headers := make(http.Header)
	headers.Set("Content-Type", "application/json")
	for k, v := range p.ExtraHeaders {
		if k != "" {
			headers.Set(k, v)
		}
	}
	switch p.ProtocolType {
	case domain.ProtocolAnthropic:
		if p.APIKey != "" {
			headers.Set("x-api-key", p.APIKey)
		}
		if headers.Get("anthropic-version") == "" {
			headers.Set("anthropic-version", "2023-06-01")
		}
	case domain.ProtocolGemini:
		if p.APIKey != "" {
			headers.Set("x-goog-api-key", p.APIKey)
		}
	default:
		if p.APIKey != "" {
			headers.Set("Authorization", "Bearer "+p.APIKey)
		}
	}
	return target, headers, nil
}

func streamUsagePolicy(policies []domain.StreamUsagePolicy) domain.StreamUsagePolicy {
	if len(policies) > 0 {
		return policies[0]
	}
	return domain.StreamUsageAuto
}

func applyStreamUsage(body map[string]any, stream bool, policy domain.StreamUsagePolicy) {
	if policy == domain.StreamUsageOmit {
		delete(body, "stream_options")
		return
	}
	if !stream {
		return
	}
	options, _ := body["stream_options"].(map[string]any)
	if options == nil {
		options = map[string]any{}
		body["stream_options"] = options
	}
	if _, explicit := options["include_usage"]; !explicit || policy == domain.StreamUsageAlways {
		options["include_usage"] = true
	}
}
