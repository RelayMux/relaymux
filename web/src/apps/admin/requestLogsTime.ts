import type { LogsDrilldown } from "./telemetry";

export interface LogsRangeState {
  days: number;
  dateFrom: string;
  dateTo: string;
  timeFrom: string;
  timeTo: string;
  exactFrom?: string;
  exactUntil?: string;
}

export interface LogsTimeQuery {
  from?: string;
  to?: string;
  until?: string;
  days?: string;
}

const DATE_ONLY_RE = /^\d{4}-\d{2}-\d{2}$/;

export function isDateOnly(value: string): boolean {
  return DATE_ONLY_RE.test(value);
}

export function utcDatePart(value: string): string {
  if (!value) return "";
  if (isDateOnly(value)) return value;
  const parsed = new Date(value);
  if (Number.isNaN(parsed.getTime())) return value.slice(0, 10);
  return parsed.toISOString().slice(0, 10);
}

export function utcTimePart(value: string): string {
  if (!value || isDateOnly(value)) return "";
  const parsed = new Date(value);
  if (Number.isNaN(parsed.getTime())) return "";
  return parsed.toISOString().slice(11, 19);
}

export function normalizeTimeInput(value: string): string {
  const parts = value.split(":");
  if (parts.length < 2) return "00:00:00";
  const hours = (parts[0] ?? "00").padStart(2, "0");
  const minutes = (parts[1] ?? "00").padStart(2, "0");
  const seconds = (parts[2] ?? "00").split(".")[0].padStart(2, "0");
  return `${hours}:${minutes}:${seconds}`;
}

function utcInstant(date: string, time: string): string {
  return `${date}T${normalizeTimeInput(time)}Z`;
}

function lowerBoundMs(value: string): number {
  if (isDateOnly(value)) return Date.parse(`${value}T00:00:00Z`);
  return Date.parse(value);
}

function upperBoundMs(query: LogsTimeQuery): number | null {
  if (query.until) {
    const parsed = Date.parse(query.until);
    return Number.isFinite(parsed) ? parsed : null;
  }
  if (query.to) {
    if (!isDateOnly(query.to)) {
      const parsed = Date.parse(query.to);
      return Number.isFinite(parsed) ? parsed : null;
    }
    const parsed = Date.parse(`${query.to}T00:00:00Z`);
    return Number.isFinite(parsed) ? parsed + 86_400_000 : null;
  }
  return null;
}

export function initialLogsRange(preset?: LogsDrilldown | null): LogsRangeState {
  const exact = Boolean(preset?.from && preset?.until && !isDateOnly(preset.until));
  return {
    days: preset?.days ?? 7,
    dateFrom: preset?.from ? utcDatePart(preset.from) : "",
    dateTo: preset?.until ? utcDatePart(preset.until) : "",
    timeFrom: preset?.from ? utcTimePart(preset.from) : "",
    timeTo: preset?.until ? utcTimePart(preset.until) : "",
    ...(exact ? { exactFrom: preset?.from, exactUntil: preset?.until } : {}),
  };
}

export function hasRangeSelection(range: LogsRangeState): boolean {
  return Boolean(
    range.exactFrom ||
      range.exactUntil ||
      range.dateFrom ||
      range.dateTo ||
      range.timeFrom ||
      range.timeTo,
  );
}

export function logsTimeQuery(range: LogsRangeState): {
  query: LogsTimeQuery;
  invalid: boolean;
  custom: boolean;
} {
  if (range.exactFrom && range.exactUntil) {
    return {
      query: { from: range.exactFrom, until: range.exactUntil },
      invalid: false,
      custom: true,
    };
  }
  const custom = Boolean(range.dateFrom || range.dateTo);
  if (!custom) {
    return { query: { days: String(range.days) }, invalid: false, custom: false };
  }
  const from = range.dateFrom
    ? range.timeFrom
      ? utcInstant(range.dateFrom, range.timeFrom)
      : range.dateFrom
    : undefined;
  // `until` is only sent with `from`; an end-only time filter falls back to
  // the legacy upper-bound `to` parameter to keep date-only behavior intact.
  const until =
    from && range.dateTo && range.timeTo
      ? utcInstant(range.dateTo, range.timeTo)
      : undefined;
  const to = range.dateTo
    ? range.timeTo && !from
      ? utcInstant(range.dateTo, range.timeTo)
      : !range.timeTo
        ? range.dateTo
        : undefined
    : undefined;
  const query: LogsTimeQuery = {};
  if (from) query.from = from;
  if (to) query.to = to;
  if (until) query.until = until;
  let invalid = false;
  if (from) {
    const start = lowerBoundMs(from);
    const end = upperBoundMs(query);
    if (!Number.isFinite(start) || (end !== null && start >= end)) invalid = true;
  }
  return { query, invalid, custom: true };
}

export function logsRangeSummary(range: LogsRangeState): string {
  if (range.exactFrom && range.exactUntil) {
    return `${range.exactFrom} → ${range.exactUntil}`;
  }
  const { query, custom } = logsTimeQuery(range);
  if (!custom) return "";
  const start = query.from ?? "--";
  const end = query.until ?? query.to ?? "--";
  return `${start} → ${end}`;
}
