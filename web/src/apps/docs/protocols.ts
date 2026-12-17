import type { MessageKey } from "@/i18n/en";
import type { CatalogRow } from "./catalog";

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

function pyLiteral(value: unknown): string {
  if (value === null || value === undefined) return "None";
  if (typeof value === "boolean") return value ? "True" : "False";
  if (typeof value === "number") return String(value);
  if (typeof value === "string") return JSON.stringify(value);
  if (Array.isArray(value)) return `[${value.map(pyLiteral).join(", ")}]`;
  const entries = Object.entries(value as Record<string, unknown>).map(
    ([key, entry]) => `${JSON.stringify(key)}: ${pyLiteral(entry)}`,
  );
  return `{${entries.join(", ")}}`;
}

function endpointFor(protocol: ProtocolId, baseUrl: string, model: CatalogRow): string {
  const trimmed = baseUrl.replace(/\/+$/, "");
  const root = trimmed.replace(/\/v1$/, "");
  if (protocol === "openai-chat") return `${trimmed}/chat/completions`;
  if (protocol === "openai-responses") return `${trimmed}/responses`;
  if (protocol === "anthropic") return `${trimmed}/messages`;
  if (protocol === "gemini") return `${root}/v1beta/models/${encodeURIComponent(model.id)}:generateContent`;
  if (model.modality === "Image") return `${trimmed}/images/generations`;
  if (model.modality === "Audio") return `${trimmed}/audio/speech`;
  if (model.modality === "Embedding") return `${trimmed}/embeddings`;
  return `${trimmed}/videos`;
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
  if (model.modality === "Image") {
    return { model: model.id, prompt: "Minimal architectural wireframe", size: "1024x1024" };
  }
  if (model.modality === "Audio") {
    return { model: model.id, input: "Hello from the gateway", voice: "alloy" };
  }
  if (model.modality === "Embedding") {
    return { model: model.id, input: "Embed text for semantic search" };
  }
  return { model: model.id, prompt: "Slow camera orbit around architectural scale model" };
}

function buildSnippets(
  protocol: ProtocolId,
  baseUrl: string,
  model: CatalogRow,
): ProtocolSnippets {
  const url = endpointFor(protocol, baseUrl, model);
  const body = bodyFor(protocol, model);
  const trimmed = baseUrl.replace(/\/+$/, "");
  const pollNote = protocol === "multimodal" ? `\n# Poll task: GET ${trimmed}/tasks/{id}` : "";
  const authHeaders =
    protocol === "anthropic"
      ? `-H "x-api-key: $GATEWAY_API_KEY" \\\n  -H "anthropic-version: 2023-06-01" \\\n  -H "Content-Type: application/json"`
      : protocol === "gemini"
        ? `-H "x-goog-api-key: $GATEWAY_API_KEY" \\\n  -H "Content-Type: application/json"`
        : `-H "Authorization: Bearer $GATEWAY_API_KEY" \\\n  -H "Content-Type: application/json"`;
  const curl = `curl -X POST ${url} \\\n  ${authHeaders} \\\n  -d '${JSON.stringify(body, null, 2)}'${pollNote}`;

  const pyHeaders =
    protocol === "anthropic"
      ? `{"x-api-key": API_KEY, "anthropic-version": "2023-06-01", "Content-Type": "application/json"}`
      : protocol === "gemini"
        ? `{"x-goog-api-key": API_KEY, "Content-Type": "application/json"}`
        : `{"Authorization": "Bearer " + API_KEY, "Content-Type": "application/json"}`;
  const python = `import requests\n\nresp = requests.post(\n    "${url}",\n    headers=${pyHeaders},\n    json=${pyLiteral(body)},\n    timeout=30,\n)\nprint(resp.json())${pollNote}`;

  const tsHeaders =
    protocol === "anthropic"
      ? `{ "x-api-key": process.env.GATEWAY_API_KEY, "anthropic-version": "2023-06-01", "Content-Type": "application/json" }`
      : protocol === "gemini"
        ? `{ "x-goog-api-key": process.env.GATEWAY_API_KEY, "Content-Type": "application/json" }`
        : `{ Authorization: "Bearer " + process.env.GATEWAY_API_KEY, "Content-Type": "application/json" }`;
  const typescript = `const res = await fetch("${url}", {\n  method: "POST",\n  headers: ${tsHeaders},\n  body: JSON.stringify(${JSON.stringify(body, null, 2)}),\n});\nconst data = await res.json();${protocol === "multimodal" ? `\n// Poll task: GET ${trimmed}/tasks/{id}` : ""}`;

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
