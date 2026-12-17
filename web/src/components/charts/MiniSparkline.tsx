import type { IBarChartSpec } from "@visactor/vchart";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import {
  resolveChartToneColor,
  useArcoThemeMode,
  useReducedMotion,
} from "./chart-runtime";
import { VChartPlot } from "./VChartPlot";

export interface MiniSparklineProps {
  values: Array<number | null | undefined>;
  tone?: "accent" | "healthy" | "warning" | "danger";
  width?: number;
  height?: number;
  ariaLabel?: string;
  className?: string;
}

function finiteSample(value: number | null | undefined): number | null {
  return typeof value === "number" && Number.isFinite(value)
    ? Math.max(0, value)
    : null;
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
  const themeMode = useArcoThemeMode();
  const reducedMotion = useReducedMotion();
  const input = Array.isArray(values) ? values : [];
  const count = Math.min(24, input.length);
  const buckets: Array<number | null> = Array.from({ length: count }, (_, idx) => {
    if (input.length <= 24) return finiteSample(input[idx]);
    const start = Math.floor((idx * input.length) / 24);
    const end = Math.max(start + 1, Math.floor(((idx + 1) * input.length) / 24));
    const slice = input
      .slice(start, end)
      .map(finiteSample)
      .filter((value): value is number => value !== null);
    if (slice.length === 0) return null;
    return slice.reduce((sum, value) => sum + value, 0) / slice.length;
  });
  const label = ariaLabel ?? t("charts.sparklineAria");
  const hasMeasured = buckets.some((value) => value !== null);

  if (count === 0 || !hasMeasured) {
    return (
      <div
        role="img"
        aria-label={label}
        className={cn("relative shrink-0", className)}
        style={{ width, height }}
      >
        <span
          aria-hidden="true"
          className="absolute inset-x-0 bottom-0 block h-px bg-arco-border-2"
        />
      </div>
    );
  }

  const points = buckets.map((value, index) => ({ index, value }));
  const color = resolveChartToneColor(tone, themeMode);
  const spec: IBarChartSpec = {
    type: "bar",
    data: [{ id: "sparkline", values: points }],
    xField: "index",
    yField: "value",
    barMaxWidth: 6,
    barMinHeight: 1.5,
    padding: 0,
    background: "transparent",
    color: [color],
    bar: { style: { fill: color } },
    axes: [
      {
        orient: "bottom",
        type: "band",
        visible: false,
        domain: points.map((point) => point.index),
      },
      {
        orient: "left",
        type: "linear",
        visible: false,
        zero: true,
      },
    ],
    legends: { visible: false },
    tooltip: { confine: true },
    animation: !reducedMotion,
  };

  return (
    <div role="img" aria-label={label} className={cn("shrink-0", className)}>
      <VChartPlot spec={spec} style={{ width, height }} />
    </div>
  );
}
