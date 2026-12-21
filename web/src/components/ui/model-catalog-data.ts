import type { MessageKey } from "@/i18n/en";
import type { SurfaceKey } from "@/i18n/en-surface";

export const catalogModalities = ["LLM", "Image", "Video", "Audio", "Embedding", "Rerank"] as const;
export type CatalogModality = (typeof catalogModalities)[number];
export type FlowKind = "text" | "image" | "video" | "audio" | "vector" | "rank";
export type PriceBasis = "tokens" | "call";

const flows: Record<CatalogModality, { inputs: FlowKind[]; output: FlowKind }> = {
  LLM: { inputs: ["text"], output: "text" },
  Image: { inputs: ["text"], output: "image" },
  Video: { inputs: ["text"], output: "video" },
  Audio: { inputs: ["audio"], output: "text" },
  Embedding: { inputs: ["text"], output: "vector" },
  Rerank: { inputs: ["text"], output: "rank" },
};
export const flowLabels: Record<FlowKind, MessageKey> = {
  text: "catalog.text",
  image: "modelScope.modalityImage",
  video: "modelScope.modalityVideo",
  audio: "modelScope.modalityAudio",
  vector: "catalog.vector",
  rank: "catalog.rank",
};

const flowAbbreviations: Record<FlowKind, string> = {
  text: "T", image: "Img", video: "Vid", audio: "Aud", vector: "Vec", rank: "Rank",
};

export interface ModelCatalogEntry {
  id: string;
  name: string;
  modality: CatalogModality;
  series: string;
  inputs: FlowKind[];
  output: FlowKind;
  context: number | null;
  description?: string;
  capabilities: SurfaceKey[];
  searchTerms: string[];
  rate: { basis: PriceBasis; micro: number } | null;
}

export interface PublicModelProfile {
  id: string;
  display_name: string;
  modality: string;
  billing_mode: string;
  input_micro_per_1m: number;
  fixed_micro: number;
  access_mode?: string;
  cache_read_micro_per_1m?: number;
  cache_write_micro_per_1m?: number;
  context_length?: number;
  input_modalities?: string[];
  output_modalities?: string[];
  description?: string;
  series?: string;
}

export function catalogModality(raw: string): CatalogModality {
  return catalogModalities.find((item) => item.toLowerCase() === raw.trim().toLowerCase()) ?? "LLM";
}

function flowKind(value: unknown): FlowKind | undefined {
  if (value === "embedding") return "vector";
  return typeof value === "string" && Object.hasOwn(flowLabels, value) ? value as FlowKind : undefined;
}

function readFlowKinds(value: unknown): FlowKind[] {
  if (!Array.isArray(value)) return [];
  return [...new Set(value.map(flowKind).filter((item): item is FlowKind => Boolean(item)))];
}

export function modelCatalogEntry(model: PublicModelProfile, extraSearch: string[] = []): ModelCatalogEntry {
  const modality = catalogModality(model.modality);
  const inputs = readFlowKinds(model.input_modalities);
  const [output] = readFlowKinds(model.output_modalities);
  const byModality: Record<CatalogModality, SurfaceKey[]> = {
    LLM: ["surface.capStreaming", "surface.capChat"],
    Image: ["surface.capSync"],
    Video: ["surface.capAsync", "surface.capWebhook"],
    Audio: ["surface.capSync"],
    Embedding: ["surface.capEmbeddings", "surface.capVectorOutput"],
    Rerank: ["surface.capRerank"],
  };
  const capabilities = byModality[modality];
  if (modality === "LLM" && ((model.cache_read_micro_per_1m ?? 0) > 0 || (model.cache_write_micro_per_1m ?? 0) > 0)) {
    capabilities.push("surface.capPromptCache");
  }
  if (model.access_mode === "whitelist_only") capabilities.push("surface.capWhitelistTier");

  const leaf = model.id.split("/").at(-1) || model.id;
  const series = (typeof model.series === "string" && model.series.trim()) || leaf.replace(/[-_.]v?\d.*$/i, "") || leaf;
  const context = model.context_length;
  const rateBasis = model.billing_mode === "per_call" ? "call" : "tokens";
  const rateMicro = rateBasis === "call" ? model.fixed_micro : model.input_micro_per_1m;
  return {
    id: model.id,
    name: model.display_name || model.id,
    modality,
    series,
    inputs: inputs.length ? inputs : flows[modality].inputs,
    output: output ?? flows[modality].output,
    context: typeof context === "number" && Number.isSafeInteger(context) && context > 0 ? context : null,
    description: typeof model.description === "string" ? model.description.trim() : undefined,
    capabilities,
    searchTerms: [...extraSearch, model.modality],
    rate: model.billing_mode !== "items" && Number.isFinite(rateMicro) && rateMicro >= 0
      ? { basis: rateBasis, micro: rateMicro }
      : null,
  };
}

export function modelFlow(entry: ModelCatalogEntry) {
  return `${entry.inputs.map((input) => flowAbbreviations[input]).join("+")} → ${flowAbbreviations[entry.output]}`;
}
