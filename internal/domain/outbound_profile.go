package domain

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

type OutboundPathMode string
type StreamUsagePolicy string
type ReasoningDialect string
type OutboundOperation string
type CloudProvider string
type ProviderAuthMode string

const (
	PathAuto     OutboundPathMode = "auto"
	PathLegacy   OutboundPathMode = "legacy"
	PathPrefix   OutboundPathMode = "prefix"
	PathFromBase OutboundPathMode = "base_path"

	StreamUsageAuto   StreamUsagePolicy = "auto"
	StreamUsageAlways StreamUsagePolicy = "always"
	StreamUsageOmit   StreamUsagePolicy = "omit"

	ReasoningDialectAuto           ReasoningDialect = ""
	ReasoningDialectThinkingObject ReasoningDialect = "thinking_object"
	ReasoningDialectEnableThinking ReasoningDialect = "enable_thinking"
	ReasoningDialectChatTemplate   ReasoningDialect = "chat_template"
	ReasoningDialectOmit           ReasoningDialect = "omit"

	OpChat           OutboundOperation = "chat_completions"
	OpResponses      OutboundOperation = "responses"
	OpMessages       OutboundOperation = "messages"
	OpGenerate       OutboundOperation = "generate_content"
	OpStreamGenerate OutboundOperation = "stream_generate_content"
	OpEmbeddings     OutboundOperation = "embeddings"
	OpEmbedContent   OutboundOperation = "embed_content"
	OpBatchEmbed     OutboundOperation = "batch_embed_contents"
	OpModels         OutboundOperation = "models"
	OpImageGenerate  OutboundOperation = "image_generations"
	OpImageEdit      OutboundOperation = "image_edits"
	OpSpeech         OutboundOperation = "audio_speech"
	OpTranscribe     OutboundOperation = "audio_transcriptions"
	OpTranslate      OutboundOperation = "audio_translations"
	OpVideos         OutboundOperation = "videos"
	OpRerank         OutboundOperation = "rerank"
	OpVertexPredict  OutboundOperation = "vertex_predict"

	CloudAzure  CloudProvider = "azure"
	CloudAWS    CloudProvider = "aws"
	CloudVertex CloudProvider = "vertex"

	AuthAPIKey         ProviderAuthMode = "api_key"
	AuthBearer         ProviderAuthMode = "bearer"
	AuthEntra          ProviderAuthMode = "entra"
	AuthSigV4          ProviderAuthMode = "sigv4"
	AuthServiceAccount ProviderAuthMode = "service_account"
)

type AzureOutbound struct {
	API        string `json:"api,omitempty"`
	Deployment string `json:"deployment,omitempty"`
	APIVersion string `json:"api_version,omitempty"`
}

type AWSOutbound struct {
	Region      string `json:"region,omitempty"`
	API         string `json:"api,omitempty"`
	SigningPath string `json:"signing_path,omitempty"`
}

type VertexOutbound struct {
	Project   string `json:"project,omitempty"`
	Location  string `json:"location,omitempty"`
	Publisher string `json:"publisher,omitempty"`
	Scope     string `json:"scope,omitempty"`
}

// OutboundProfile contains routing metadata only. Authentication material lives separately.
type OutboundProfile struct {
	SessionIDHeader          string                       `json:"session_id_header,omitempty"`
	SessionIDMode            string                       `json:"session_id_mode,omitempty"`
	SessionBodyIsolation     string                       `json:"session_body_isolation,omitempty"`
	RerankFormat             RerankFormat                 `json:"rerank_format,omitempty"`
	PathMode                 OutboundPathMode             `json:"path_mode,omitempty"`
	VersionPrefix            string                       `json:"version_prefix,omitempty"`
	OperationPaths           map[OutboundOperation]string `json:"operation_paths,omitempty"`
	StreamIncludeUsagePolicy StreamUsagePolicy            `json:"stream_include_usage_policy,omitempty"`
	ReasoningDialect         ReasoningDialect             `json:"reasoning_dialect,omitempty"`
	CloudProvider            CloudProvider                `json:"cloud_provider,omitempty"`
	AuthMode                 ProviderAuthMode             `json:"auth_mode,omitempty"`
	Azure                    *AzureOutbound               `json:"azure,omitempty"`
	AWS                      *AWSOutbound                 `json:"aws,omitempty"`
	Vertex                   *VertexOutbound              `json:"vertex,omitempty"`
}

