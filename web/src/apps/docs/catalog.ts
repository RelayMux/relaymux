import type { SurfaceKey } from "@/i18n/en-surface";

export { parseRetailSpec } from "@/lib/retail-spec";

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

export interface CatalogParam {
  name: string;
  type: string;
  descKey: SurfaceKey;
}

export interface CatalogRow {
  id: string;
  displayName: string;
  modality: Modality;
  endpoint: string;
  billingMode: string;
  fixedMicro: number;
  inputMicroPer1m: number;
  outputMicroPer1m: number;
  retailSpecJson: string;
  capabilities: SurfaceKey[];
  params: CatalogParam[];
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

function paramsForModality(mod: Modality): CatalogParam[] {
  if (mod === "Embedding") {
    return [
      { name: "model", type: "string", descKey: "surface.paramEmbeddingModel" },
      { name: "input", type: "string | array", descKey: "surface.paramEmbeddingInput" },
    ];
  }
  if (mod === "Image") {
    return [
      { name: "model", type: "string", descKey: "surface.paramImageModel" },
      { name: "prompt", type: "string", descKey: "surface.paramImagePrompt" },
      { name: "size", type: "string", descKey: "surface.paramImageSize" },
    ];
  }
  if (mod === "Video") {
    return [
      { name: "model", type: "string", descKey: "surface.paramVideoModel" },
      { name: "prompt", type: "string", descKey: "surface.paramVideoPrompt" },
      { name: "duration_sec", type: "integer", descKey: "surface.paramVideoDuration" },
    ];
  }
  if (mod === "Audio") {
    return [
      { name: "model", type: "string", descKey: "surface.paramAudioModel" },
      { name: "file", type: "binary", descKey: "surface.paramAudioFile" },
      { name: "response_format", type: "string", descKey: "surface.paramAudioFormat" },
    ];
  }
  return [
    { name: "model", type: "string", descKey: "surface.paramLlmModel" },
    { name: "messages", type: "array", descKey: "surface.paramLlmMessages" },
    { name: "stream", type: "boolean", descKey: "surface.paramLlmStream" },
    { name: "max_tokens", type: "integer", descKey: "surface.paramLlmMaxTokens" },
  ];
}

function capabilitiesForModel(m: PublicModel, mod: Modality): SurfaceKey[] {
  const caps: SurfaceKey[] = [];
  if (mod === "LLM") {
    caps.push("surface.capStreaming", "surface.capChat");
    if (m.cache_read_micro_per_1m > 0 || m.cache_write_micro_per_1m > 0) {
      caps.push("surface.capPromptCache");
    }
  } else if (mod === "Embedding") {
    caps.push("surface.capEmbeddings", "surface.capVectorOutput");
  } else if (mod === "Video") {
    caps.push("surface.capAsync", "surface.capWebhook");
  } else {
    caps.push("surface.capSync");
  }
  if (m.access_mode === "whitelist_only") {
    caps.push("surface.capWhitelistTier");
  }
  return caps;
}

export function toCatalogRow(m: PublicModel): CatalogRow {
  const mod = normalizeModality(m.modality);
  return {
    id: m.id,
    displayName: m.display_name || m.id,
    modality: mod,
    endpoint: endpointForModality(mod),
    billingMode: m.billing_mode,
    fixedMicro: m.fixed_micro,
    inputMicroPer1m: m.input_micro_per_1m,
    outputMicroPer1m: m.output_micro_per_1m,
    retailSpecJson: m.retail_spec_json || "",
    capabilities: capabilitiesForModel(m, mod),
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
