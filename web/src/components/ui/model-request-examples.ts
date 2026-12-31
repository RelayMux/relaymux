import type { MessageKey } from "@/i18n/en";
import type { CatalogModality } from "./model-catalog-data";

export type OperationGroup = "text" | "image" | "audio" | "video";

export const OPERATION_GROUPS = [
  { id: "text", labelKey: "docs.apiGroupText" },
  { id: "image", labelKey: "docs.apiGroupImage" },
  { id: "audio", labelKey: "docs.apiGroupAudio" },
  { id: "video", labelKey: "docs.apiGroupVideo" },
] as const satisfies readonly { id: OperationGroup; labelKey: MessageKey }[];

export interface ExampleSpec {
  id: string;
  group: OperationGroup;
  path: string;
  labelKey: MessageKey;
  method?: "GET";
  model?: { modality: CatalogModality; placeholder: string };
  json?: (model: string) => Record<string, unknown>;
  upload?: { field: string; filename: string; mime: string; fields: Record<string, string> };
  download?: "speech.mp3" | "video.mp4";
  noteKey?: MessageKey;
}

export const API_EXAMPLES: ExampleSpec[] = [
  {
    id: "embeddings", group: "text", path: "/embeddings", labelKey: "docs.apiEmbeddings",
    model: { modality: "Embedding", placeholder: "YOUR_EMBEDDING_MODEL" },
    json: (model) => ({ model, input: ["Reset a password", "Update an email address"] }),
    noteKey: "docs.apiEmbeddingsHint",
  },
  {
    id: "rerank", group: "text", path: "/rerank", labelKey: "docs.apiRerank",
    model: { modality: "Rerank", placeholder: "YOUR_RERANK_MODEL" },
    json: (model) => ({ model, query: "How do I reset my password?", documents: ["Billing FAQ", "Password reset guide"], top_n: 1, return_documents: true }),
    noteKey: "docs.apiRerankHint",
  },
  {
    id: "image-create", group: "image", path: "/images/generations", labelKey: "docs.apiImageCreate",
    model: { modality: "Image", placeholder: "YOUR_IMAGE_MODEL" },
    json: (model) => ({ model, prompt: "Architectural wireframe", size: "1024x1024" }),
    noteKey: "docs.apiImageCreateHint",
  },
  {
    id: "image-edits", group: "image", path: "/images/edits", labelKey: "docs.apiImageEdits",
    model: { modality: "Image", placeholder: "YOUR_IMAGE_EDIT_MODEL" },
    upload: { field: "image", filename: "reference.png", mime: "image/png", fields: { prompt: "Make the background brighter" } },
    noteKey: "docs.apiMultipartImageHint",
  },
  {
    id: "speech", group: "audio", path: "/audio/speech", labelKey: "docs.apiSpeech",
    model: { modality: "Audio", placeholder: "YOUR_TTS_MODEL" },
    json: (model) => ({ model, input: "Welcome to the gateway.", voice: "alloy", response_format: "mp3" }),
    download: "speech.mp3", noteKey: "docs.apiSpeechHint",
  },
  {
    id: "transcriptions", group: "audio", path: "/audio/transcriptions", labelKey: "docs.apiTranscriptions",
    model: { modality: "Audio", placeholder: "YOUR_TRANSCRIPTION_MODEL" },
    upload: { field: "file", filename: "recording.wav", mime: "audio/wav", fields: { response_format: "verbose_json" } },
    noteKey: "docs.apiTranscriptHint",
  },
  {
    id: "translations", group: "audio", path: "/audio/translations", labelKey: "docs.apiTranslations",
    model: { modality: "Audio", placeholder: "YOUR_TRANSLATION_MODEL" },
    upload: { field: "file", filename: "recording.wav", mime: "audio/wav", fields: { response_format: "json" } },
    noteKey: "docs.apiTranscriptHint",
  },
  {
    id: "video-create", group: "video", path: "/videos", labelKey: "docs.apiVideoCreate",
    model: { modality: "Video", placeholder: "YOUR_VIDEO_MODEL" },
    json: (model) => ({ model, prompt: "Slow camera orbit around a cardboard model", seconds: "5", size: "1280x720" }),
    noteKey: "docs.apiVideoHint",
  },
  {
    id: "video-status", group: "video", path: "/videos/VIDEO_ID", labelKey: "docs.apiVideoStatus", method: "GET",
    noteKey: "docs.apiVideoHint",
  },
  {
    id: "video-content", group: "video", path: "/videos/VIDEO_ID/content", labelKey: "docs.apiVideoContent", method: "GET",
    download: "video.mp4", noteKey: "docs.apiVideoContentHint",
  },
  {
    id: "video-dubbing", group: "video", path: "/videos/dubbing", labelKey: "docs.apiVideoDubbing",
    model: { modality: "Video", placeholder: "YOUR_DUBBING_MODEL" },
    json: (model) => ({ model, action: "prep", source_video_b64: "<BASE64_MP4>", source_language: "auto", max_speakers: 6 }),
    noteKey: "docs.apiVideoDubbingHint",
  },
  {
    id: "video-lipsync", group: "video", path: "/videos/dubbing", labelKey: "docs.apiVideoLipSync",
    model: { modality: "Video", placeholder: "YOUR_LIPSYNC_MODEL" },
    json: (model) => ({
      model, action: "lipsync", source_video_b64: "<BASE64_MP4>",
      inference_mode: "student", num_steps: 2, face_gate_enabled: true, audio_preserve_mix: true,
    }),
    noteKey: "docs.apiVideoLipSyncHint",
  },
  {
    id: "audio-generations", group: "audio", path: "/audio/generations", labelKey: "docs.apiAudioGenerations",
    model: { modality: "Audio", placeholder: "YOUR_AUDIO_GENERATION_MODEL" },
    json: (model) => ({ model, content: [{ type: "text", text: "Soft rain on a window" }], output_format: "mp3" }),
    noteKey: "docs.apiAudioGenerationsHint",
  },
  {
    id: "music", group: "audio", path: "/audio/music", labelKey: "docs.apiMusic",
    model: { modality: "Audio", placeholder: "YOUR_MUSIC_MODEL" },
    json: (model) => ({ model, prompt: "Quiet instrumental piano", instrumental: true }),
    noteKey: "docs.apiNativeAudioHint",
  },
];

