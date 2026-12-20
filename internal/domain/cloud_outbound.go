package domain

import (
	"fmt"
	"net/url"
	"strings"
)

func (p OutboundProfile) BedrockAPI() string {
	if p.AWS == nil || p.AWS.API == "" {
		return "converse"
	}
	if p.AWS.API == "invoke_model" {
		return "invoke"
	}
	return p.AWS.API
}

func (p OutboundProfile) AzureDeploymentMode() bool {
	if p.Azure == nil {
		return false
	}
	return p.Azure.API == "deployment" || (p.Azure.API == "" && p.Azure.Deployment != "")
}

func (p OutboundProfile) DeploymentModel(routeModel string) string {
	if p.Azure != nil && p.Azure.Deployment != "" {
		return p.Azure.Deployment
	}
	return routeModel
}

func (p OutboundProfile) cloudEndpoint(u *url.URL, proto ProtocolType, op OutboundOperation, model string) (string, error) {
	if u.RawQuery != "" {
		return "", fmt.Errorf("%w: cloud base URL may not include a query", ErrInvalidConfig)
	}
	var path string
	query := u.Query()
	var err error
	switch p.CloudProvider {
	case CloudAzure:
		path, err = p.azurePath(u.EscapedPath(), op, model, query)
	case CloudAWS:
		path, err = p.bedrockPath(u.EscapedPath(), op, model)
	case CloudVertex:
		path, err = p.vertexPath(u.EscapedPath(), proto, op, model, query)
	}
	if err != nil {
		return "", err
	}
	u.Path, err = url.PathUnescape(path)
	if err != nil {
		return "", fmt.Errorf("%w: invalid cloud path", ErrInvalidConfig)
	}
	u.RawPath, u.RawQuery = path, query.Encode()
	return u.String(), nil
}

func (p OutboundProfile) azurePath(base string, op OutboundOperation, model string, query url.Values) (string, error) {
	suffix, ok := operationPaths[op]
	if !ok || strings.Contains(suffix, "{model}") {
		return "", ErrUnsupportedProtocol
	}
	if v := p.OperationPaths[op]; v != "" {
		suffix = v
	}
	base = strings.TrimRight(base, "/")
	if n := strings.Index(base, "/openai/deployments/"); n >= 0 {
		base = base[:n]
	}
	base = strings.TrimSuffix(strings.TrimSuffix(base, "/openai/v1"), "/openai")
	if p.Azure != nil && p.Azure.APIVersion != "" {
		query.Set("api-version", p.Azure.APIVersion)
	}
	if !p.AzureDeploymentMode() {
		return base + "/openai/v1" + suffix, nil
	}
	if query.Get("api-version") == "" {
		return "", fmt.Errorf("%w: Azure deployment routes require api_version", ErrInvalidConfig)
	}
	if op == OpModels || op == OpResponses {
		return base + "/openai" + suffix, nil
	}
	deployment := p.DeploymentModel(model)
	if !outboundLabel.MatchString(deployment) || deployment == "." || deployment == ".." {
		return "", fmt.Errorf("%w: invalid Azure deployment", ErrInvalidConfig)
	}
	return base + "/openai/deployments/" + deployment + suffix, nil
}

