export type UsageBucketSize = "hour" | "day";

export interface UsageWindow {
  from: string;
  until: string;
  bucket: UsageBucketSize;
  /** Frontend-only rolling preset marker; never sent in API queries. */
  presetDays?: number;
}

export interface UsageMetrics {
  requests: number;
  errors: number;
  input_tokens: number;
  output_tokens: number;
  charge_micro: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
  cache_hit_bps: number | null;
  duration_p50_ms: number | null;
  duration_p95_ms: number | null;
  duration_samples: number;
  ttft_p50_ms: number | null;
  ttft_p95_ms: number | null;
  ttft_samples: number;
  output_tps: number | null;
  output_tps_samples: number;
  async_requests: number;
  async_errors: number;
  async_duration_p95_ms: number | null;
}

export interface UsageBucket extends UsageMetrics {
  start: string;
  end: string;
}

export interface UsageTrend extends UsageWindow {
  summary: UsageMetrics;
  buckets: UsageBucket[];
}

export interface UsageTpsRow {
  is_stream?: boolean | null;
  status_code?: number | null;
  error_code?: string | null;
  ttft_ms?: number | null;
  duration_ms?: number | null;
  output_tokens?: number | null;
  reasoning_tokens?: number | null;
}

export function usageWindowQuery(window: UsageWindow): URLSearchParams {
  const params = new URLSearchParams();
  params.set("from", window.from);
  params.set("until", window.until);
  params.set("bucket", window.bucket);
  return params;
}

function toUtcSecondIso(ms: number): string {
  return new Date(ms).toISOString().replace(/\.\d{3}Z$/, "Z");
}

/** Rolling half-open window [from, until) with `now` floored to a whole second. */
export function rollingUsageWindow(
  days: number,
  bucket: UsageBucketSize,
  now: Date = new Date(),
): UsageWindow {
  const safeDays = Number.isFinite(days) && days >= 1 ? Math.floor(days) : 1;
  const nowMs = now.getTime();
  const baseMs = Number.isFinite(nowMs) ? nowMs : Date.now();
  const untilMs = Math.floor(baseMs / 1000) * 1000;
  const fromMs = untilMs - safeDays * 86_400_000;
  return {
    from: toUtcSecondIso(fromMs),
    until: toUtcSecondIso(untilMs),
    bucket,
    presetDays: safeDays,
  };
}

/**
 * Per-request generation speed for measured streaming generation rows.
 * Matches backend eligibility: 2xx success with exact empty `error_code`,
 * positive measured TTFT, `duration > TTFT`, and positive generated tokens
 * (`output_tokens + reasoning_tokens`).
 */
export function requestOutputTps(row: UsageTpsRow): number | null {
  if (row.is_stream !== true) return null;
  if (
    typeof row.status_code !== "number" ||
    !Number.isFinite(row.status_code) ||
    row.status_code < 200 ||
    row.status_code >= 300
  ) {
    return null;
  }
  if (row.error_code !== "") return null;
  const ttft = row.ttft_ms;
  if (typeof ttft !== "number" || !Number.isFinite(ttft) || ttft <= 0) return null;
  const duration = row.duration_ms;
  if (
    typeof duration !== "number" ||
    !Number.isFinite(duration) ||
    duration <= ttft
  ) {
    return null;
  }
  const outputRaw = row.output_tokens;
  if (
    outputRaw != null &&
    (typeof outputRaw !== "number" || !Number.isFinite(outputRaw) || outputRaw < 0)
  ) {
    return null;
  }
  const reasoningRaw = row.reasoning_tokens;
  if (
    reasoningRaw != null &&
    (typeof reasoningRaw !== "number" ||
      !Number.isFinite(reasoningRaw) ||
      reasoningRaw < 0)
  ) {
    return null;
  }
  const totalTokens = (outputRaw ?? 0) + (reasoningRaw ?? 0);
  if (totalTokens <= 0) {
    return null;
  }
  return totalTokens / ((duration - ttft) / 1000);
}

function trimDecimal(value: number, digits: number): string {
  return Number(value.toFixed(digits)).toString();
}

export function formatUsageDuration(ms: number | null | undefined): string {
  if (ms == null || !Number.isFinite(ms) || ms < 0) return "--";
  if (ms < 1000) {
    const rounded = Math.round(ms);
    if (rounded < 1000) return `${rounded} ms`;
    return `${trimDecimal(rounded / 1000, 2)} s`;
  }
  if (ms < 60_000) {
    const seconds = Number((ms / 1000).toFixed(2));
    if (seconds >= 60) return `${trimDecimal(ms / 60_000, 1)} min`;
    return `${seconds} s`;
  }
  return `${trimDecimal(ms / 60_000, 1)} min`;
}

export function formatOutputTps(value: number | null | undefined): string {
  if (value == null || !Number.isFinite(value) || value < 0) return "--";
  const rounded = value >= 100 ? String(Math.round(value)) : trimDecimal(value, 1);
  return `${rounded} Tok/s`;
}
