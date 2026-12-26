export const SPARKLINE_MAX_BPS = 10_000;
export const SPARKLINE_MAX_BUCKETS = 24;
export const SPARKLINE_MIN_BAR_HEIGHT = 2;
export const SPARKLINE_EMPTY_STUB_HEIGHT = 2;

export type SparklineBucketTone = "healthy" | "warning" | "danger" | "empty";

export type SparklineWindowDescriptor =
  | { key: "sparkline.lastHour" }
  | { key: "sparkline.hoursAgo"; count: number };

export interface TooltipClampInput {
  anchorLeft: number;
  anchorTop: number;
  anchorWidth: number;
  anchorHeight: number;
  tooltipWidth: number;
  tooltipHeight: number;
  viewportWidth: number;
  viewportHeight: number;
  gap?: number;
  margin?: number;
}

export interface TooltipPosition {
  left: number;
  top: number;
}

function clampBps(value: number | null | undefined): number | null {
  if (typeof value !== "number" || !Number.isFinite(value)) return null;
  return Math.min(SPARKLINE_MAX_BPS, Math.max(0, value));
}

export function normalizeSparklineBuckets(
  values: ReadonlyArray<number | null | undefined>,
  maxBuckets = SPARKLINE_MAX_BUCKETS,
): Array<number | null> {
  if (!Array.isArray(values) || !Number.isFinite(maxBuckets) || maxBuckets <= 0) {
    return [];
  }
  const limit = Math.floor(maxBuckets);
  if (values.length <= limit) {
    return values.map(clampBps);
  }
  return Array.from({ length: limit }, (_, idx) => {
    const start = Math.floor((idx * values.length) / limit);
    const end = Math.max(start + 1, Math.floor(((idx + 1) * values.length) / limit));
    let sum = 0;
    let samples = 0;
    for (let i = start; i < end; i += 1) {
      const sample = clampBps(values[i]);
      if (sample !== null) {
        sum += sample;
        samples += 1;
      }
    }
    return samples === 0 ? null : clampBps(sum / samples);
  });
}

export function sparklineBucketTone(
  bps: number | null | undefined,
): SparklineBucketTone {
  const sample = clampBps(bps);
  if (sample === null) return "empty";
  if (sample >= 9900) return "healthy";
  if (sample >= 9500) return "warning";
  return "danger";
}

export function sparklineBarHeight(
  bps: number | null | undefined,
  plotHeight: number,
): number {
  const safeHeight =
    typeof plotHeight === "number" && Number.isFinite(plotHeight)
      ? Math.max(0, plotHeight)
      : 0;
  if (safeHeight === 0) return 0;
  const sample = clampBps(bps);
  if (sample === null) {
    return Math.min(SPARKLINE_EMPTY_STUB_HEIGHT, safeHeight);
  }
  const scaled = (sample / SPARKLINE_MAX_BPS) * safeHeight;
  const minBar = Math.min(SPARKLINE_MIN_BAR_HEIGHT, safeHeight);
  return Math.min(safeHeight, Math.max(minBar, scaled));
}

export function formatSparklinePercent(bps: number | null | undefined): string {
  const sample = clampBps(bps);
  if (sample === null) return "—";
  return `${(sample / 100).toFixed(1)}%`;
}

export function sparklineWindowKey(
  index: number,
  total: number,
): SparklineWindowDescriptor {
  const safeTotal =
    typeof total === "number" && Number.isFinite(total)
      ? Math.max(1, Math.floor(total))
      : 1;
  const safeIndex =
    typeof index === "number" && Number.isFinite(index)
      ? Math.min(safeTotal - 1, Math.max(0, Math.floor(index)))
      : safeTotal - 1;
  if (safeIndex === safeTotal - 1) {
    return { key: "sparkline.lastHour" };
  }
  return { key: "sparkline.hoursAgo", count: safeTotal - safeIndex };
}

export function clampTooltipPosition({
  anchorLeft,
  anchorTop,
  anchorWidth,
  anchorHeight,
  tooltipWidth,
  tooltipHeight,
  viewportWidth,
  viewportHeight,
  gap = 8,
  margin = 8,
}: TooltipClampInput): TooltipPosition {
  const maxLeft = Math.max(margin, viewportWidth - tooltipWidth - margin);
  const desiredLeft = anchorLeft + anchorWidth / 2 - tooltipWidth / 2;
  const left = Math.min(maxLeft, Math.max(margin, desiredLeft));

  const aboveTop = anchorTop - tooltipHeight - gap;
  const belowTop = anchorTop + anchorHeight + gap;
  const maxTop = Math.max(margin, viewportHeight - tooltipHeight - margin);
  const top = aboveTop >= margin ? Math.min(aboveTop, maxTop) : Math.min(belowTop, maxTop);

  return { left: Math.round(left), top: Math.round(top) };
}
