import { modelCatalogEntry, type CatalogModality, type ModelCatalogEntry, type PublicModelProfile } from "@/components/ui/model-catalog-data";
import type { MessageKey } from "@/i18n/en";
import type { SurfaceKey } from "@/i18n/en-surface";

export { parseRetailSpec } from "@/lib/retail-spec";

export type Modality = CatalogModality;

export const MODALITY_LABELS: Record<Modality, MessageKey> = {
  LLM: "modelScope.modalityLlm",
  Image: "modelScope.modalityImage",
  Video: "modelScope.modalityVideo",
  Audio: "modelScope.modalityAudio",
  Embedding: "modelScope.modalityEmbedding",
  Rerank: "modelScope.modalityRerank",
};

export interface PublicModel extends PublicModelProfile {
  output_micro_per_1m: number;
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
  catalog: ModelCatalogEntry;
}

function endpointForModality(mod: Modality): string {
  switch (mod) {
    case "Rerank":
      return "POST /v1/rerank";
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
  if (mod === "Rerank") {
    return [
      { name: "model", type: "string", descKey: "surface.paramRerankModel" },
      { name: "query", type: "string", descKey: "surface.paramRerankQuery" },
      { name: "documents", type: "array", descKey: "surface.paramRerankDocuments" },
      { name: "top_n", type: "integer", descKey: "surface.paramRerankTopN" },
    ];
  }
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

export function toCatalogRow(m: PublicModel): CatalogRow {
  const profile = modelCatalogEntry(m);
  const mod = profile.modality;
  const endpoint = endpointForModality(mod);
  return {
    id: m.id,
    displayName: m.display_name || m.id,
    modality: mod,
    endpoint,
    billingMode: m.billing_mode,
    fixedMicro: m.fixed_micro,
    inputMicroPer1m: m.input_micro_per_1m,
    outputMicroPer1m: m.output_micro_per_1m,
    retailSpecJson: m.retail_spec_json || "",
    capabilities: profile.capabilities,
    catalog: { ...profile, searchTerms: [...profile.searchTerms, endpoint] },
    params: paramsForModality(mod),
  };
}
