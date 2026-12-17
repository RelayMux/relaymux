import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { chartToneColor } from "./chart-tones";

export interface MiniSparklineProps {
  values: Array<number | null | undefined>;
  tone?: "accent" | "healthy" | "warning" | "danger";
  width?: number;
  height?: number;
  ariaLabel?: string;
  className?: string;
}

function finiteSample(value: number | null | undefined): number | null {
  return typeof value === "number" && Number.isFinite(value) ? Math.max(0, value) : null;
}

export function MiniSparkline({
  values,
  tone = "accent",
  width = 96,
  height = 28,
  ariaLabel,
  className,
}: MiniSparklineProps) {
  const { t } = useI18n();
  const count = Math.min(24, values.length);
  const buckets: Array<number | null> = Array.from({ length: count }, (_, idx) => {
    if (values.length <= 24) return finiteSample(values[idx]);
    const start = Math.floor((idx * values.length) / 24);
    const end = Math.max(start + 1, Math.floor(((idx + 1) * values.length) / 24));
    const slice = values
      .slice(start, end)
      .map(finiteSample)
      .filter((value): value is number => value !== null);
    if (slice.length === 0) return null;
    return slice.reduce((sum, value) => sum + value, 0) / slice.length;
  });
  const measured = buckets
    .map((value, idx) => ({ value, idx }))
    .filter((entry): entry is { value: number; idx: number } => entry.value !== null);
  const max = Math.max(1, ...measured.map((entry) => entry.value));
  const gap = count > 16 ? 1 : 1.5;
  const barWidth = count > 0 ? Math.max(1, (width - gap * (count - 1)) / count) : width;
  const label = ariaLabel ?? t("charts.sparklineAria");

  if (count === 0 || measured.length === 0) {
    return (
      <svg
        width={width}
        height={height}
        viewBox={`0 0 ${width} ${height}`}
        role="img"
        aria-label={label}
        className={cn("shrink-0", className)}
      >
        <line
          x1="0"
          y1={height - 1}
          x2={width}
          y2={height - 1}
          strokeWidth="1"
          style={{ stroke: "var(--color-border-2)" }}
        />
      </svg>
    );
  }

  if (measured.length === 1) {
    const { value, idx } = measured[0];
    const radius = Math.max(1.5, Math.min(2.5, height / 6));
    const y = height - Math.max(radius + 1, (value / max) * (height - radius - 1));
    const cx = idx * (barWidth + gap) + barWidth / 2;
    return (
      <svg
        width={width}
        height={height}
        viewBox={`0 0 ${width} ${height}`}
        role="img"
        aria-label={label}
        className={cn("shrink-0 overflow-visible", className)}
      >
        <circle cx={cx} cy={y} r={radius} style={{ fill: chartToneColor(tone) }} />
      </svg>
    );
  }

  return (
    <svg
      width={width}
      height={height}
      viewBox={`0 0 ${width} ${height}`}
      role="img"
      aria-label={label}
      className={cn("shrink-0 overflow-visible", className)}
    >
      {buckets.map((value, idx) => {
        if (value === null) return null;
        const barHeight = value <= 0 ? 1.5 : Math.max(1.5, (value / max) * (height - 1));
        return (
          <rect
            key={idx}
            x={idx * (barWidth + gap)}
            y={height - barHeight}
            width={barWidth}
            height={barHeight}
            rx={barWidth > 3 ? 1 : 0.5}
            style={{ fill: chartToneColor(tone) }}
          />
        );
      })}
    </svg>
  );
}