export function pyLiteral(value: unknown): string {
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

function shellQuote(value: string) {
  return "'" + value.replaceAll("'", "'\"'\"'") + "'";
}

export function buildOperationSnippets(example: ExampleSpec, baseUrl: string, selected?: { id: string; modality: CatalogModality } | null) {
  const base = baseUrl.replace(/\/+$/, "").replace(/\/v1$/, "") + "/v1";
  const model = selected && selected.modality !== "Audio" && selected.modality === example.model?.modality
    ? selected.id : (example.model?.placeholder ?? "");
  const url = base + example.path;
  const method = example.method ?? "POST";
  const json = example.json?.(model);
  const upload = example.upload;
  const fields = upload ? { model, ...upload.fields } : undefined;
  const curlArgs = [`curl --fail-with-body -X ${method} ${shellQuote(url)}`, '-H "Authorization: Bearer $GATEWAY_API_KEY"'];
  if (upload) {
    for (const [key, value] of Object.entries(fields ?? {})) {
      curlArgs.push(`--form-string ${shellQuote(`${key}=${value}`)}`);
    }
    curlArgs.push(`-F ${shellQuote(`${upload.field}=@${upload.filename};type=${upload.mime}`)}`);
  }
  if (json) curlArgs.push('-H "Content-Type: application/json"', `-d ${shellQuote(JSON.stringify(json, null, 2))}`);
  if (example.download) {
    curlArgs[0] = curlArgs[0].replace("--fail-with-body", "--fail");
    curlArgs.push(`--output ${shellQuote(example.download)}`);
  }

  const pythonAuth = 'headers = {"Authorization": "Bearer " + os.environ["GATEWAY_API_KEY"]}';
  const pythonRequest = `requests.${method.toLowerCase()}(${JSON.stringify(url)}, headers=headers`;
  const pythonRun = upload
    ? `with open(${JSON.stringify(upload.filename)}, "rb") as source:\n    resp = ${pythonRequest},\n        files={${JSON.stringify(upload.field)}: (${JSON.stringify(upload.filename)}, source, ${JSON.stringify(upload.mime)})},\n        data=${pyLiteral(fields)}, timeout=120) `
    : `resp = ${pythonRequest}${json ? `, json=${pyLiteral(json)}` : ""}, timeout=120)`;
  const pythonOutput = example.download
    ? `with open(${JSON.stringify(example.download)}, "wb") as output:\n    output.write(resp.content)`
    : "print(resp.json())";

  const diskFunctions = [upload && "readFile", example.download && "writeFile"].filter(Boolean).join(", ");
  const tsImports = diskFunctions ? `import { ${diskFunctions} } from "node:fs/promises";\n\n` : "";
  const tsForm = upload ? [
    "const form = new FormData();",
    ...Object.entries(fields ?? {}).map(([key, value]) => `form.set(${JSON.stringify(key)}, ${JSON.stringify(value)});`),
    `form.set(${JSON.stringify(upload.field)}, new Blob([new Uint8Array(await readFile(${JSON.stringify(upload.filename)}))], { type: ${JSON.stringify(upload.mime)} }), ${JSON.stringify(upload.filename)});`,
  ].join("\n") + "\n\n" : "";
  const tsHeaders = `Authorization: "Bearer " + process.env.GATEWAY_API_KEY${json ? ', "Content-Type": "application/json"' : ""}`;
  const tsBody = upload ? ",\n  body: form" : json ? `,\n  body: JSON.stringify(${JSON.stringify(json, null, 2)})` : "";
  const tsOutput = example.download
    ? `await writeFile(${JSON.stringify(example.download)}, Buffer.from(await res.arrayBuffer()));`
    : "console.log(await res.json());";

  return {
    curl: curlArgs.join(" " + "\\" + "\n  "),
    python: `import os\nimport requests\n\n${pythonAuth}\n${pythonRun.trimEnd()}\nresp.raise_for_status()\n${pythonOutput}`,
    typescript: `${tsImports}${tsForm}const res = await fetch(${JSON.stringify(url)}, {\n  method: "${method}",\n  headers: { ${tsHeaders} }${tsBody},\n});\nif (!res.ok) throw new Error(\`HTTP \${res.status}\`);\n${tsOutput}`,
  };
}


export interface ModelExampleInput {
  id: string;
  modality: CatalogModality;
  display_name?: string;
  displayName?: string;
  input_modalities?: string[];
  output_modalities?: string[];
}

export function audioExampleIdForModel(model: ModelExampleInput): "speech" | "music" | "transcriptions" | "audio-generations" {
  const name = `${model.id} ${model.display_name ?? model.displayName ?? ""}`.toLowerCase();
  const inputs = (model.input_modalities ?? []).map((item) => item.trim().toLowerCase());
  const outputs = (model.output_modalities ?? []).map((item) => item.trim().toLowerCase());

  if (/whisper|transcri|\basr\b|\bstt\b|speech-to-text/i.test(name)) return "transcriptions";
  if (/\bmusic\b|\bsong\b|instrumental|melody|\bsuno\b|\budio\b|ace-step|\byue/i.test(name)) return "music";
  if (/\btts\b|speech|text-to-speech|voice|voxcpm|indextts/i.test(name)) return "speech";
  if (inputs.includes("audio") && outputs.includes("text") && !outputs.includes("audio")) return "transcriptions";
  return "audio-generations";
}

export function videoExampleIdForModel(model: ModelExampleInput): "video-create" | "video-dubbing" | "video-lipsync" {
  const name = `${model.id} ${model.display_name ?? model.displayName ?? ""}`.toLowerCase();
  if (/lipsync|lip-sync|tbdub/i.test(name)) return "video-lipsync";
  if (/dub-media|dubbing/i.test(name)) return "video-dubbing";
  return "video-create";
}

export function resolveModelExample(model: ModelExampleInput): ExampleSpec {
  if (model.modality === "LLM") {
    return {
      id: "chat", group: "text", path: "/chat/completions", labelKey: "docs.protocolOpenaiChat",
      model: { modality: "LLM", placeholder: model.id },
      json: (id: string) => ({ model: id, messages: [{ role: "user", content: "Hello" }] }),
    };
  }
  const operation = model.modality === "Audio"
    ? API_EXAMPLES.find((entry) => entry.id === audioExampleIdForModel(model))
    : model.modality === "Video"
      ? API_EXAMPLES.find((entry) => entry.id === videoExampleIdForModel(model))
      : API_EXAMPLES.find((entry) => entry.model?.modality === model.modality);
  if (!operation?.model) throw new Error(`Missing request example for ${model.modality}`);
  return operation;
}

export function buildModelRequestSnippets(baseUrl: string, model: ModelExampleInput) {
  const operation = resolveModelExample(model);
  if (!operation.model) throw new Error(`Missing request example for ${model.modality}`);
  return buildOperationSnippets({ ...operation, model: { ...operation.model, placeholder: model.id } }, baseUrl, model);
}
