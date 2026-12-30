import { modelCatalogEntry, type CatalogModality, type ModelCatalogEntry, type PublicModelProfile } from "@/components/ui/model-catalog-data";
import { audioExampleIdForModel } from "@/components/ui/model-request-examples";
import type { MessageKey } from "@/i18n/en";
import type { SurfaceKey } from "@/i18n/en-surface";
import type { CatalogPriceModel } from "@/lib/catalog-pricing";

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

export interface PublicModel extends PublicModelProfile, Pick<CatalogPriceModel,
  "site_pricing" | "official_reference" | "exclusive_pricing"> {
  output_micro_per_1m: number;
  retail_spec_json: string;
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
  pricing: CatalogPriceModel;
  capabilities: SurfaceKey[];
  params: CatalogParam[];
  catalog: ModelCatalogEntry;
  inputModalities?: string[];
  outputModalities?: string[];
}

function endpointForModel(mod: Modality, m: PublicModel): string {
  switch (mod) {
    case "Rerank":
      return "POST /v1/rerank";
    case "Embedding":
      return "POST /v1/embeddings";
    case "Image":
      return "POST /v1/images/generations";
    case "Video":
      return "POST /v1/videos";
    case "Audio": {
      const kind = audioExampleIdForModel({
        id: m.id,
        display_name: m.display_name,
        modality: mod,
        input_modalities: m.input_modalities,
        output_modalities: m.output_modalities,
      });
      if (kind === "speech") return "POST /v1/audio/speech";
      if (kind === "music") return "POST /v1/audio/music";
      if (kind === "transcriptions") return "POST /v1/audio/transcriptions";
      return "POST /v1/audio/generations";
    }
    default:
      return "POST /v1/chat/completions";
  }
}

function paramsForModel(mod: Modality, endpoint: string): CatalogParam[] {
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
    if (endpoint === "POST /v1/audio/generations") {
      return [
        { name: "model", type: "string", descKey: "surface.paramAudioModel" },
        { name: "content", type: "array", descKey: "surface.paramAudioContent" },
        { name: "output_format", type: "string", descKey: "surface.paramAudioOutputFormat" },
      ];
    }
    if (endpoint === "POST /v1/audio/speech") {
      return [
        { name: "model", type: "string", descKey: "surface.paramAudioModel" },
        { name: "input", type: "string", descKey: "surface.paramAudioInput" },
        { name: "voice", type: "string", descKey: "surface.paramAudioVoice" },
      ];
    }
    if (endpoint === "POST /v1/audio/music") {
      return [
        { name: "model", type: "string", descKey: "surface.paramAudioModel" },
        { name: "prompt", type: "string", descKey: "surface.paramAudioPrompt" },
        { name: "instrumental", type: "boolean", descKey: "surface.paramAudioInstrumental" },
        { name: "duration", type: "number", descKey: "surface.paramAudioDuration" },
        { name: "audio_format", type: "string", descKey: "surface.paramAudioMusicFormat" },
      ];
    }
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
  const endpoint = endpointForModel(mod, m);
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
    pricing: m,
    capabilities: profile.capabilities,
    catalog: { ...profile, searchTerms: [...profile.searchTerms, endpoint] },
    params: paramsForModel(mod, endpoint),
    inputModalities: m.input_modalities,
    outputModalities: m.output_modalities,
  };
}