var operationPaths = map[OutboundOperation]string{
	OpChat: "/chat/completions", OpResponses: "/responses", OpMessages: "/messages", OpModels: "/models",
	OpGenerate: "/models/{model}:generateContent", OpStreamGenerate: "/models/{model}:streamGenerateContent",
	OpEmbeddings: "/embeddings", OpEmbedContent: "/models/{model}:embedContent", OpBatchEmbed: "/models/{model}:batchEmbedContents",
	OpImageGenerate: "/images/generations", OpImageEdit: "/images/edits",
	OpSpeech: "/audio/speech", OpTranscribe: "/audio/transcriptions", OpTranslate: "/audio/translations",
	OpVideos: "/videos", OpRerank: "/rerank",
}

var (
	sessionHeaderName = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	outboundPath      = regexp.MustCompile(`^(/[A-Za-z0-9_.~:-]+)+$`)
	outboundLabel     = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
	// Longest first when a base ends in both a simple and a composite prefix.
	knownOutboundPrefixes = []string{"/compatible-mode/v1", "/provider/v1", "/api/paas/v4", "/v1/openai", "/openai/v1", "/api/v3", "/api/v1", "/v1beta", "/v2", "/v1"}
)

func validOutboundPath(path string) bool {
	if len(path) > 256 || !outboundPath.MatchString(path) {
		return false
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

const (
	SessionOff         = "off"
	SessionForward     = "forward"
	SessionFingerprint = "auto_fingerprint"
	SessionRandom      = "auto_random"
	SessionPreserve    = "preserve"
	SessionRewrite     = "rewrite"
	SessionStrip       = "strip"
)

func (p OutboundProfile) SessionHeaderEnabled() bool {
	return p.CloudProvider == "" && p.SessionIDMode != "" && p.SessionIDMode != SessionOff
}

func (p OutboundProfile) validateSession() error {
	if h := p.SessionIDHeader; h != "" {
		if !sessionHeaderName.MatchString(h) {
			return fmt.Errorf("%w: invalid session header name", ErrInvalidConfig)
		}
		switch strings.ToLower(h) {
		case "authorization", "proxy-authorization", "host", "content-type", "content-length", "transfer-encoding", "connection", "cookie", "x-api-key", "x-goog-api-key", "anthropic-version":
			return fmt.Errorf("%w: reserved session header name", ErrInvalidConfig)
		}
	}
	switch p.SessionIDMode {
	case "", SessionOff:
	case SessionForward, SessionFingerprint, SessionRandom:
		if p.SessionIDHeader == "" {
			return fmt.Errorf("%w: session header name required", ErrInvalidConfig)
		}
	default:
		return fmt.Errorf("%w: invalid session ID mode", ErrInvalidConfig)
	}
	switch p.SessionBodyIsolation {
	case "", SessionPreserve, SessionRewrite, SessionStrip:
		return nil
	default:
		return fmt.Errorf("%w: invalid session body isolation", ErrInvalidConfig)
	}
}

func (p OutboundProfile) Validate() error {
	if err := p.validateSession(); err != nil {
		return err
	}
	switch p.RerankFormat {
	case "", RerankCohere, RerankDashScope:
	default:
		return fmt.Errorf("%w: invalid rerank format", ErrInvalidConfig)
	}
	switch p.PathMode {
	case "", PathAuto, PathLegacy, PathPrefix, PathFromBase:
	default:
		return fmt.Errorf("%w: invalid outbound path_mode", ErrInvalidConfig)
	}
	if (p.VersionPrefix != "" && (!validOutboundPath(p.VersionPrefix) || p.PathMode == PathLegacy || p.PathMode == PathFromBase)) ||
		(p.PathMode == PathPrefix && p.VersionPrefix == "") {
		return fmt.Errorf("%w: invalid outbound version_prefix", ErrInvalidConfig)
	}
	for op, path := range p.OperationPaths {
		standard, ok := operationPaths[op]
		if !ok || !validOutboundPath(strings.ReplaceAll(path, "{model}", "model")) ||
			strings.Count(path, "{model}") > 1 || (op == OpModels && strings.Contains(path, "{model}")) ||
			(strings.Contains(standard, "{model}") && !strings.Contains(path, "{model}")) {
			return fmt.Errorf("%w: invalid outbound operation path", ErrInvalidConfig)
		}
	}
	switch p.StreamIncludeUsagePolicy {
	case "", StreamUsageAuto, StreamUsageAlways, StreamUsageOmit:
	default:
		return fmt.Errorf("%w: invalid stream_include_usage_policy", ErrInvalidConfig)
	}
	switch p.ReasoningDialect {
	case ReasoningDialectAuto, ReasoningDialectThinkingObject, ReasoningDialectEnableThinking, ReasoningDialectChatTemplate, ReasoningDialectOmit:
	default:
		return fmt.Errorf("%w: invalid reasoning_dialect", ErrInvalidConfig)
	}
	return p.validateCloud()
}

func (p OutboundProfile) validateCloud() error {
	allowed := false
	switch p.CloudProvider {
	case "":
		allowed = p.AuthMode == ""
	case CloudAzure:
		allowed = p.AuthMode == AuthAPIKey || p.AuthMode == AuthBearer || p.AuthMode == AuthEntra
	case CloudAWS:
		allowed = p.AuthMode == AuthAPIKey || p.AuthMode == AuthSigV4
	case CloudVertex:
		allowed = p.AuthMode == AuthAPIKey || p.AuthMode == AuthServiceAccount
	}
	if !allowed || (p.Azure != nil && p.CloudProvider != CloudAzure) ||
		(p.AWS != nil && p.CloudProvider != CloudAWS) || (p.Vertex != nil && p.CloudProvider != CloudVertex) {
		return fmt.Errorf("%w: invalid outbound cloud_provider or auth_mode", ErrInvalidConfig)
	}
	var labels []string
	if p.Azure != nil {
		labels = []string{p.Azure.Deployment, p.Azure.APIVersion}
		if p.Azure.API != "" && p.Azure.API != "v1" && p.Azure.API != "deployment" {
			return fmt.Errorf("%w: invalid Azure API mode", ErrInvalidConfig)
		}
	}
	if p.AWS != nil {
		labels = []string{p.AWS.Region, p.AWS.API}
		switch p.AWS.API {
		case "", "converse", "invoke", "invoke_model", "mantle", "runtime_openai":
		default:
			return fmt.Errorf("%w: invalid Bedrock API mode", ErrInvalidConfig)
		}
		if p.AWS.SigningPath != "" && p.AWS.SigningPath != "standard" && p.AWS.SigningPath != "double" {
			return fmt.Errorf("%w: invalid AWS signing path mode", ErrInvalidConfig)
		}
	}
	if p.Vertex != nil {
		labels = []string{p.Vertex.Project, p.Vertex.Location, p.Vertex.Publisher}
	}
	for _, label := range labels {
		if label != "" && (!outboundLabel.MatchString(label) || label == "." || label == "..") {
			return fmt.Errorf("%w: invalid outbound cloud routing parameter", ErrInvalidConfig)
		}
	}
	return nil
}

// Endpoint resolves a path relative to the provider API base, keeping the origin fixed.
func (p OutboundProfile) Endpoint(base string, proto ProtocolType, op OutboundOperation, model string) (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("%w: invalid outbound base URL", ErrInvalidConfig)
	}
	if p.CloudProvider != "" {
		return p.cloudEndpoint(u, proto, op, model)
	}
	path := strings.TrimRight(u.EscapedPath(), "/")
	if p.VersionPrefix != "" {
		prefix := p.VersionPrefix
		if !strings.HasSuffix(path, prefix) {
			prefix = matchingOutboundPrefix(path)
		}
		path = strings.TrimSuffix(path, prefix) + p.VersionPrefix
	} else if prefix := p.resolvePrefix(path, proto); prefix != "" && !strings.HasSuffix(path, prefix) {
		path += prefix
	}
	suffix, ok := operationPaths[op]
	if !ok {
		return "", fmt.Errorf("%w: unknown outbound operation", ErrInvalidConfig)
	}
	if override := p.OperationPaths[op]; override != "" {
		suffix = override
	}
	if strings.Contains(suffix, "{model}") {
		if proto == ProtocolGemini {
			model = strings.TrimPrefix(model, "models/")
		}
		if model == "" || model == "." || model == ".." || strings.ContainsAny(model, "\\?#\r\n") {
			return "", fmt.Errorf("%w: invalid outbound model", ErrInvalidConfig)
		}
		suffix = strings.ReplaceAll(suffix, "{model}", url.PathEscape(model))
	}
	u.RawPath = path + suffix
	u.Path, err = url.PathUnescape(u.RawPath)
	if err != nil {
		return "", fmt.Errorf("%w: invalid outbound path", ErrInvalidConfig)
	}
	if op == OpStreamGenerate {
		query := u.Query()
		query.Set("alt", "sse")
		u.RawQuery = query.Encode()
	}
	return u.String(), nil
}

func (p OutboundProfile) resolvePrefix(path string, proto ProtocolType) string {
	if p.PathMode == PathFromBase {
		return ""
	}
	if p.PathMode != PathLegacy && matchingOutboundPrefix(path) != "" {
		return ""
	}
	if proto == ProtocolGemini {
		return "/v1beta"
	}
	return "/v1"
}

func matchingOutboundPrefix(path string) string {
	for _, prefix := range knownOutboundPrefixes {
		if strings.HasSuffix(path, prefix) {
			return prefix
		}
	}
	return ""
}
