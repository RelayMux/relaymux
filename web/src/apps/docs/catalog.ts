import { formatMicroAmount } from "@/lib/api";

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
  modality: "LLM" | "Image" | "Video" | "Audio";
  endpoint: string;
  priceLabel: string;
  capabilities: string[];
  params: Array<{ name: string; type: string; desc: string }>;
}

function normalizeModality(raw: string): "LLM" | "Image" | "Video" | "Audio" {
  switch (raw.toLowerCase()) {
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

function endpointForModality(mod: "LLM" | "Image" | "Video" | "Audio"): string {
  switch (mod) {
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

function paramsForModality(mod: "LLM" | "Image" | "Video" | "Audio") {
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

function formatModelPrice(m: PublicModel, currency: string): string {
  if (m.billing_mode === "per_call") {
    return `${formatMicroAmount(m.fixed_micro, currency)} / call`;
  }
  if (m.billing_mode === "items") {
    return "Tiered / Itemized";
  }
  return `${formatMicroAmount(m.input_micro_per_1m, currency)} / ${formatMicroAmount(m.output_micro_per_1m, currency)} per 1M`;
}

export function toCatalogRow(m: PublicModel, currency: string): CatalogRow {
  const mod = normalizeModality(m.modality);
  const caps: string[] = [];
  if (mod === "LLM") {
    caps.push("Streaming", "Chat / Responses / Messages");
    if (m.cache_read_micro_per_1m > 0 || m.cache_write_micro_per_1m > 0) {
      caps.push("Prompt Cache");
    }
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
    priceLabel: formatModelPrice(m, currency),
    capabilities: caps,
    params: paramsForModality(mod),
  };
}

export function buildSnippets(baseUrl: string, model: CatalogRow) {
  const path = model.endpoint.replace(/^POST\s+/, "").replace(/^\/v1/, "");
  const fullUrl = `${baseUrl}${path}`;

  const curl =
    model.modality === "LLM"
      ? `curl ${fullUrl} \\\n  -H "Authorization: Bearer $GATEWAY_API_KEY" \\\n  -H "Content-Type: application/json" \\\n  -d '{\n    "model": "${model.id}",\n    "max_tokens": 1024,\n    "stream": true,\n    "messages": [\n      {"role": "user", "content": "Summarize API response latency."}\n    ]\n  }'`
      : `curl ${fullUrl} \\\n  -H "Authorization: Bearer $GATEWAY_API_KEY" \\\n  -H "Content-Type: application/json" \\\n  -d '{\n    "model": "${model.id}",\n    "prompt": "Minimal architectural wireframe diagram"\n  }'`;

  const python = `import requests\n\nresp = requests.post(\n    "${fullUrl}",\n    headers={"Authorization": "Bearer " + API_KEY},\n    json={"model": "${model.id}", "stream": False},\n    timeout=30,\n)\nprint(resp.json())`;

  const typescript = `const res = await fetch("${fullUrl}", {\n  method: "POST",\n  headers: {\n    Authorization: \`Bearer \${process.env.GATEWAY_API_KEY}\`,\n    "Content-Type": "application/json",\n  },\n  body: JSON.stringify({ model: "${model.id}" }),\n});\nconst data = await res.json();`;

  return { curl, python, typescript };
}
