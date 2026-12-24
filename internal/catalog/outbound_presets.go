package catalog

import "github.com/RelayMux/relaymux/internal/domain"

// OutboundPreset describes a provider's protocol and path defaults. Model IDs
// and capabilities are configured independently through the model routes.
type OutboundPreset struct {
	BaseURL  string
	Protocol domain.ProtocolType
	Profile  domain.OutboundProfile
}

var outboundPresets = map[string]OutboundPreset{
	"commandcode": {Protocol: domain.ProtocolOpenAIChat, BaseURL: "https://api.commandcode.ai/provider/v1", Profile: domain.OutboundProfile{
		PathMode: domain.PathPrefix, VersionPrefix: "/provider/v1", SessionIDHeader: "CommandCode-Session-Id",
		SessionIDMode: domain.SessionFingerprint, SessionBodyIsolation: domain.SessionStrip,
	}},
	"openai":       {Protocol: domain.ProtocolOpenAIChat},
	"anthropic":    {Protocol: domain.ProtocolAnthropic},
	"gemini":       {Protocol: domain.ProtocolGemini},
	"deepseek":     {Protocol: domain.ProtocolOpenAIChat},
	"moonshot":     {Protocol: domain.ProtocolOpenAIChat},
	"siliconflow":  {Protocol: domain.ProtocolOpenAIChat},
	"openrouter":   openAIPathPreset("/api/v1"),
	"dashscope":    openAIPathPreset("/compatible-mode/v1"),
	"volcengine":   openAIPathPreset("/api/v3"),
	"qianfan":      openAIPathPreset("/v2"),
	"zhipu":        openAIPathPreset("/api/paas/v4"),
	"deepinfra":    openAIPathPreset("/v1/openai"),
	"groq":         openAIPathPreset("/openai/v1"),
	"azure-openai": openAIPathPreset("/openai/v1"),
	"vllm": {Protocol: domain.ProtocolOpenAIChat, Profile: domain.OutboundProfile{
		StreamIncludeUsagePolicy: domain.StreamUsageOmit,
	}},
}

func openAIPathPreset(prefix string) OutboundPreset {
	return OutboundPreset{Protocol: domain.ProtocolOpenAIChat, Profile: domain.OutboundProfile{
		PathMode: domain.PathPrefix, VersionPrefix: prefix,
	}}
}

func LookupOutboundPreset(name string) (OutboundPreset, bool) {
	preset, ok := outboundPresets[name]
	return preset, ok
}
