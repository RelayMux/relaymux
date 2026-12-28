import type { AdminCatalogKey } from "./i18n/en-catalog";
import type { ProviderOutboundProfile } from "./types";

interface ProviderPreset {
  id: string;
  label: string;
  allowedProtocols?: readonly string[];
  baseUrl?: string;
  profile: ProviderOutboundProfile;
}

const withPrefix = (version_prefix: string): ProviderOutboundProfile => ({
  path_mode: "prefix",
  version_prefix,
});

export const PROVIDER_PRESETS: ProviderPreset[] = [
  { id: "openai", label: "OpenAI · /v1", baseUrl: "https://api.openai.com", profile: withPrefix("/v1") },
  {
    id: "commandcode",
    label: "Command Code",
    baseUrl: "https://api.commandcode.ai/provider/v1",
    profile: {
      ...withPrefix("/provider/v1"),
      session_id_header: "CommandCode-Session-Id",
      session_id_mode: "auto_fingerprint",
      session_body_isolation: "strip",
    },
  },
  { id: "ark", label: "Volcengine Ark · /api/v3", baseUrl: "https://ark.cn-beijing.volces.com", profile: { ...withPrefix("/api/v3"), reasoning_dialect: "thinking_object" } },
  { id: "qianfan", label: "Baidu Qianfan · /v2", baseUrl: "https://qianfan.baidubce.com", profile: withPrefix("/v2") },
  { id: "zhipu", label: "Zhipu · /api/paas/v4", baseUrl: "https://open.bigmodel.cn", profile: { ...withPrefix("/api/paas/v4"), reasoning_dialect: "thinking_object" } },
  { id: "deepinfra", label: "DeepInfra · /v1/openai", baseUrl: "https://api.deepinfra.com", profile: withPrefix("/v1/openai") },
  { id: "dashscope", label: "Alibaba Model Studio · /compatible-mode/v1", baseUrl: "https://dashscope.aliyuncs.com", profile: { ...withPrefix("/compatible-mode/v1"), reasoning_dialect: "enable_thinking" } },
  { id: "openrouter", label: "OpenRouter · /api/v1", baseUrl: "https://openrouter.ai", profile: withPrefix("/api/v1") },
  { id: "groq", label: "Groq · /openai/v1", baseUrl: "https://api.groq.com", profile: withPrefix("/openai/v1") },
  { id: "azure-v1", label: "Azure OpenAI · /openai/v1", allowedProtocols: ["openai_chat", "openai_responses"], profile: { cloud_provider: "azure", auth_mode: "api_key", azure: { api: "v1" } } },
  { id: "azure-deployment", label: "Azure OpenAI · Deployment", allowedProtocols: ["openai_chat", "openai_responses"], profile: { cloud_provider: "azure", auth_mode: "api_key", azure: { api: "deployment" } } },
  { id: "bedrock", label: "AWS Bedrock", allowedProtocols: ["anthropic"], profile: { cloud_provider: "aws", auth_mode: "sigv4", aws: { api: "converse" } } },
  { id: "vertex", label: "Google Vertex AI", allowedProtocols: ["gemini"], profile: { cloud_provider: "vertex", auth_mode: "service_account", vertex: { location: "global", publisher: "google" } } },
  { id: "self-hosted", label: "vLLM / Ollama / SGLang", profile: { ...withPrefix("/v1"), stream_include_usage_policy: "omit", reasoning_dialect: "chat_template" } },
];

export function resolvePresetProtocol(
  preset: ProviderPreset,
  currentProto: string,
  { editing, protocolTouched }: { editing: boolean; protocolTouched: boolean },
): string {
  const allowed = preset.allowedProtocols;
  if (allowed?.length) return allowed.includes(currentProto) ? currentProto : allowed[0];
  return editing || protocolTouched ? currentProto : "openai_chat";
}

export const PATH_OPTIONS = [
  { value: "auto", key: "catalogPathAuto" },
  { value: "legacy", key: "catalogPathLegacy" },
  { value: "prefix", key: "catalogPathPrefix" },
  { value: "base_path", key: "catalogPathFromBase" },
] as const satisfies ReadonlyArray<{ value: ProviderOutboundProfile["path_mode"]; key: AdminCatalogKey }>;

export function readJsonObject(value: string): Record<string, unknown> {
  const parsed: unknown = JSON.parse(value);
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
    throw new Error("invalid_object");
  }
  return parsed as Record<string, unknown>;
}
