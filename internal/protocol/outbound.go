package protocol

import (
	"encoding/json"
	"fmt"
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
	switch ReplyProtocol(p) {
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
	if p.OutboundProfile.CloudProvider == domain.CloudVertex || bedrockBinary(p) {
		op = domain.OpGenerate
		if isStream {
			op = domain.OpStreamGenerate
		}
	}
	return buildOutboundEndpoint(p, upstreamModel, op)
}

func ReplyProtocol(p domain.Provider) domain.ProtocolType {
	profile := p.OutboundProfile
	switch profile.CloudProvider {
	case domain.CloudAWS:
		switch profile.BedrockAPI() {
		case "converse":
			return protocolBedrockConverse
		case "invoke":
			return domain.ProtocolAnthropic
		}
	case domain.CloudVertex:
		if profile.Vertex != nil && profile.Vertex.Publisher != "" {
			if profile.Vertex.Publisher == "anthropic" {
				return domain.ProtocolAnthropic
			}
			return domain.ProtocolGemini
		}
		if p.ProtocolType != domain.ProtocolAnthropic {
			return domain.ProtocolGemini
		}
	}
	return p.ProtocolType
}

func PrepareInferenceUpstream(p domain.Provider, request CanonicalRequest, raw []byte, model string, session OutboundSession) ([]byte, string, http.Header, error) {
	if p.OutboundProfile.CloudProvider == domain.CloudAzure && p.ProtocolType != domain.ProtocolOpenAIChat && p.ProtocolType != domain.ProtocolOpenAIResponses {
		return nil, "", nil, domain.ErrUnsupportedProtocol
	}
	target, headers, err := ResolveUpstreamEndpoint(p, model, request.Stream)
	if err != nil {
		return nil, "", nil, err
	}
	if p.OutboundProfile.SessionHeaderEnabled() {
		name := p.OutboundProfile.SessionIDHeader
		headers.Del(name)
		if session.ID != "" {
			headers.Set(name, session.ID)
		}
	}
	request.session = session
	proto := ReplyProtocol(p)
	if proto == protocolBedrockConverse {
		body, err := encodeBedrockConverse(request)
		return body, target, headers, err
	}
	model = p.OutboundProfile.DeploymentModel(model)
	policy := p.OutboundProfile.StreamIncludeUsagePolicy
	dialect := p.OutboundProfile.ReasoningDialect
	var body []byte
	if proto == request.SourceProtocol {
		body, err = prepareSameProtocolBody(proto, raw, model, request.Stream, policy, session, request.ForceDisableReasoning, dialect)
	} else {
		body, err = encodeRequestWithDialect(proto, request, model, policy, dialect)
	}
	if err == nil && p.OutboundProfile.CloudProvider != "" {
		body, err = prepareCloudBody(p, proto, body)
	}
	return body, target, headers, err
}

func prepareCloudBody(p domain.Provider, proto domain.ProtocolType, body []byte) ([]byte, error) {
	switch p.OutboundProfile.CloudProvider {
	case domain.CloudAzure:
		// Deployment-scoped Chat/Embeddings carry the deployment in the URL.
		// Responses uses its model field on the dated API as well.
		if p.OutboundProfile.AzureDeploymentMode() && proto != domain.ProtocolOpenAIResponses {
			return rewriteCloudJSON(body, func(m map[string]any) { delete(m, "model") })
		}
	case domain.CloudVertex:
		if proto == domain.ProtocolAnthropic {
			return rewriteCloudJSON(body, func(m map[string]any) {
				delete(m, "model")
				m["anthropic_version"] = "vertex-2023-10-16"
			})
		}
		return rewriteCloudJSON(body, func(m map[string]any) {
			delete(m, "model")
			delete(m, "stream")
		})
	case domain.CloudAWS:
		if p.OutboundProfile.BedrockAPI() == "invoke" {
			return rewriteCloudJSON(body, func(m map[string]any) {
				delete(m, "model")
				delete(m, "stream")
				m["anthropic_version"] = "bedrock-2023-05-31"
			})
		}
	}
	return body, nil
}

func rewriteCloudJSON(body []byte, edit func(map[string]any)) ([]byte, error) {
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil || m == nil {
		return nil, fmt.Errorf("%w: invalid cloud request body", domain.ErrInvalidConfig)
	}
	edit(m)
	return json.Marshal(m)
}

func buildOutboundEndpoint(p domain.Provider, upstreamModel string, op domain.OutboundOperation) (string, http.Header, error) {
	target, err := p.OutboundProfile.Endpoint(p.BaseURL, p.ProtocolType, op, upstreamModel)
	if err != nil {
		return "", nil, err
	}
	headers := make(http.Header)
	headers.Set("Content-Type", "application/json")
	if p.OutboundProfile.CloudProvider != "" {
		if bedrockBinary(p) && op == domain.OpStreamGenerate {
			headers.Set("Accept", "application/vnd.amazon.eventstream")
			if p.OutboundProfile.BedrockAPI() == "invoke" {
				headers.Set("X-Amzn-Bedrock-Accept", "application/json")
			}
		} else if p.OutboundProfile.CloudProvider == domain.CloudAWS && p.OutboundProfile.BedrockAPI() == "invoke" {
			headers.Set("Accept", "application/json")
		}
		if p.OutboundProfile.CloudProvider == domain.CloudAWS && p.ProtocolType == domain.ProtocolAnthropic && !bedrockBinary(p) {
			headers.Set("anthropic-version", "2023-06-01")
		}
		return target, headers, nil
	}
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
