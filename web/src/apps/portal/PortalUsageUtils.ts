import {
  formatUsageDuration,
  requestOutputTps,
  type UsageBucketSize,
  type UsageWindow,
} from "@/lib/usage-trend";
import type { PortalUsageRow } from "./types";

const DATE_ONLY_RE = /^\d{4}-\d{2}-\d{2}$/;
const DAY_MS = 86_400_000;

export interface PortalUsageBucketRange {
  start: string;
  end: string;
}

export interface PortalUsageLogQuery {
  window: UsageWindow;
  bucketRange: PortalUsageBucketRange | null;
  dateFrom: string;
  dateTo: string;
  model: string;
  apiKeyId: string;
  status: string;
  limit: number;
  offset: number;
}

function utcDayStartMs(value: string): number | null {
  if (!DATE_ONLY_RE.test(value)) return null;
  const ms = Date.parse(`${value}T00:00:00Z`);
  if (!Number.isFinite(ms)) return null;
  return new Date(ms).toISOString().slice(0, 10) === value ? ms : null;
}

function toIsoSecond(ms: number): string {
  return new Date(ms).toISOString().replace(/\.\d{3}Z$/, "Z");
}

/**
 * Mirrors legacy date-only bounds: start is 00:00:00 UTC of `from`, while the
 * inclusive `to` date ends at the next UTC midnight (half-open end).
 */
export function dateOnlyWindowBounds(
  dateFrom: string,
  dateTo: string,
  now: Date = new Date(),
): { from: string; until: string } | null {
  const fromMs = dateFrom ? utcDayStartMs(dateFrom) : null;
  const toMs = dateTo ? utcDayStartMs(dateTo) : null;
  if (dateFrom && fromMs === null) return null;
  if (dateTo && toMs === null) return null;
  if (fromMs !== null && toMs !== null) {
    return { from: toIsoSecond(fromMs), until: toIsoSecond(toMs + DAY_MS) };
  }
  if (fromMs !== null) {
    const nowSecond = Math.floor(now.getTime() / 1000) * 1000;
    const untilMs = nowSecond > fromMs ? nowSecond : fromMs + DAY_MS;
    return { from: toIsoSecond(fromMs), until: toIsoSecond(untilMs) };
  }
  if (toMs !== null) {
    return { from: toIsoSecond(toMs), until: toIsoSecond(toMs + DAY_MS) };
  }
  return null;
}

export function dateOnlyBucket(bounds: { from: string; until: string }): UsageBucketSize {
  const span = Date.parse(bounds.until) - Date.parse(bounds.from);
  return span <= DAY_MS ? "hour" : "day";
}

export function buildPortalUsageLogsParams(query: PortalUsageLogQuery): URLSearchParams {
  const params = new URLSearchParams({
    limit: String(query.limit),
    offset: String(query.offset),
  });
  if (query.bucketRange) {
    params.set("from", query.bucketRange.start);
    params.set("until", query.bucketRange.end);
  } else if (query.dateFrom && query.dateTo) {
    // Legacy Playwright contract: explicit calendar-day range stays date-only for logs.
    params.set("from", query.dateFrom);
    params.set("to", query.dateTo);
  } else {
    // Presets, explicit datetimes, and one-sided calendar-day filters share the
    // frozen explicit [from, until) window with the trend request.
    params.set("from", query.window.from);
    params.set("until", query.window.until);
  }
  const model = query.model.trim();
  if (model) params.set("model", model);
  if (query.apiKeyId) params.set("api_key_id", query.apiKeyId);
  if (query.status !== "all") params.set("status", query.status);
  return params;
}

export function formatUtcRange(start: string, end: string): string {
  const label = (value: string) => {
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return value;
    return `${date.toISOString().slice(0, 19).replace("T", " ")} UTC`;
  };
  return `${label(start)} – ${label(end)}`;
}

export function portalUsageTtftLabel(row: PortalUsageRow): string {
  if (row.is_stream !== true) return "--";
  const ms = row.ttft_ms;
  return typeof ms === "number" && Number.isFinite(ms) && ms > 0
    ? formatUsageDuration(ms)
    : "--";
}

export function portalUsageDurationLabel(row: PortalUsageRow): string {
  const ms = row.duration_ms;
  return typeof ms === "number" && Number.isFinite(ms) && ms > 0
    ? formatUsageDuration(ms)
    : "--";
}

export function isDefaultPortalUsageWindow(value: UsageWindow): boolean {
  if (value.bucket !== "hour") return false;
  const fromMs = Date.parse(value.from);
  const untilMs = Date.parse(value.until);
  return Number.isFinite(fromMs) && Number.isFinite(untilMs) && untilMs - fromMs === DAY_MS;
}

export function usageWindowPresetDays(value: UsageWindow): number | null {
  const raw = value.presetDays;
  return typeof raw === "number" && Number.isFinite(raw) && raw >= 1 ? Math.floor(raw) : null;
}

export const PORTAL_USAGE_CSV_COLUMNS = [
  "request_id",
  "created_at",
  "model_id",
  "protocol",
  "endpoint",
  "is_stream",
  "input_tokens",
  "output_tokens",
  "cached_input_tokens",
  "charge_micro",
  "funding_source",
  "wallet_debit_micro",
  "allowance_micro",
  "debt_micro",
  "ttft_ms",
  "duration_ms",
  "status_code",
  "error_code",
  "cache_write_tokens",
  "reasoning_tokens",
  "output_tps",
] as const;

type CsvColumn = (typeof PORTAL_USAGE_CSV_COLUMNS)[number];

export function csvCellValue(row: PortalUsageRow, column: CsvColumn): unknown {
  if (column === "cache_write_tokens") return row.cache_write_tokens ?? 0;
  if (column === "reasoning_tokens") return row.reasoning_tokens ?? 0;
  if (column === "output_tps") return requestOutputTps(row) ?? "";
  return row[column as keyof PortalUsageRow] ?? "";
}

export function csvTimestampSuffix(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value.replace(/[^0-9A-Za-z-]+/g, "_");
  return date.toISOString().slice(0, 19).replace(/[-:]/g, "").replace("T", "-");
}

export function exportPortalUsageCsv(rows: PortalUsageRow[], filename: string): void {
  const escapeCell = (value: unknown) => {
    const text = String(value ?? "");
    return /[",\n]/.test(text) ? `"${text.replace(/"/g, '""')}"` : text;
  };
  const lines = [
    PORTAL_USAGE_CSV_COLUMNS.join(","),
    ...rows.map((row) =>
      PORTAL_USAGE_CSV_COLUMNS.map((column) => escapeCell(csvCellValue(row, column))).join(","),
    ),
  ];
  const blobUrl = URL.createObjectURL(
    new Blob([lines.join("\n")], { type: "text/csv;charset=utf-8" }),
  );
  const anchor = document.createElement("a");
  anchor.href = blobUrl;
  anchor.download = filename;
  anchor.click();
  URL.revokeObjectURL(blobUrl);
}
