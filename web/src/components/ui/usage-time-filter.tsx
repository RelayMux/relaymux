import { useEffect, useState } from "react";
import { useUsageText } from "@/i18n/usage";
import {
  rollingUsageWindow,
  type UsageBucketSize,
  type UsageWindow,
} from "@/lib/usage-trend";
import { Button } from "./button";
import { Input } from "./input";

export interface UsageTimeFilterProps {
  value: UsageWindow;
  onChange: (value: UsageWindow) => void;
  prefix: string;
  daysOptions?: number[];
}

const DEFAULT_DAYS_OPTIONS = [1, 7, 30, 90];
const MAX_HOURLY_SPAN_MS = 168 * 60 * 60 * 1000;
const DATETIME_RE = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2}))?$/;

function bucketForDays(days: number): UsageBucketSize {
  return days === 1 ? "hour" : "day";
}

function toUtcInput(iso: string): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "";
  return date.toISOString().slice(0, 19);
}

function parseUtcInput(raw: string): string | null {
  const match = DATETIME_RE.exec(raw.trim());
  if (!match) return null;
  const year = Number(match[1]);
  const month = Number(match[2]);
  const day = Number(match[3]);
  const hour = Number(match[4]);
  const minute = Number(match[5]);
  const second = Number(match[6] ?? "0");
  const date = new Date(Date.UTC(year, month - 1, day, hour, minute, second));
  if (
    date.getUTCFullYear() !== year ||
    date.getUTCMonth() !== month - 1 ||
    date.getUTCDate() !== day ||
    date.getUTCHours() !== hour ||
    date.getUTCMinutes() !== minute ||
    date.getUTCSeconds() !== second
  ) {
    return null;
  }
  return date.toISOString().replace(/\.\d{3}Z$/, "Z");
}

function parseMs(iso: string): number | null {
  const ms = new Date(iso).getTime();
  return Number.isFinite(ms) ? ms : null;
}

interface DraftRange {
  from: string;
  until: string;
  span: number;
}

