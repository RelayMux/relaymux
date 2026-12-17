import { useState, type KeyboardEvent, type PointerEvent } from "react";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { formatCompactNumber, TONE_BG, TONE_STROKE, type ChartTone } from "./chart-tones";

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
          "rounded-panel border border-dashed border-hairline px-4 py-8 text-center text-[13px] text-tertiary",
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
    if (event.key === "Enter" || event.key === " ") {
      event.preventDefault();
      toggleSlice(id);
    }
  }

  return (
    <div className={cn("flex flex-wrap items-center gap-5", className)}>
      <div className="relative h-40 w-40 shrink-0">
        <svg
          viewBox="0 0 160 160"
          className="h-full w-full -rotate-90"
          role="img"
          aria-label={centerLabel ?? t("charts.shareAria")}
        >
          <circle cx="80" cy="80" r={RADIUS} fill="none" strokeWidth="16" className="stroke-elevated" />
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
                  "cursor-pointer outline-none transition-opacity duration-150",
                  TONE_STROKE[slice.tone ?? "accent"],
                  dimmed ? "opacity-30" : "opacity-100",
                )}
              />
            );
          })}
        </svg>
        <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center px-6 text-center">
          {activeSlice ? (
            <>
              <span className="max-w-full truncate text-[12px] text-secondary">{activeSlice.label}</span>
              <span className="text-[15px] font-semibold text-primary tabular-mono">
                {formatValue(activeSlice.value)}
              </span>
              <span className="text-[12px] text-tertiary tabular-mono">{activePct.toFixed(1)}%</span>
            </>
          ) : (
            <>
              {centerLabel ? (
                <span className="max-w-full truncate text-[12px] text-secondary">{centerLabel}</span>
              ) : null}
              <span className="text-[15px] font-semibold text-primary tabular-mono">
                {formatValue(total)}
              </span>
            </>
          )}
        </div>
      </div>
      <div className="flex min-w-[180px] flex-1 flex-col gap-1">
        {arcs.map(({ slice, pct }) => {
          const active = activeId === slice.id;
          const tone = slice.tone ?? "accent";
          return (
            <button
              key={slice.id}
              type="button"
              aria-pressed={active}
              onPointerEnter={(event) => handlePointerEnter(event, slice.id)}
              onPointerLeave={(event) => handlePointerLeave(event, slice.id)}
              onFocus={() => setActiveId(slice.id)}
              onBlur={() => setActiveId((prev) => (prev === slice.id ? null : prev))}
              onClick={() => toggleSlice(slice.id)}
              className={cn(
                "flex w-full items-center justify-between gap-3 rounded-control border px-2.5 py-2 text-left text-[12px] transition-colors cursor-pointer",
                active ? "border-accent-border bg-elevated" : "border-transparent hover:bg-elevated",
              )}
            >
              <span className="flex min-w-0 items-center gap-2">
                <span aria-hidden="true" className={cn("h-2 w-2 shrink-0 rounded-full", TONE_BG[tone])} />
                <span className="truncate text-primary">{slice.label}</span>
              </span>
              <span className="shrink-0 text-secondary tabular-mono">
                {formatValue(slice.value)} · {pct.toFixed(1)}%
              </span>
            </button>
          );
        })}
      </div>
    </div>
  );
}
