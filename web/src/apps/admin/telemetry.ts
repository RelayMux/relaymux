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
}

export interface TelemetryWindow {
  days: number;
  from: string;
  to: string;
}

export interface LogsDrilldown {
  id: number;
  days?: number;
  from?: string;
  to?: string;
  modelId?: string;
  userId?: string;
}

export type LogsDrilldownInput = Omit<LogsDrilldown, "id">;

export const TELEMETRY_DAY_PRESETS = [7, 30, 90] as const;
export const DEFAULT_TELEMETRY_DAYS = 7;

export function telemetryQueryString(window: TelemetryWindow): string {
  const params = new URLSearchParams();
  if (window.from || window.to) {
    if (window.from) params.set("from", window.from);
    if (window.to) params.set("to", window.to);
  } else {
    params.set("days", String(window.days));
  }
  return params.toString();
}

export function telemetryDrilldown(
  window: TelemetryWindow,
  extra: Pick<LogsDrilldownInput, "modelId" | "userId">,
): LogsDrilldownInput {
  const base: LogsDrilldownInput = { days: window.days };
  if (window.from || window.to) {
    if (window.from) base.from = window.from;
    if (window.to) base.to = window.to;
  }
  if (extra.modelId) base.modelId = extra.modelId;
  if (extra.userId) base.userId = extra.userId;
  return base;
}

export function telemetryWindowInvalid(window: TelemetryWindow): boolean {
  return Boolean(window.from && window.to && window.from > window.to);
}

export function formatCount(value: number | undefined | null): string {
  const safe = Number.isFinite(Number(value)) ? Number(value) : 0;
  return safe.toLocaleString();
}

export function formatBps(bps: number | undefined | null): string {
  const safe = Number.isFinite(Number(bps)) ? Number(bps) : 0;
  return `${(safe / 100).toFixed(1)}%`;
}

export function formatLatencyMs(ms: number | undefined | null): string {
  const safe = Number.isFinite(Number(ms)) ? Number(ms) : 0;
  return `${Math.round(safe).toLocaleString()} ms`;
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
