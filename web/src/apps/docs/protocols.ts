import type { MessageKey } from "@/i18n/en";
import type { CatalogRow } from "./catalog";
import { API_EXAMPLES, buildOperationSnippets, pyLiteral } from "@/components/ui/model-request-examples";

export type ProtocolId =
  | "openai-chat"
  | "openai-responses"
  | "anthropic"
  | "gemini"
  | "multimodal";

export interface ProtocolSnippets {
  curl: string;
  python: string;
  typescript: string;
}

export const PROTOCOL_TABS: Array<{ id: ProtocolId; labelKey: MessageKey }> = [
  { id: "openai-chat", labelKey: "docs.protocolOpenaiChat" },
  { id: "openai-responses", labelKey: "docs.protocolOpenaiResponses" },
  { id: "anthropic", labelKey: "docs.protocolAnthropic" },
  { id: "gemini", labelKey: "docs.protocolGemini" },
  { id: "multimodal", labelKey: "docs.protocolMultimodal" },
];

function endpointFor(protocol: ProtocolId, baseUrl: string, model: CatalogRow): string {
  const trimmed = baseUrl.replace(/\/+$/, "");
  const root = trimmed.replace(/\/v1$/, "");
  if (protocol === "openai-chat") return `${trimmed}/chat/completions`;
  if (protocol === "openai-responses") return `${trimmed}/responses`;
  if (protocol === "anthropic") return `${trimmed}/messages`;
  if (protocol === "gemini") return `${root}/v1beta/models/${encodeURIComponent(model.id)}:generateContent`;
  return `${trimmed}/chat/completions`;
}

function bodyFor(protocol: ProtocolId, model: CatalogRow): Record<string, unknown> {
  if (protocol === "openai-chat") {
    return { model: model.id, stream: true, messages: [{ role: "user", content: "Ping" }] };
  }
  if (protocol === "openai-responses") {
    return { model: model.id, input: "Ping", stream: false };
  }
  if (protocol === "anthropic") {
    return {
      model: model.id,
      max_tokens: 1024,
      messages: [{ role: "user", content: "Ping" }],
    };
  }
  if (protocol === "gemini") {
    return { contents: [{ role: "user", parts: [{ text: "Ping" }] }] };
  }
  return { model: model.id, messages: [{ role: "user", content: "Ping" }] };
}

function buildSnippets(
  protocol: ProtocolId,
  baseUrl: string,
  model: CatalogRow,
): ProtocolSnippets {
  if (protocol === "multimodal" && model.modality !== "LLM") {
    const example = API_EXAMPLES.find((entry) => `POST /v1${entry.path}` === model.endpoint);
    if (example) return buildOperationSnippets(example, baseUrl, model);
  }
  const url = endpointFor(protocol, baseUrl, model);
  const body = bodyFor(protocol, model);
  const authHeaders =
    protocol === "anthropic"
      ? `-H "x-api-key: $GATEWAY_API_KEY" \\\n  -H "anthropic-version: 2023-06-01" \\\n  -H "Content-Type: application/json"`
      : protocol === "gemini"
        ? `-H "x-goog-api-key: $GATEWAY_API_KEY" \\\n  -H "Content-Type: application/json"`
        : `-H "Authorization: Bearer $GATEWAY_API_KEY" \\\n  -H "Content-Type: application/json"`;
  const curl = `curl -X POST ${url} \\\n  ${authHeaders} \\\n  -d '${JSON.stringify(body, null, 2)}'`;

  const pyHeaders =
    protocol === "anthropic"
      ? `{"x-api-key": API_KEY, "anthropic-version": "2023-06-01", "Content-Type": "application/json"}`
      : protocol === "gemini"
        ? `{"x-goog-api-key": API_KEY, "Content-Type": "application/json"}`
        : `{"Authorization": "Bearer " + API_KEY, "Content-Type": "application/json"}`;
  const python = `import os\nimport requests\n\nAPI_KEY = os.environ["GATEWAY_API_KEY"]\nresp = requests.post(\n    "${url}",\n    headers=${pyHeaders},\n    json=${pyLiteral(body)},\n    timeout=30,\n)\nprint(resp.json())`;

  const tsHeaders =
    protocol === "anthropic"
      ? `{ "x-api-key": process.env.GATEWAY_API_KEY, "anthropic-version": "2023-06-01", "Content-Type": "application/json" }`
      : protocol === "gemini"
        ? `{ "x-goog-api-key": process.env.GATEWAY_API_KEY, "Content-Type": "application/json" }`
        : `{ Authorization: "Bearer " + process.env.GATEWAY_API_KEY, "Content-Type": "application/json" }`;
  const typescript = `const res = await fetch("${url}", {\n  method: "POST",\n  headers: ${tsHeaders},\n  body: JSON.stringify(${JSON.stringify(body, null, 2)}),\n});\nconst data = await res.json();`;

  return { curl, python, typescript };
}

export function buildProtocolMatrix(
  baseUrl: string,
  model: CatalogRow,
): Record<ProtocolId, ProtocolSnippets> {
  return {
    "openai-chat": buildSnippets("openai-chat", baseUrl, model),
    "openai-responses": buildSnippets("openai-responses", baseUrl, model),
    anthropic: buildSnippets("anthropic", baseUrl, model),
    gemini: buildSnippets("gemini", baseUrl, model),
    multimodal: buildSnippets("multimodal", baseUrl, model),
  };
}
