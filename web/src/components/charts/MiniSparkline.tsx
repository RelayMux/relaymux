import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { TONE_FILL } from "./chart-tones";

export interface MiniSparklineProps {
  values: number[];
  tone?: "accent" | "healthy" | "warning" | "danger";
  width?: number;
  height?: number;
  ariaLabel?: string;
  className?: string;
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
  const finiteValues = values.map((value) => (Number.isFinite(value) ? Math.max(0, value) : 0));
  const count = Math.min(24, finiteValues.length);
  const buckets = Array.from({ length: count }, (_, idx) => {
    if (finiteValues.length <= 24) return finiteValues[idx] ?? 0;
    const start = Math.floor((idx * finiteValues.length) / 24);
    const end = Math.max(start + 1, Math.floor(((idx + 1) * finiteValues.length) / 24));
    const slice = finiteValues.slice(start, end);
    return slice.reduce((sum, value) => sum + value, 0) / slice.length;
  });
  const max = Math.max(1, ...buckets);
  const gap = count > 16 ? 1 : 1.5;
  const barWidth = count > 0 ? Math.max(1, (width - gap * (count - 1)) / count) : width;
  const label = ariaLabel ?? t("charts.sparklineAria");

  if (count === 0) {
    return (
      <svg
        width={width}
        height={height}
        viewBox={`0 0 ${width} ${height}`}
        role="img"
        aria-label={label}
        className={cn("shrink-0", className)}
      >
        <line x1="0" y1={height - 1} x2={width} y2={height - 1} strokeWidth="1" className="stroke-hairline" />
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
        const barHeight = value <= 0 ? 1 : Math.max(1.5, (value / max) * (height - 1));
        return (
          <rect
            key={idx}
            x={idx * (barWidth + gap)}
            y={height - barHeight}
            width={barWidth}
            height={barHeight}
            rx={barWidth > 3 ? 1 : 0.5}
            className={value <= 0 ? "fill-hairline" : TONE_FILL[tone]}
          />
        );
      })}
    </svg>
  );
}
