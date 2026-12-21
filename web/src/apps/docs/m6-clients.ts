import type { MessageKey } from "@/i18n/en";
import type { StorefrontKey } from "@/i18n/storefront";

export const CLIENT_TEMPLATE_LABELS = {
  "claude-code": "docs.clientClaudeCode",
  "codex-cli": "docs.clientCodexCli",
  cursor: "docs.clientCursor",
  "cherry-studio": "docs.clientCherryStudio",
  "openai-sdk": "docs.clientOpenaiSdk",
  "anthropic-sdk": "docs.clientAnthropicSdk",
  "gemini-sdk": "sfGeminiSdk",
  cline: "sfCline",
  opencode: "sfOpenCode",
  mcp: "sfMcpTemplate",
} as const satisfies Record<string, MessageKey | StorefrontKey>;

export type ClientTemplateId = keyof typeof CLIENT_TEMPLATE_LABELS;
type ClientLabelKey = (typeof CLIENT_TEMPLATE_LABELS)[ClientTemplateId];

export function clientTemplateLabel(key: ClientLabelKey, t: (key: MessageKey) => string, ts: (key: StorefrontKey) => string) {
  return key.startsWith("docs.") ? t(key as MessageKey) : ts(key as StorefrontKey);
}

export interface ClientTemplate {
  id: ClientTemplateId;
  labelKey: ClientLabelKey;
  code: string;
}

function normalizeBases(baseUrl: string): { openAiBase: string; rootBase: string } {
  const trimmed = baseUrl.trim().replace(/\/+$/, "") || "https://api.relaymux.com/v1";
  const openAiBase = trimmed.endsWith("/v1") ? trimmed : `${trimmed}/v1`;
  const rootBase = trimmed.replace(/\/v1$/, "") || "https://api.relaymux.com";
  return { openAiBase, rootBase };
}

export function buildClientTemplates(
  baseUrl: string,
  brandName: string,
  modelId: string,
  discoveryOrigin?: string,
): ClientTemplate[] {
  const { openAiBase, rootBase } = normalizeBases(baseUrl);
  const key = "sk-rm-YOUR_API_KEY";
  const model = modelId.trim() || "YOUR_MODEL_ID";
  const brand = brandName.trim() || "RelayMux";

  const claudeCode = `# Claude Code — Anthropic-compatible endpoint
export ANTHROPIC_BASE_URL="${rootBase}"
export ANTHROPIC_AUTH_TOKEN="${key}"
export ANTHROPIC_MODEL="${model}"
claude`;

  const codexCli = `# Codex CLI — OpenAI-compatible provider
export RELAYMUX_API_KEY="${key}"

cat >> ~/.codex/config.toml <<'EOF'
model = "${model}"
model_provider = "relaymux"

[model_providers.relaymux]
name = "${brand}"
base_url = "${openAiBase}"
env_key = "RELAYMUX_API_KEY"
wire_api = "responses"
EOF

codex`;

  const cursor = `# Cursor — Settings → Models
API Key: ${key}
Override OpenAI Base URL: ${openAiBase}
Model Name: ${model}`;

  const cherryStudio = `# Cherry Studio — Settings → Model Providers → Add Provider
Provider Type: OpenAI Compatible
API Host: ${openAiBase}
API Key: ${key}
Model ID: ${model}`;

  const openaiSdk = `# pip install openai
from openai import OpenAI

client = OpenAI(
    base_url="${openAiBase}",
    api_key="${key}",
)
response = client.chat.completions.create(
    model="${model}",
    messages=[{"role": "user", "content": "Hello"}],
)
print(response.choices[0].message.content)`;

  const anthropicSdk = `# pip install anthropic
from anthropic import Anthropic

client = Anthropic(
    base_url="${rootBase}",
    api_key="${key}",
)
message = client.messages.create(
    model="${model}",
    max_tokens=256,
    messages=[{"role": "user", "content": "Hello"}],
)
print(message.content[0].text)`;

  const geminiSdk = `# pip install google-genai
from google import genai
from google.genai import types

client = genai.Client(
    api_key=${JSON.stringify(key)},
    http_options=types.HttpOptions(base_url=${JSON.stringify(rootBase)}, api_version="v1beta"),
)
response = client.models.generate_content(model=${JSON.stringify(model)}, contents="Hello")
print(response.text)`;

  const cline = `# Cline — Settings → OpenAI Compatible
Base URL: ${openAiBase}
API Key: ${key}
Model ID: ${model}`;

  const opencode = JSON.stringify({
    model: "relaymux/gateway-model",
    providers: {
      relaymux: {
        name: brand,
        env: ["RELAYMUX_API_KEY"],
        package: "@opencode/ai/providers/openai-compatible",
        settings: { baseURL: openAiBase },
        models: { "gateway-model": { name: model, modelID: model } },
      },
    },
  }, null, 2);

  const mcp = JSON.stringify({
    mcpServers: { relaymux: { type: "http", url: `${discoveryOrigin || rootBase}/mcp` } },
  }, null, 2);

  const code: Record<ClientTemplateId, string> = {
    "claude-code": claudeCode, "codex-cli": codexCli, cursor, "cherry-studio": cherryStudio,
    "openai-sdk": openaiSdk, "anthropic-sdk": anthropicSdk, "gemini-sdk": geminiSdk, cline, opencode, mcp,
  };
  return (Object.keys(CLIENT_TEMPLATE_LABELS) as ClientTemplateId[])
    .map((id) => ({ id, labelKey: CLIENT_TEMPLATE_LABELS[id], code: code[id] }));
}
