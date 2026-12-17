import { formatMicroAmount } from "@/lib/api";
import { parseRetailSpec } from "@/lib/retail-spec";

export { parseRetailSpec };

export type Modality = "LLM" | "Image" | "Video" | "Audio" | "Embedding";

export interface PublicModel {
  id: string;
  display_name: string;
  modality: string;
  access_mode: string;
  billing_mode: string;
  input_micro_per_1m: number;
  output_micro_per_1m: number;
  cache_read_micro_per_1m: number;
  cache_write_micro_per_1m: number;
  fixed_micro: number;
  retail_spec_json: string;
}

export interface PublicPlan {
  id: string;
  revision: number;
  name: string;
  price_micro: number;
  duration_days: number;
  quota_5h_micro: number | null;
  quota_7d_micro: number | null;
  model_scope: string[];
}

export interface CatalogRow {
  id: string;
  displayName: string;
  modality: Modality;
  endpoint: string;
  priceLabel: string;
  priceDetails?: string[];
  capabilities: string[];
  params: Array<{ name: string; type: string; desc: string }>;
}

function normalizeModality(raw: string): Modality {
  switch (raw.toLowerCase()) {
    case "embedding":
      return "Embedding";
    case "image":
      return "Image";
    case "video":
      return "Video";
    case "audio":
      return "Audio";
    default:
      return "LLM";
  }
}

function endpointForModality(mod: Modality): string {
  switch (mod) {
    case "Embedding":
      return "POST /v1/embeddings";
    case "Image":
      return "POST /v1/images/generations";
    case "Video":
      return "POST /v1/videos";
    case "Audio":
      return "POST /v1/audio/transcriptions";
    default:
      return "POST /v1/chat/completions";
  }
}

function paramsForModality(mod: Modality) {
  if (mod === "Embedding") {
    return [
      { name: "model", type: "string", desc: "Embedding model identifier from catalog" },
      { name: "input", type: "string | array", desc: "Text or token array to embed" },
    ];
  }
  if (mod === "Image") {
    return [
      { name: "model", type: "string", desc: "Image model identifier from catalog" },
      { name: "prompt", type: "string", desc: "Visual generation instructions" },
      { name: "size", type: "string", desc: "Output resolution (e.g. 1024x1024)" },
    ];
  }
  if (mod === "Video") {
    return [
      { name: "model", type: "string", desc: "Video generation model identifier" },
      { name: "prompt", type: "string", desc: "Motion and scene description" },
      { name: "duration_sec", type: "integer", desc: "Target clip duration in seconds" },
    ];
  }
  if (mod === "Audio") {
    return [
      { name: "model", type: "string", desc: "Audio model identifier from catalog" },
      { name: "file", type: "binary", desc: "Audio file payload (mp3/wav/m4a)" },
      { name: "response_format", type: "string", desc: "json, verbose_json, or srt" },
    ];
  }
  return [
    { name: "model", type: "string", desc: "Target model identifier from catalog" },
    { name: "messages", type: "array", desc: "Ordered role/content conversation turns" },
    { name: "stream", type: "boolean", desc: "Enable Server-Sent Events token streaming" },
    { name: "max_tokens", type: "integer", desc: "Upper bound on generated output tokens" },
  ];
}

function formatModelPrice(m: PublicModel, currency: string, details: string[]): string {
  if (m.billing_mode === "per_call") {
    return `${formatMicroAmount(m.fixed_micro, currency)} / call`;
  }
  if (m.billing_mode === "items") {
    return details.length > 0 ? details.join(" · ") : "Tiered / Itemized";
  }
  return `${formatMicroAmount(m.input_micro_per_1m, currency)} / ${formatMicroAmount(m.output_micro_per_1m, currency)} per 1M`;
}

export function toCatalogRow(m: PublicModel, currency: string): CatalogRow {
  const mod = normalizeModality(m.modality);
  const priceDetails = parseRetailSpec(m.retail_spec_json || "", currency);
  const caps: string[] = [];
  if (mod === "LLM") {
    caps.push("Streaming", "Chat / Responses / Messages");
    if (m.cache_read_micro_per_1m > 0 || m.cache_write_micro_per_1m > 0) {
      caps.push("Prompt Cache");
    }
  } else if (mod === "Embedding") {
    caps.push("Embeddings", "Vector Output");
  } else if (mod === "Video") {
    caps.push("Async", "Webhook");
  } else {
    caps.push("Sync");
  }
  if (m.access_mode === "whitelist_only") {
    caps.push("Whitelist Tier");
  }
  return {
    id: m.id,
    displayName: m.display_name || m.id,
    modality: mod,
    endpoint: endpointForModality(mod),
    priceLabel: formatModelPrice(m, currency, priceDetails),
    priceDetails: priceDetails.length > 0 ? priceDetails : undefined,
    capabilities: caps,
    params: paramsForModality(mod),
  };
}

export function buildSnippets(baseUrl: string, model: CatalogRow) {
  const path = model.endpoint.replace(/^POST\s+/, "").replace(/^\/v1/, "");
  const fullUrl = `${baseUrl}${path}`;
  const isEmbedding = model.modality === "Embedding";
  const isLlm = model.modality === "LLM";

  const curlBody = isEmbedding
    ? `{\n    "model": "${model.id}",\n    "input": "Embed this support ticket for semantic search."\n  }`
    : isLlm
      ? `{\n    "model": "${model.id}",\n    "max_tokens": 1024,\n    "stream": true,\n    "messages": [\n      {"role": "user", "content": "Summarize API response latency."}\n    ]\n  }`
      : `{\n    "model": "${model.id}",\n    "prompt": "Minimal architectural wireframe diagram"\n  }`;

  const curl = `curl ${fullUrl} \\\n  -H "Authorization: Bearer $GATEWAY_API_KEY" \\\n  -H "Content-Type: application/json" \\\n  -d '${curlBody}'`;

  const pythonJson = isEmbedding
    ? `{"model": "${model.id}", "input": "Embed text for semantic search"}`
    : isLlm
      ? `{"model": "${model.id}", "stream": False, "messages": [{"role": "user", "content": "Ping"}]}`
      : `{"model": "${model.id}", "prompt": "Minimal architectural wireframe diagram"}`;
  const python = `import requests\n\nresp = requests.post(\n    "${fullUrl}",\n    headers={"Authorization": "Bearer " + API_KEY},\n    json=${pythonJson},\n    timeout=30,\n)\nprint(resp.json())`;

  const typescriptBody = isEmbedding
    ? `{ model: "${model.id}", input: "Embed text for semantic search" }`
    : isLlm
      ? `{ model: "${model.id}", messages: [{ role: "user", content: "Ping" }] }`
      : `{ model: "${model.id}", prompt: "Minimal architectural wireframe diagram" }`;
  const typescript = `const res = await fetch("${fullUrl}", {\n  method: "POST",\n  headers: {\n    Authorization: \`Bearer \${process.env.GATEWAY_API_KEY}\`,\n    "Content-Type": "application/json",\n  },\n  body: JSON.stringify(${typescriptBody}),\n});\nconst data = await res.json();`;

  return { curl, python, typescript };
}
