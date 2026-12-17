import {
  useEffect,
  useRef,
  useState,
  type FocusEvent,
  type KeyboardEvent,
  type PointerEvent,
} from "react";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { formatCompactNumber, TONE_BG, type TrendMode, type TrendSeries } from "./chart-tones";
import { computeTrendDomain } from "./trend-domain";
import { TrendMarks } from "./TrendMarks";

export type { TrendMode, TrendSeries } from "./chart-tones";

export interface InteractiveTrendChartProps {
  series: TrendSeries[];
  labels: string[];
  tooltipLabels?: string[];
  formatValue?: (v: number) => string;
  defaultMode?: TrendMode;
  allowModeSwitch?: boolean;
  height?: number;
  emptyMessage?: string;
  modeLabels?: { line: string; bar: string; stacked: string };
  className?: string;
  onSelectIndex?: (index: number) => void;
  onActiveIndexChange?: (index: number | null) => void;
  selectLabel?: string;
  selectButtonTestId?: string;
}

function safeValue(item: TrendSeries, idx: number): number | null {
  const raw = item.values[idx];
  return typeof raw === "number" && Number.isFinite(raw) ? raw : null;
}

export function InteractiveTrendChart({
  series,
  labels,
  tooltipLabels,
  formatValue,
  defaultMode = "line",
  allowModeSwitch = true,
  height = 220,
  emptyMessage,
  modeLabels,
  className,
  onSelectIndex,
  onActiveIndexChange,
  selectLabel,
  selectButtonTestId,
}: InteractiveTrendChartProps) {
  const { t } = useI18n();
  const [mode, setMode] = useState<TrendMode>(defaultMode);
  const [hiddenKeys, setHiddenKeys] = useState<Record<string, boolean>>({});
  const [hoverIndex, setHoverIndex] = useState<number | null>(null);
  const [width, setWidth] = useState(360);
  const containerRef = useRef<HTMLDivElement>(null);

  const count = labels.length;
  const hasData = count > 0 && series.length > 0;
  const currentIndex =
    hoverIndex !== null && hoverIndex >= 0 && hoverIndex < count ? hoverIndex : null;

  useEffect(() => {
    const element = containerRef.current;
    if (!element) return;
    const update = () => {
      const next = Math.floor(element.getBoundingClientRect().width);
      if (next > 0) setWidth(next);
    };
    update();
    if (typeof ResizeObserver === "undefined") {
      window.addEventListener("resize", update);
      return () => window.removeEventListener("resize", update);
    }
    const observer = new ResizeObserver(update);
    observer.observe(element);
    return () => observer.disconnect();
  }, []);

  useEffect(() => {
    onActiveIndexChange?.(currentIndex);
  }, [currentIndex, onActiveIndexChange]);

  const visibleSeries = series.filter((item) => !hiddenKeys[item.key]);
  const formatter = formatValue ?? formatCompactNumber;
  const domain = computeTrendDomain(mode, visibleSeries, count);
  const emptyText = emptyMessage ?? t("charts.emptyTrend");
  const modeText = {
    line: modeLabels?.line ?? t("charts.line"),
    bar: modeLabels?.bar ?? t("charts.bar"),
    stacked: modeLabels?.stacked ?? t("charts.stacked"),
  };
  const plotTop = 14;
  const plotBottom = 30;
  const plotHeight = Math.max(56, height - plotTop - plotBottom);
  const tickRatios = plotHeight < 110 ? [0, 0.5, 1] : [0, 0.25, 0.5, 0.75, 1];
  const ticks = tickRatios.map((ratio) => ({
    ratio,
    value: domain.min + (domain.max - domain.min) * ratio,
  }));
  const tickLabels = ticks.map((tick) => formatter(tick.value));
  const maxTickChars = Math.max(
    1,
    ...tickLabels.map((label) => label.length),
    formatter(domain.min).length,
    formatter(domain.max).length,
  );
  const paddingLeft = Math.round(Math.min(88, Math.max(44, maxTickChars * 7.2 + 10)));
  const paddingRight = 12;
  const plotWidth = Math.max(40, width - paddingLeft - paddingRight);
  const slotX = count > 0 ? plotWidth / count : plotWidth;
  const xFor = (idx: number) => paddingLeft + idx * slotX + slotX / 2;
  const yFor = (value: number) =>
    plotTop + ((domain.max - value) / Math.max(1e-9, domain.max - domain.min)) * plotHeight;

  const maxLabelChars = labels.reduce((max, label) => Math.max(max, label.length), 0);
  const approxLabelWidth = Math.min(plotWidth, Math.max(24, maxLabelChars * 7.5 + 6));
  const maxXLabels = Math.max(1, Math.floor(plotWidth / (approxLabelWidth + 10)));
  const labelStep = Math.max(1, Math.ceil(Math.max(1, count) / maxXLabels));
  const labelIndexes: number[] = [];
  for (let idx = 0; idx < count; idx += labelStep) labelIndexes.push(idx);
  if (count > 0 && labelIndexes[labelIndexes.length - 1] !== count - 1) {
    const lastShown = labelIndexes[labelIndexes.length - 1] ?? -1;
    if ((count - 1 - lastShown) * slotX >= approxLabelWidth + 8) labelIndexes.push(count - 1);
  }
  const labelAnchor = (idx: number) =>
    count === 1 ? "middle" : idx === 0 ? "start" : idx === count - 1 ? "end" : "middle";
  const labelX = (idx: number) =>
    count === 1
      ? xFor(0)
      : idx === 0
        ? paddingLeft
        : idx === count - 1
          ? paddingLeft + plotWidth
          : xFor(idx);

  const tooltipBound = Math.min(220, Math.max(120, width - 16));
  const tooltipLeft =
    currentIndex !== null
      ? Math.min(Math.max(8, xFor(currentIndex) - tooltipBound / 2), Math.max(8, width - tooltipBound - 8))
      : 0;

  function indexFromPointer(event: PointerEvent<SVGSVGElement>): number | null {
    const rect = event.currentTarget.getBoundingClientRect();
    if (rect.width <= 0) return null;
    const localX = ((event.clientX - rect.left) / rect.width) * width;
    return Math.min(count - 1, Math.max(0, Math.round((localX - paddingLeft - slotX / 2) / slotX)));
  }

  function handlePointerMove(event: PointerEvent<SVGSVGElement>) {
    if (event.pointerType === "touch") return;
    const idx = indexFromPointer(event);
    if (idx !== null) setHoverIndex(idx);
  }

  function handlePointerDown(event: PointerEvent<SVGSVGElement>) {
    const idx = indexFromPointer(event);
    if (idx !== null) setHoverIndex(idx);
  }

  function handleKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.target !== event.currentTarget) return;
    const navKeys = ["ArrowRight", "ArrowLeft", "Home", "End"];
    if (navKeys.includes(event.key)) {
      event.preventDefault();
      setHoverIndex((prev) => {
        if (event.key === "Home") return 0;
        if (event.key === "End") return count - 1;
        const current = prev ?? -1;
        if (event.key === "ArrowRight") return current < 0 ? 0 : Math.min(count - 1, current + 1);
        return current < 0 ? count - 1 : Math.max(0, current - 1);
      });
    } else if (event.key === "Escape") {
      setHoverIndex(null);
    } else if (
      (event.key === "Enter" || event.key === " " || event.key === "Spacebar") &&
      onSelectIndex &&
      currentIndex !== null
    ) {
      event.preventDefault();
      onSelectIndex(currentIndex);
    }
  }

  function handleFocus(event: FocusEvent<HTMLDivElement>) {
    if (event.target !== event.currentTarget) return;
    setHoverIndex((prev) => prev ?? count - 1);
  }

  function handleBlur(event: FocusEvent<HTMLDivElement>) {
    if (event.relatedTarget instanceof Node && event.currentTarget.contains(event.relatedTarget)) return;
    setHoverIndex(null);
  }

  function renderTooltip(idx: number) {
    return (
      <div
        role="status"
        className="pointer-events-none absolute z-10 rounded-panel border border-hairline bg-panel px-3 py-2 text-[12px] shadow-panel tabular-mono"
        style={{ left: tooltipLeft, top: 6, width: "max-content", maxWidth: tooltipBound }}
      >
        <div className="mb-1 whitespace-normal break-words font-medium text-secondary">
          {tooltipLabels?.[idx] ?? labels[idx]}
        </div>
        {visibleSeries.length === 0 ? (
          <div className="text-tertiary">--</div>
        ) : (
          <div className="space-y-0.5">
            {visibleSeries.map((item) => {
              const value = safeValue(item, idx);
              return (
                <div key={item.key} className="flex items-center justify-between gap-3">
                  <span className="inline-flex min-w-0 items-center gap-1.5 text-secondary">
                    <span
                      aria-hidden="true"
                      className={cn("h-1.5 w-1.5 shrink-0 rounded-full", TONE_BG[item.tone ?? "accent"])}
                    />
                    <span className="truncate">{item.label}</span>
                  </span>
                  <span className="shrink-0 font-medium text-primary">
                    {value === null ? "--" : formatter(value)}
                  </span>
                </div>
              );
            })}
          </div>
        )}
      </div>
    );
  }

  if (!hasData) {
    return (
      <div ref={containerRef} className={cn("w-full", className)}>
        <div className="flex min-h-32 items-center justify-center rounded-panel border border-dashed border-hairline px-4 py-8 text-[13px] text-tertiary">
          {emptyText}
        </div>
      </div>
    );
  }

  return (
    <div ref={containerRef} className={cn("w-full", className)}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-1.5">
          {series.map((item) => {
            const visible = !hiddenKeys[item.key];
            return (
              <button
                key={item.key}
                type="button"
                aria-pressed={visible}
                onClick={() => setHiddenKeys((prev) => ({ ...prev, [item.key]: !prev[item.key] }))}
                className={cn(
                  "inline-flex h-8 items-center gap-1.5 rounded-control border px-2 text-[12px] transition-colors cursor-pointer",
                  visible
                    ? "border-hairline bg-elevated text-primary"
                    : "border-transparent text-tertiary line-through hover:text-secondary",
                )}
              >
                <span
                  aria-hidden="true"
                  className={cn(
                    "h-2 w-2 shrink-0 rounded-full",
                    visible ? TONE_BG[item.tone ?? "accent"] : "bg-tertiary",
                  )}
                />
                {item.label}
              </button>
            );
          })}
        </div>
        {allowModeSwitch ? (
          <div className="flex items-center gap-1" role="group" aria-label={t("charts.modeLabel")}>
            {(["line", "bar", "stacked"] as TrendMode[]).map((item) => (
              <button
                key={item}
                type="button"
                aria-pressed={mode === item}
                onClick={() => setMode(item)}
                className={cn(
                  "h-8 rounded-control border px-2 text-[12px] font-medium transition-colors cursor-pointer",
                  mode === item
                    ? "border-strong bg-elevated text-primary"
                    : "border-transparent text-secondary hover:bg-elevated hover:text-primary",
                )}
              >
                {modeText[item]}
              </button>
            ))}
          </div>
        ) : null}
      </div>

      <div
        tabIndex={0}
        role="group"
        aria-label={t("charts.trendAria")}
        onKeyDown={handleKeyDown}
        onFocus={handleFocus}
        onBlur={handleBlur}
        onPointerLeave={(event) => {
          if (event.pointerType !== "touch") setHoverIndex(null);
        }}
        className="relative mt-3 w-full rounded-control outline-none focus-visible:outline-1 focus-visible:outline-accent"
      >
        <svg
          width={width}
          height={height}
          viewBox={`0 0 ${width} ${height}`}
          aria-hidden="true"
          style={{ height }}
          className="block w-full select-none"
          onPointerMove={handlePointerMove}
          onPointerDown={handlePointerDown}
        >
          {ticks.map((tick) => {
            const y = yFor(tick.value);
            const isZero = Math.abs(tick.value) < 1e-9;
            return (
              <g key={tick.ratio}>
                <line
                  x1={paddingLeft}
                  x2={paddingLeft + plotWidth}
                  y1={y}
                  y2={y}
                  strokeWidth="1"
                  strokeDasharray={isZero ? undefined : "3 4"}
                  className={isZero ? "stroke-strong" : "stroke-hairline"}
                />
                <text
                  x={paddingLeft - 8}
                  y={y + 4}
                  textAnchor="end"
                  className="fill-tertiary text-[12px] tabular-mono"
                >
                  {formatter(tick.value)}
                </text>
              </g>
            );
          })}
          {labelIndexes.map((idx) => (
            <text
              key={`${labels[idx]}-${idx}`}
              x={labelX(idx)}
              y={height - 10}
              textAnchor={labelAnchor(idx)}
              className="fill-tertiary text-[12px] tabular-mono"
            >
              {labels[idx]}
            </text>
          ))}
          <TrendMarks
            mode={mode}
            labels={labels}
            series={visibleSeries}
            minValue={domain.min}
            maxValue={domain.max}
            currentIndex={currentIndex}
            plotLeft={paddingLeft}
            plotTop={plotTop}
            plotWidth={plotWidth}
            plotHeight={plotHeight}
            xFor={xFor}
          />
          {currentIndex !== null ? (
            <line
              x1={xFor(currentIndex)}
              x2={xFor(currentIndex)}
              y1={plotTop}
              y2={plotTop + plotHeight}
              strokeWidth="1"
              className="stroke-strong"
            />
          ) : null}
        </svg>
        {currentIndex !== null ? renderTooltip(currentIndex) : null}
        {currentIndex !== null && onSelectIndex && selectLabel ? (
          <div className="mt-2 flex justify-end">
            <button
              type="button"
              data-testid={selectButtonTestId}
              onClick={() => onSelectIndex(currentIndex)}
              className="inline-flex h-8 items-center justify-center rounded-control border border-hairline bg-elevated px-2.5 text-[12px] font-medium text-primary transition-colors hover:border-strong cursor-pointer"
            >
              {selectLabel}
            </button>
          </div>
        ) : null}
      </div>
    </div>
  );
}
