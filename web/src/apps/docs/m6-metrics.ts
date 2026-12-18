import type { PublicModelMetric } from "./m6-types";

export type MetricTone = "healthy" | "warning" | "danger" | "neutral";

export function healthTone(successRateBps: number | null | undefined): MetricTone {
  if (successRateBps == null || !Number.isFinite(successRateBps)) return "neutral";
  if (successRateBps >= 9900) return "healthy";
  if (successRateBps >= 9500) return "warning";
  return "danger";
}

export function formatHealthRate(successRateBps: number | null | undefined): string {
  if (successRateBps == null || !Number.isFinite(successRateBps)) return "—";
  return `${(successRateBps / 100).toFixed(1)}%`;
}

export function formatLatency(avgLatencyMs: number | null | undefined): string {
  if (avgLatencyMs == null || !Number.isFinite(avgLatencyMs)) return "—";
  const ms = Math.round(avgLatencyMs);
  if (ms >= 60_000) return `${(ms / 60_000).toFixed(1).replace(/\.0$/, "")} min`;
  if (ms >= 1_000) return `${(ms / 1_000).toFixed(1).replace(/\.0$/, "")} s`;
  return `${ms} ms`;
}

export function formatThroughput(avgTps: number | null | undefined): string {
  if (avgTps == null || !Number.isFinite(avgTps)) return "—";
  const rounded = avgTps >= 100 ? String(Math.round(avgTps)) : avgTps.toFixed(1).replace(/\.0$/, "");
  return `${rounded} tok/s`;
}

export function sparklineValues(metric: PublicModelMetric | null | undefined): Array<number | null> {
  const raw = metric?.sparkline_24h ?? [];
  return Array.from({ length: 24 }, (_, idx) => {
    const value = raw[idx];
    return typeof value === "number" && Number.isFinite(value) ? value : null;
  });
}

export function hasSparklineSamples(metric: PublicModelMetric | null | undefined): boolean {
  return sparklineValues(metric).some((value) => value !== null);
}

export function hasMetricSamples(metric: PublicModelMetric | null | undefined): boolean {
  if (!metric) return false;
  return (
    (metric.success_rate_bps != null && Number.isFinite(metric.success_rate_bps)) ||
    (metric.avg_latency_ms != null && Number.isFinite(metric.avg_latency_ms)) ||
    (metric.avg_tps != null && Number.isFinite(metric.avg_tps)) ||
    hasSparklineSamples(metric)
  );
}
