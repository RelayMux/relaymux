import type { MessageKey } from "@/i18n/en";

export type ClientTemplateId =
  | "claude-code"
  | "codex-cli"
  | "cursor"
  | "cherry-studio"
  | "openai-sdk"
  | "anthropic-sdk";

export interface ClientTemplate {
  id: ClientTemplateId;
  labelKey: MessageKey;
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

  return [
    { id: "claude-code", labelKey: "docs.clientClaudeCode", code: claudeCode },
    { id: "codex-cli", labelKey: "docs.clientCodexCli", code: codexCli },
    { id: "cursor", labelKey: "docs.clientCursor", code: cursor },
    { id: "cherry-studio", labelKey: "docs.clientCherryStudio", code: cherryStudio },
    { id: "openai-sdk", labelKey: "docs.clientOpenaiSdk", code: openaiSdk },
    { id: "anthropic-sdk", labelKey: "docs.clientAnthropicSdk", code: anthropicSdk },
  ];
}