export function UsageTimeFilter({
  value,
  onChange,
  prefix,
  daysOptions = DEFAULT_DAYS_OPTIONS,
}: UsageTimeFilterProps) {
  const u = useUsageText();
  const [draftFrom, setDraftFrom] = useState(() => toUtcInput(value.from));
  const [draftUntil, setDraftUntil] = useState(() => toUtcInput(value.until));
  const [draftBucket, setDraftBucket] = useState<UsageBucketSize>(value.bucket);
  const [error, setError] = useState("");

  useEffect(() => {
    setDraftFrom(toUtcInput(value.from));
    setDraftUntil(toUtcInput(value.until));
  }, [value.from, value.until]);

  useEffect(() => {
    setDraftBucket(value.bucket);
  }, [value.bucket]);

  const fromMs = parseMs(value.from);
  const untilMs = parseMs(value.until);
  const spanMs = fromMs !== null && untilMs !== null && untilMs > fromMs ? untilMs - fromMs : null;

  function resolveDraftRange(): DraftRange | null {
    const from = parseUtcInput(draftFrom);
    const until = parseUtcInput(draftUntil);
    if (!from || !until) return null;
    const fromValue = parseMs(from);
    const untilValue = parseMs(until);
    if (fromValue === null || untilValue === null || untilValue <= fromValue) return null;
    return { from, until, span: untilValue - fromValue };
  }

  function applyPreset(days: number) {
    const next = rollingUsageWindow(days, bucketForDays(days));
    setError("");
    setDraftBucket(next.bucket);
    setDraftFrom(toUtcInput(next.from));
    setDraftUntil(toUtcInput(next.until));
    onChange(next);
  }

  function applyBucket(bucket: UsageBucketSize) {
    if (bucket === value.bucket) {
      setDraftBucket(bucket);
      setError("");
      return;
    }
    if (bucket === "hour") {
      const draftRange = resolveDraftRange();
      let bounds: { from: string; until: string } | null = null;
      if (draftRange) {
        if (draftRange.span > MAX_HOURLY_SPAN_MS) {
          setError(u("usage.filterErrorHourlyCap"));
          return;
        }
        bounds = draftRange;
      } else if (spanMs !== null && spanMs <= MAX_HOURLY_SPAN_MS) {
        bounds = { from: value.from, until: value.until };
      } else {
        setError(u("usage.filterErrorHourlyCap"));
        return;
      }
      setDraftBucket("hour");
      setError("");
      setDraftFrom(toUtcInput(bounds.from));
      setDraftUntil(toUtcInput(bounds.until));
      const next: UsageWindow = { from: bounds.from, until: bounds.until, bucket: "hour" };
      const sameRange =
        parseMs(bounds.from) === fromMs && parseMs(bounds.until) === untilMs;
      if (sameRange && value.presetDays !== undefined) next.presetDays = value.presetDays;
      onChange(next);
      return;
    }
    setDraftBucket("day");
    setError("");
    onChange({ ...value, bucket: "day" });
  }

  function applyExplicit() {
    const fromRaw = draftFrom.trim();
    const untilRaw = draftUntil.trim();
    if (!fromRaw || !untilRaw) {
      setError(u("usage.filterErrorRequired"));
      return;
    }
    const from = parseUtcInput(fromRaw);
    const until = parseUtcInput(untilRaw);
    if (!from || !until) {
      setError(u("usage.filterErrorInvalid"));
      return;
    }
    const nextFromMs = parseMs(from);
    const nextUntilMs = parseMs(until);
    if (nextFromMs === null || nextUntilMs === null) {
      setError(u("usage.filterErrorInvalid"));
      return;
    }
    if (nextUntilMs <= nextFromMs) {
      setError(u("usage.filterErrorOrder"));
      return;
    }
    if (draftBucket === "hour" && nextUntilMs - nextFromMs > MAX_HOURLY_SPAN_MS) {
      setError(u("usage.filterErrorHourlyCap"));
      return;
    }
    setError("");
    setDraftFrom(toUtcInput(from));
    setDraftUntil(toUtcInput(until));
    onChange({ from, until, bucket: draftBucket });
  }

  function clearRange() {
    const days = daysOptions[0] ?? 1;
    const next = rollingUsageWindow(days, bucketForDays(days));
    setError("");
    setDraftBucket(next.bucket);
    setDraftFrom(toUtcInput(next.from));
    setDraftUntil(toUtcInput(next.until));
    onChange(next);
  }

  const presetsLabelId = `${prefix}-presets-label`;
  const bucketLabelId = `${prefix}-bucket-label`;
  // Admin telemetry host tests still anchor on the legacy date test IDs; Portal
  // renders its own legacy date-only inputs, so avoid duplicate test IDs there.
  const legacyDateTestIdPrefix = prefix === "telemetry" ? `${prefix}-date` : null;

  return (
    <div className="space-y-3">
      <div className="flex flex-col gap-3 rounded-arco-medium bg-arco-fill-1 px-3 py-2.5 lg:flex-row lg:items-center lg:justify-between">
        <div className="flex min-w-0 flex-col gap-1.5 sm:flex-row sm:items-center sm:gap-2">
          <span id={presetsLabelId} className="shrink-0 text-[12px] font-medium text-arco-text-2">
            {u("usage.filterPresets")}
          </span>
          <div
            role="group"
            aria-labelledby={presetsLabelId}
            className="flex flex-wrap items-center gap-1.5"
          >
            {daysOptions.map((days) => {
              const active = spanMs !== null && spanMs === days * 86_400_000;
              const label =
                days === 1
                  ? u("usage.filterPreset24h")
                  : u("usage.filterPresetDays").replace("{days}", String(days));
              return (
                <Button
                  key={days}
                  size="sm"
                  variant={active ? "primary" : "secondary"}
                  className="h-7 px-2.5 text-[12px]"
                  aria-pressed={active}
                  data-testid={`${prefix}-preset-${days}`}
                  onClick={() => applyPreset(days)}
                >
                  {label}
                </Button>
              );
            })}
          </div>
        </div>
        <div className="flex min-w-0 flex-col gap-1.5 sm:flex-row sm:items-center sm:gap-2">
          <span id={bucketLabelId} className="shrink-0 text-[12px] font-medium text-arco-text-2">
            {u("usage.filterBucket")}
          </span>
          <div
            role="group"
            aria-labelledby={bucketLabelId}
            className="flex flex-wrap items-center gap-1.5"
          >
            {(["hour", "day"] as UsageBucketSize[]).map((bucket) => {
              const active = draftBucket === bucket;
              return (
                <Button
                  key={bucket}
                  size="sm"
                  variant={active ? "primary" : "secondary"}
                  className="h-7 px-2.5 text-[12px]"
                  aria-pressed={active}
                  data-testid={`${prefix}-bucket-${bucket}`}
                  onClick={() => applyBucket(bucket)}
                >
                  {bucket === "hour" ? u("usage.filterBucketHour") : u("usage.filterBucketDay")}
                </Button>
              );
            })}
          </div>
        </div>
      </div>

      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] lg:items-end">
        <div
          data-testid={legacyDateTestIdPrefix ? `${legacyDateTestIdPrefix}-from` : undefined}
          className="min-w-0"
        >
          <Input
            id={`${prefix}-from`}
            type="datetime-local"
            step={1}
            label={u("usage.filterFrom")}
            data-testid={`${prefix}-from`}
            value={draftFrom}
            onChange={(event) => {
              setDraftFrom(event.target.value);
              setError("");
            }}
            className="tabular-mono"
            containerClassName="min-w-0"
          />
        </div>
        <div
          data-testid={legacyDateTestIdPrefix ? `${legacyDateTestIdPrefix}-to` : undefined}
          className="min-w-0"
        >
          <Input
            id={`${prefix}-until`}
            type="datetime-local"
            step={1}
            label={u("usage.filterUntil")}
            data-testid={`${prefix}-until`}
            value={draftUntil}
            onChange={(event) => {
              setDraftUntil(event.target.value);
              setError("");
            }}
            className="tabular-mono"
            containerClassName="min-w-0"
          />
        </div>
        <div className="flex flex-wrap items-center gap-2 sm:col-span-2 lg:col-span-1 lg:justify-end">
          <Button
            variant="primary"
            data-testid={`${prefix}-apply`}
            onClick={applyExplicit}
          >
            {u("usage.filterApply")}
          </Button>
          <Button
            variant="ghost"
            data-testid={`${prefix}-clear`}
            onClick={clearRange}
          >
            {u("usage.filterClear")}
          </Button>
        </div>
      </div>

      {error ? (
        <div
          role="alert"
          data-testid={`${prefix}-error`}
          className="rounded-arco-medium border border-arco-danger-light-4 bg-arco-danger-light-1 px-3 py-2 text-[12px] leading-5 text-arco-danger-6"
        >
          {error}
        </div>
      ) : null}

      <p className="text-[12px] leading-5 text-arco-text-3">{u("usage.filterHint")}</p>
    </div>
  );
}
