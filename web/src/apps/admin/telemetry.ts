import type { UsageTrend } from "@/lib/usage-trend";

export interface ModelTelemetryDaily {
  day: string;
  requests: number;
  tokens: number;
  charge_micro: number;
  success_rate_bps: number;
  avg_latency_ms: number;
  avg_ttft_ms: number;
}

export interface ModelTelemetryTopModel {
  model_id: string;
  requests: number;
  tokens: number;
  charge_micro: number;
  success_rate_bps: number;
  avg_latency_ms: number;
}

export interface ModelTelemetryTopUser {
  user_id: string;
  email: string;
  requests: number;
  tokens: number;
  charge_micro: number;
}

export interface AdminModelTelemetry {
  total_requests: number;
  success_rate_bps: number;
  total_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
  cache_hit_bps: number;
  avg_rpm: number;
  avg_tpm: number;
  avg_latency_ms: number;
  avg_ttft_ms: number;
  avg_tps: number;
  daily: ModelTelemetryDaily[];
  top_models: ModelTelemetryTopModel[];
  top_users: ModelTelemetryTopUser[];
  trend?: UsageTrend;
}

export interface LogsDrilldown {
  id: number;
  days?: number;
  from?: string;
  until?: string;
  bucket?: "hour" | "day";
  modelId?: string;
  userId?: string;
  providerId?: string;
  status?: string;
  errorCode?: string;
}

export type LogsDrilldownInput = Omit<LogsDrilldown, "id">;

/** Build an exact half-open drilldown for Request Logs from a telemetry range. */
export function telemetryDrilldown(
  range: { from: string; until: string },
  extra: Pick<LogsDrilldownInput, "modelId" | "userId" | "bucket"> = {},
): LogsDrilldownInput {
  const out: LogsDrilldownInput = { from: range.from, until: range.until };
  if (extra.bucket) out.bucket = extra.bucket;
  if (extra.modelId) out.modelId = extra.modelId;
  if (extra.userId) out.userId = extra.userId;
  return out;
}

export function formatCount(value: number | undefined | null): string {
  const safe = Number.isFinite(Number(value)) ? Number(value) : 0;
  return safe.toLocaleString();
}

export function formatBps(bps: number | undefined | null): string {
  const safe = Number.isFinite(Number(bps)) ? Number(bps) : 0;
  return `${(safe / 100).toFixed(1)}%`;
}

export function formatNullableBps(bps: number | undefined | null): string {
  if (bps === null || bps === undefined || !Number.isFinite(Number(bps))) return "--";
  return formatBps(bps);
}

export function formatDecimal(value: number | undefined | null, digits = 1): string {
  const safe = Number.isFinite(Number(value)) ? Number(value) : 0;
  return safe.toFixed(digits);
}

export function successTone(bps: number | undefined | null): "healthy" | "warning" | "danger" {
  const safe = Number.isFinite(Number(bps)) ? Number(bps) : 0;
  if (safe >= 9900) return "healthy";
  if (safe >= 9500) return "warning";
  return "danger";
}
