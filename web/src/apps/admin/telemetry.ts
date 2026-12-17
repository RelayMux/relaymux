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

export interface TelemetryDateBounds {
  from: string;
  to: string;
}

const DATE_ONLY_RE = /^(\d{4})-(\d{2})-(\d{2})$/;

function normalizeUtcDate(value: string): string | null {
  const match = DATE_ONLY_RE.exec(value);
  if (!match) return null;
  const year = Number(match[1]);
  const month = Number(match[2]);
  const day = Number(match[3]);
  const date = new Date(Date.UTC(year, month - 1, day));
  if (
    date.getUTCFullYear() !== year ||
    date.getUTCMonth() !== month - 1 ||
    date.getUTCDate() !== day
  ) {
    return null;
  }
  return value;
}

function shiftUtcDate(value: string, deltaDays: number): string | null {
  if (!normalizeUtcDate(value)) return null;
  const [year, month, day] = value.split("-").map(Number);
  const date = new Date(Date.UTC(year, month - 1, day + deltaDays));
  return date.toISOString().slice(0, 10);
}

function utcDateString(now: Date): string {
  return now.toISOString().slice(0, 10);
}

function normalizeDays(days: number): number {
  return Number.isFinite(days) && days >= 1 ? Math.floor(days) : DEFAULT_TELEMETRY_DAYS;
}

/**
 * Resolves the UTC calendar bounds that GET /admin/analytics/models actually
 * aggregates for this window (see parseModelAnalyticsQuery/parseUsageDateRange):
 * presets are UTC calendar days, to-only spans `days` UTC days ending on `to`,
 * from-only runs from `from` through today (or through `from` when it is in
 * the future), and explicit two-date windows are preserved verbatim.
 */
export function telemetryEffectiveBounds(
  window: TelemetryWindow,
  now: Date = new Date(),
): TelemetryDateBounds | null {
  const today = utcDateString(now);
  const hasFrom = Boolean(window.from);
  const hasTo = Boolean(window.to);
  if (!hasFrom && !hasTo) {
    const from = shiftUtcDate(today, -(normalizeDays(window.days) - 1));
    return from ? { from, to: today } : null;
  }
  if (hasFrom && hasTo) {
    return { from: window.from, to: window.to };
  }
  if (hasFrom) {
    if (!normalizeUtcDate(window.from)) return null;
    const to = window.from > today ? window.from : today;
    return { from: window.from, to };
  }
  if (!normalizeUtcDate(window.to)) return null;
  const from = shiftUtcDate(window.to, -(normalizeDays(window.days) - 1));
  return from ? { from, to: window.to } : null;
}

/**
 * Bounds for the loaded telemetry response. Prefer the server-returned daily
 * skeleton so drilldown always matches the currently displayed data even if
 * the UTC day rolls over mid-session.
 */
export function telemetryLoadedWindow(
  data: Pick<AdminModelTelemetry, "daily"> | null | undefined,
  window: TelemetryWindow,
  now: Date = new Date(),
): TelemetryWindow {
  if (window.from && window.to) {
    return { days: window.days, from: window.from, to: window.to };
  }
  const daily = data?.daily ?? [];
  const first = daily.length > 0 ? daily[0]?.day ?? "" : "";
  const last = daily.length > 0 ? daily[daily.length - 1]?.day ?? "" : "";
  if (normalizeUtcDate(first) && normalizeUtcDate(last) && first <= last) {
    return { days: window.days, from: first, to: last };
  }
  const bounds = telemetryEffectiveBounds(window, now);
  return bounds ? { days: window.days, from: bounds.from, to: bounds.to } : { ...window };
}

export function telemetryQueryString(window: TelemetryWindow): string {
  const params = new URLSearchParams();
  if (window.from) params.set("from", window.from);
  if (window.to) params.set("to", window.to);
  if (!window.from) {
    // Presets and to-only windows both resolve their lower UTC day from `days`.
    params.set("days", String(window.days));
  }
  return params.toString();
}

export function telemetryDrilldown(
  window: TelemetryWindow,
  extra: Pick<LogsDrilldownInput, "modelId" | "userId">,
  now: Date = new Date(),
): LogsDrilldownInput {
  const base: LogsDrilldownInput = { days: window.days };
  const bounds = telemetryEffectiveBounds(window, now);
  if (bounds) {
    base.from = bounds.from;
    base.to = bounds.to;
  } else if (window.from || window.to) {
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
