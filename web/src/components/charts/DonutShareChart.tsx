import { useState, type KeyboardEvent, type PointerEvent } from "react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { formatCompactNumber, chartToneColor, type ChartTone } from "./chart-tones";

export interface DonutSlice {
  id: string;
  label: string;
  value: number;
  tone?: ChartTone;
}

export interface DonutShareChartProps {
  slices: DonutSlice[];
  centerLabel?: string;
  formatValue?: (value: number) => string;
  emptyMessage?: string;
  className?: string;
}

const RADIUS = 56;
const CIRCUMFERENCE = 2 * Math.PI * RADIUS;

export function DonutShareChart({
  slices,
  centerLabel,
  formatValue = formatCompactNumber,
  emptyMessage,
  className,
}: DonutShareChartProps) {
  const { t } = useI18n();
  const [activeId, setActiveId] = useState<string | null>(null);
  const total = slices.reduce((sum, slice) => sum + Math.max(0, slice.value), 0);

  if (slices.length === 0) {
    return (
      <div
        className={cn(
          "rounded-arco-medium border border-dashed border-arco-border-2 bg-arco-fill-1 px-4 py-8 text-center text-[13px] text-arco-text-3",
          className,
        )}
      >
        {emptyMessage ?? t("charts.emptyData")}
      </div>
    );
  }

  const activeSlice = slices.find((slice) => slice.id === activeId) ?? null;
  const activePct = activeSlice && total > 0 ? (Math.max(0, activeSlice.value) / total) * 100 : 0;
  let offset = 0;
  const arcs = slices.map((slice) => {
    const value = Math.max(0, slice.value);
    const pct = total > 0 ? (value / total) * 100 : 0;
    const dash = (pct / 100) * CIRCUMFERENCE;
    const arc = { slice, pct, dash, offset };
    offset += dash;
    return arc;
  });

  function toggleSlice(id: string) {
    setActiveId((prev) => (prev === id ? null : id));
  }

  function handlePointerEnter(event: PointerEvent<Element>, id: string) {
    if (event.pointerType !== "touch") setActiveId(id);
  }

  function handlePointerLeave(event: PointerEvent<Element>, id: string) {
    if (event.pointerType !== "touch") {
      setActiveId((prev) => (prev === id ? null : prev));
    }
  }

  function handleArcKeyDown(event: KeyboardEvent<SVGCircleElement>, id: string) {
    if (event.key === "Enter" || event.key === " " || event.key === "Spacebar") {
      event.preventDefault();
      toggleSlice(id);
    }
  }

  return (
    <div className={cn("flex flex-wrap items-center gap-4", className)}>
      <div className="relative h-36 w-36 shrink-0">
        <svg
          viewBox="0 0 160 160"
          className="h-full w-full -rotate-90"
          role="img"
          aria-label={centerLabel ?? t("charts.shareAria")}
        >
          <circle
            cx="80"
            cy="80"
            r={RADIUS}
            fill="none"
            strokeWidth="16"
            style={{ stroke: "var(--color-fill-3)" }}
          />
          {arcs.map(({ slice, pct, dash, offset: dashOffset }) => {
            const active = activeId === slice.id;
            const dimmed = activeId !== null && !active;
            return (
              <circle
                key={slice.id}
                cx="80"
                cy="80"
                r={RADIUS}
                fill="none"
                strokeWidth="16"
                strokeDasharray={`${dash} ${CIRCUMFERENCE - dash}`}
                strokeDashoffset={-dashOffset}
                role="button"
                tabIndex={0}
                aria-label={`${slice.label}: ${formatValue(slice.value)} (${pct.toFixed(1)}%)`}
                aria-pressed={active}
                onPointerEnter={(event) => handlePointerEnter(event, slice.id)}
                onPointerLeave={(event) => handlePointerLeave(event, slice.id)}
                onFocus={() => setActiveId(slice.id)}
                onBlur={() => setActiveId((prev) => (prev === slice.id ? null : prev))}
                onClick={() => toggleSlice(slice.id)}
                onKeyDown={(event) => handleArcKeyDown(event, slice.id)}
                className={cn(
                  "cursor-pointer outline-none transition-opacity duration-150 focus-visible:outline-2 focus-visible:outline-arco-primary-6",
                  dimmed ? "opacity-30" : "opacity-100",
                )}
                style={{ stroke: chartToneColor(slice.tone) }}
              />
            );
          })}
        </svg>
        <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center px-5 text-center">
          {activeSlice ? (
            <>
              <span className="max-w-full truncate text-[12px] text-arco-text-2">{activeSlice.label}</span>
              <span className="text-[14px] font-semibold text-arco-text-1 tabular-mono">
                {formatValue(activeSlice.value)}
              </span>
              <span className="text-[12px] text-arco-text-3 tabular-mono">{activePct.toFixed(1)}%</span>
            </>
          ) : (
            <>
              {centerLabel ? (
                <span className="max-w-full truncate text-[12px] text-arco-text-2">{centerLabel}</span>
              ) : null}
              <span className="text-[14px] font-semibold text-arco-text-1 tabular-mono">
                {formatValue(total)}
              </span>
            </>
          )}
        </div>
      </div>
      <div className="flex min-w-[168px] flex-1 flex-col gap-1">
        {arcs.map(({ slice, pct }) => {
          const active = activeId === slice.id;
          const tone = slice.tone ?? "accent";
          return (
            <Button
              key={slice.id}
              size="sm"
              variant={active ? "secondary" : "ghost"}
              aria-pressed={active}
              onPointerEnter={(event) => handlePointerEnter(event, slice.id)}
              onPointerLeave={(event) => handlePointerLeave(event, slice.id)}
              onFocus={() => setActiveId(slice.id)}
              onBlur={() => setActiveId((prev) => (prev === slice.id ? null : prev))}
              onClick={() => toggleSlice(slice.id)}
              className="w-full"
            >
              <span className="flex w-full min-w-0 items-center justify-between gap-3">
                <span className="flex min-w-0 items-center gap-2">
                  <span
                    aria-hidden="true"
                    className="h-2 w-2 shrink-0 rounded-full"
                    style={{ backgroundColor: chartToneColor(tone) }}
                  />
                  <span className="truncate text-[12px] text-arco-text-1">{slice.label}</span>
                </span>
                <span className="shrink-0 text-[12px] text-arco-text-2 tabular-mono">
                  {formatValue(slice.value)} · {pct.toFixed(1)}%
                </span>
              </span>
            </Button>
          );
        })}
      </div>
    </div>
  );
}
