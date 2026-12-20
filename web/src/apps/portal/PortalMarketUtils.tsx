import { currencySymbol, formatMicroAmount } from "@/lib/api";
import type { MarketKey } from "@/i18n/en-market";
import { parseRetailSpec, type RetailSpecBasisLabels } from "@/lib/retail-spec";
import type { PortalModelItem } from "./types";

export type PriceUnit = "1M" | "1K";

export interface MarketModelMetric {
  id: string;
  success_rate_bps: number | null;
  avg_latency_ms: number | null;
  avg_tps: number | null;
  sparkline_24h: Array<number | null>;
}

export interface PortalModelsResponse {
  base_currency?: string;
  tier_name?: string;
  data?: PortalModelItem[];
}

export interface PublicModelMetricsResponse {
  data?: MarketModelMetric[];
}

export type ModalityKey = "llm" | "image" | "video" | "audio" | "embedding" | "rerank";

export const MODALITY_OPTIONS: ModalityKey[] = ["llm", "image", "video", "audio", "embedding", "rerank"];

const MODALITY_LABEL_KEYS: Record<ModalityKey, MarketKey> = {
  llm: "market.modalityLlm",
  image: "market.modalityImage",
  video: "market.modalityVideo",
  audio: "market.modalityAudio",
  embedding: "market.modalityEmbedding",
  rerank: "market.modalityRerank",
};

export function modalityKey(raw: string): ModalityKey {
  switch (raw.trim().toLowerCase()) {
    case "image":
      return "image";
    case "video":
      return "video";
    case "audio":
      return "audio";
    case "embedding":
      return "embedding";
    case "rerank":
      return "rerank";
    default:
      return "llm";
  }
}

export function modalityLabel(raw: string, mtx: (key: MarketKey) => string): string {
  return mtx(MODALITY_LABEL_KEYS[modalityKey(raw)]);
}

/**
 * Formats a micro-unit currency amount with adaptive precision so sub-cent
 * prices (especially after /1M -> /1K conversion) are never rounded to $0.00.
 */
export function formatPriceMicro(micro: number, currency: string): string {
  if (!Number.isFinite(micro)) return "--";
  const absUnits = Math.abs(micro) / 1_000_000;
  if (absUnits === 0) return formatMicroAmount(0, currency, 2);
  let digits = 2;
  if (absUnits < 1) {
    const exponent = Math.floor(Math.log10(absUnits));
    digits = Math.min(9, Math.max(2, -exponent + 2));
  }
  const sym = currencySymbol(currency);
  const formatted = absUnits.toLocaleString("en-US", {
    minimumFractionDigits: 2,
    maximumFractionDigits: digits,
  });
  const sign = micro < 0 ? "-" : "";
  return sym ? `${sign}${sym}${formatted}` : `${sign}${formatted}`;
}

export function convertTokenPriceMicro(microPer1m: number, unit: PriceUnit): number {
  return unit === "1K" ? microPer1m / 1000 : microPer1m;
}

export function priceSortValue(row: PortalModelItem): number {
  if (row.billing_mode === "per_call") return row.fixed_micro;
  if (row.billing_mode === "items") return row.fixed_micro || row.input_micro_per_1m;
  return row.input_micro_per_1m;
}

export function parseRetailLines(
  retailSpecJSON: string | undefined,
  currency: string,
  labels: RetailSpecBasisLabels,
): string[] {
  return parseRetailSpec(retailSpecJSON ?? "", currency, labels, formatPriceMicro);
}

function finiteNumber(value: number | null | undefined): value is number {
  return typeof value === "number" && Number.isFinite(value);
}

export function hasMetricSamples(metric?: MarketModelMetric | null): boolean {
  if (!metric) return false;
  if (
    finiteNumber(metric.success_rate_bps) ||
    finiteNumber(metric.avg_latency_ms) ||
    finiteNumber(metric.avg_tps)
  ) {
    return true;
  }
  return (
    Array.isArray(metric.sparkline_24h) &&
    metric.sparkline_24h.some((value) => finiteNumber(value))
  );
}

export function hasSparklineSamples(metric?: MarketModelMetric | null): boolean {
  return (
    Boolean(metric) &&
    Array.isArray(metric?.sparkline_24h) &&
    metric.sparkline_24h.some((value) => finiteNumber(value))
  );
}

export function successToneFromBps(
  bps: number | null | undefined,
): "healthy" | "warning" | "danger" | "neutral" {
  if (!finiteNumber(bps)) return "neutral";
  if (bps >= 9900) return "healthy";
  if (bps >= 9500) return "warning";
  return "danger";
}

export function formatTpsText(
  value: number | null | undefined,
  unit: string,
): string {
  if (!finiteNumber(value)) return "--";
  const rounded = Math.round(value * 100) / 100;
  return `${rounded.toLocaleString("en-US")} ${unit}`;
}

export function sparklineValues(metric?: MarketModelMetric | null): Array<number | null> {
  const raw = metric && Array.isArray(metric.sparkline_24h) ? metric.sparkline_24h : [];
  return Array.from({ length: 24 }, (_, idx) => {
    const value = raw[idx];
    return finiteNumber(value) ? value : null;
  });
}