func (p OutboundProfile) bedrockPath(base string, op OutboundOperation, model string) (string, error) {
	base = strings.TrimRight(base, "/")
	api := p.BedrockAPI()
	if api == "mantle" || api == "runtime_openai" {
		prefix := "/v1"
		if api == "runtime_openai" || p.VersionPrefix == "/openai/v1" || strings.HasSuffix(base, "/openai/v1") {
			prefix = "/openai/v1"
		}
		for _, known := range []string{"/anthropic/v1", "/openai/v1", "/anthropic", "/v1"} {
			if strings.HasSuffix(base, known) {
				base = strings.TrimSuffix(base, known)
				break
			}
		}
		switch op {
		case OpMessages:
			return base + "/anthropic/v1/messages", nil
		case OpChat, OpResponses, OpModels, OpEmbeddings:
			return base + prefix + operationPaths[op], nil
		default:
			return "", ErrUnsupportedProtocol
		}
	}
	if op == OpModels {
		return "", ErrUnsupportedProtocol
	}
	if !validBedrockModel(model) {
		return "", fmt.Errorf("%w: invalid Bedrock model identifier", ErrInvalidConfig)
	}
	var action string
	switch api {
	case "invoke":
		action = "invoke"
		if op == OpStreamGenerate {
			action = "invoke-with-response-stream"
		}
	case "converse":
		action = "converse"
		if op == OpStreamGenerate {
			action = "converse-stream"
		}
	}
	if op == OpModels || op == OpEmbeddings || op == OpEmbedContent || op == OpBatchEmbed {
		return "", ErrUnsupportedProtocol
	}
	// The wire path keeps a model ARN in one URI segment, including its colon and slash.
	segment := strings.ReplaceAll(url.PathEscape(model), ":", "%3A")
	return base + "/model/" + segment + "/" + action, nil
}

func validBedrockModel(model string) bool {
	if len(model) == 0 || len(model) > 2048 {
		return false
	}
	for _, part := range strings.Split(model, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	for _, c := range model {
		if !strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_.:-/", c) {
			return false
		}
	}
	return true
}

func (p OutboundProfile) vertexPath(base string, proto ProtocolType, op OutboundOperation, model string, query url.Values) (string, error) {
	cfg := p.Vertex
	if cfg == nil {
		return "", fmt.Errorf("%w: missing Vertex routing parameters", ErrInvalidConfig)
	}
	publisher := cfg.Publisher
	if publisher == "" {
		publisher = "google"
		if proto == ProtocolAnthropic {
			publisher = "anthropic"
		}
	}
	base = strings.TrimRight(base, "/")
	if n := strings.Index(base, "/v1/"); n >= 0 {
		base = base[:n]
	}
	base = strings.TrimSuffix(base, "/v1") + "/v1"
	if op == OpModels {
		if p.AuthMode == AuthAPIKey {
			return "", ErrUnsupportedProtocol
		}
		return base + "/publishers/" + publisher + "/models", nil
	}
	if cfg.Project != "" {
		location := cfg.Location
		if location == "" {
			location = "global"
		}
		base += "/projects/" + cfg.Project + "/locations/" + location
	} else if p.AuthMode != AuthAPIKey || publisher != "google" {
		return "", fmt.Errorf("%w: Vertex project is required for this route", ErrInvalidConfig)
	}
	base += "/publishers/" + publisher + "/models"
	model = strings.TrimPrefix(model, "models/")
	if !validBedrockModel(model) || strings.ContainsRune(model, '/') || strings.ContainsRune(model, ':') {
		// Claude version suffixes use @ and remain part of the model segment.
		name, version, ok := strings.Cut(model, "@")
		if !ok || !outboundLabel.MatchString(name) || !outboundLabel.MatchString(version) || name == "." || name == ".." {
			return "", fmt.Errorf("%w: invalid Vertex model identifier", ErrInvalidConfig)
		}
	}
	base += "/" + url.PathEscape(model)
	switch op {
	case OpVertexPredict, OpEmbedContent, OpBatchEmbed, OpEmbeddings:
		if publisher == "google" {
			return base + ":predict", nil
		}
	case OpChat, OpResponses, OpMessages, OpGenerate, OpStreamGenerate:
		if publisher == "anthropic" {
			if op == OpStreamGenerate {
				return base + ":streamRawPredict", nil
			}
			return base + ":rawPredict", nil
		}
		if publisher == "google" {
			if op == OpStreamGenerate {
				query.Set("alt", "sse")
				return base + ":streamGenerateContent", nil
			}
			return base + ":generateContent", nil
		}
	}
	return "", ErrUnsupportedProtocol
}
