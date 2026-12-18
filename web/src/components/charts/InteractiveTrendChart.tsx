import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type FocusEvent,
  type KeyboardEvent,
} from "react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import {
  chartToneColor,
  formatCompactNumber,
  type TrendMode,
  type TrendSeries,
} from "./chart-tones";
import {
  buildTrendSpec,
  readEventIndex,
  readTooltipIndex,
  safeValue,
  type TrendSpecInput,
} from "./trend-spec";
import {
  VChartPlot,
  type VChartPlotEvents,
  type VChartPlotTooltipRender,
} from "./VChartPlot";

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

function useChartAppearanceRevision(): number {
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    if (typeof MutationObserver === "undefined") return;
    const bump = () => setRevision((value) => value + 1);
    const observer = new MutationObserver(bump);
    observer.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["data-theme"],
    });
    observer.observe(document.body, {
      attributes: true,
      attributeFilter: ["arco-theme", "style"],
    });
    return () => observer.disconnect();
  }, []);
  return revision;
}

function ReadoutContent({
  label,
  series,
  index,
  formatter,
  role,
}: {
  label: string;
  series: TrendSeries[];
  index: number;
  formatter: (value: number) => string;
  role?: "status";
}) {
  return (
    <div
      role={role}
      aria-live={role ? "polite" : undefined}
      className={cn(
        "rounded-arco-medium border border-arco-border-2 bg-arco-bg-5 px-2.5 py-2 text-[12px] leading-5 text-arco-text-1 tabular-mono",
        role ? "mt-2" : "max-w-[220px] min-w-[120px]",
      )}
    >
      <div className="mb-1 whitespace-normal break-words font-medium text-arco-text-2">
        {label}
      </div>
      {series.length === 0 ? (
        <div className="text-arco-text-3">--</div>
      ) : (
        <div className="space-y-0.5">
          {series.map((item) => {
            const value = safeValue(item, index);
            return (
              <div key={item.key} className="flex items-center justify-between gap-3">
                <span className="inline-flex min-w-0 items-center gap-1.5 text-arco-text-2">
                  <span
                    aria-hidden="true"
                    className="h-1.5 w-1.5 shrink-0 rounded-full"
                    style={{ backgroundColor: chartToneColor(item.tone) }}
                  />
                  <span className="truncate">{item.label}</span>
                </span>
                <span className="shrink-0 font-medium text-arco-text-1">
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
  const [activeIndex, setActiveIndex] = useState<number | null>(null);
  const [modality, setModality] = useState<"keyboard" | "pointer">("keyboard");
  const modalityRef = useRef<"keyboard" | "pointer">("keyboard");
  const appearanceRevision = useChartAppearanceRevision();

  const count = labels.length;
  const hasData = count > 0 && series.length > 0;
  const currentIndex =
    activeIndex !== null && activeIndex >= 0 && activeIndex < count ? activeIndex : null;
  const visibleSeries = useMemo(
    () => series.filter((item) => !hiddenKeys[item.key]),
    [series, hiddenKeys],
  );
  const emptyText = emptyMessage ?? t("charts.emptyTrend");
  const modeText = {
    line: modeLabels?.line ?? t("charts.line"),
    bar: modeLabels?.bar ?? t("charts.bar"),
    stacked: modeLabels?.stacked ?? t("charts.stacked"),
  };

  const labelsRef = useRef(labels);
  const tooltipLabelsRef = useRef(tooltipLabels);
  const visibleSeriesRef = useRef(visibleSeries);
  const formatValueRef = useRef(formatValue);
  const countRef = useRef(count);
  labelsRef.current = labels;
  tooltipLabelsRef.current = tooltipLabels;
  visibleSeriesRef.current = visibleSeries;
  formatValueRef.current = formatValue;
  countRef.current = count;

  const formatRef = useRef(formatValue);
  const formatVersionRef = useRef(0);
  if (formatRef.current !== formatValue) {
    formatRef.current = formatValue;
    formatVersionRef.current += 1;
  }

  const specInputRef = useRef<TrendSpecInput>({
    mode,
    labels,
    visibleSeries,
    formatValue,
  });
  specInputRef.current = { mode, labels, visibleSeries, formatValue };
  const specKey = JSON.stringify({
    mode,
    labels,
    tooltipLabels,
    formatVersion: formatVersionRef.current,
    series: visibleSeries.map((item) => ({
      key: item.key,
      label: item.label,
      tone: item.tone ?? "accent",
      values: item.values,
    })),
  });
  const spec = useMemo(
    () => buildTrendSpec(specInputRef.current),
    // The serialized data signature keeps the spec reference stable during
    // pointer/keyboard activation so VChart does not update per point.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [specKey, appearanceRevision],
  );

  useEffect(() => {
    onActiveIndexChange?.(currentIndex);
  }, [currentIndex, onActiveIndexChange]);

  const events = useMemo<VChartPlotEvents>(
    () => ({
      dimensionHover: (params) => {
        if (params.action === "leave") {
          if (modalityRef.current === "pointer") setActiveIndex(null);
          return;
        }
        const idx = readEventIndex(params);
        if (idx === null || idx < 0 || idx >= countRef.current) return;
        modalityRef.current = "pointer";
        setModality("pointer");
        setActiveIndex(idx);
      },
      dimensionClick: (params) => {
        const idx = readEventIndex(params);
        if (idx === null || idx < 0 || idx >= countRef.current) return;
        modalityRef.current = "pointer";
        setModality("pointer");
        setActiveIndex(idx);
      },
      pointerleave: () => {
        if (modalityRef.current === "pointer") setActiveIndex(null);
      },
    }),
    [],
  );

  const tooltipRender = useCallback<VChartPlotTooltipRender>(
    (_tooltipElement, actualTooltip, params) => {
      const idx = readTooltipIndex(actualTooltip, params);
      const labelsNow = labelsRef.current;
      if (idx === null || idx < 0 || idx >= labelsNow.length) return null;
      const formatter = formatValueRef.current ?? formatCompactNumber;
      const label = tooltipLabelsRef.current?.[idx] ?? labelsNow[idx] ?? "";
      return (
        <ReadoutContent
          label={label}
          series={visibleSeriesRef.current}
          index={idx}
          formatter={formatter}
        />
      );
    },
    [],
  );

  function handleKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.target !== event.currentTarget) return;
    const total = countRef.current;
    if (total <= 0) return;
    const navKeys = ["ArrowRight", "ArrowLeft", "Home", "End"];
    if (navKeys.includes(event.key)) {
      event.preventDefault();
      modalityRef.current = "keyboard";
      setModality("keyboard");
      setActiveIndex((prev) => {
        if (event.key === "Home") return 0;
        if (event.key === "End") return total - 1;
        const current = prev !== null && prev >= 0 && prev < total ? prev : -1;
        if (event.key === "ArrowRight") return current < 0 ? 0 : Math.min(total - 1, current + 1);
        return current < 0 ? total - 1 : Math.max(0, current - 1);
      });
    } else if (event.key === "Escape") {
      setActiveIndex(null);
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
    modalityRef.current = "keyboard";
    setModality("keyboard");
    setActiveIndex((prev) => {
      if (prev !== null && prev >= 0 && prev < countRef.current) return prev;
      return countRef.current > 0 ? countRef.current - 1 : null;
    });
  }

  function handleBlur(event: FocusEvent<HTMLDivElement>) {
    if (event.relatedTarget instanceof Node && event.currentTarget.contains(event.relatedTarget)) {
      return;
    }
    setActiveIndex(null);
  }

  if (!hasData) {
    return (
      <div className={cn("w-full", className)}>
        <div className="flex min-h-32 items-center justify-center rounded-arco-medium border border-dashed border-arco-border-2 bg-arco-fill-1 px-4 py-8 text-[13px] text-arco-text-3">
          {emptyText}
        </div>
      </div>
    );
  }

  const readoutLabel =
    currentIndex !== null ? tooltipLabels?.[currentIndex] ?? labels[currentIndex] ?? "" : "";
  const showReadout = currentIndex !== null && modality === "keyboard";

  return (
    <div className={cn("w-full", className)}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-4">
          {series.map((item) => {
            const visible = !hiddenKeys[item.key];
            return (
              <button
                key={item.key}
                type="button"
                aria-pressed={visible}
                onClick={() => setHiddenKeys((prev) => ({ ...prev, [item.key]: !prev[item.key] }))}
                className={cn(
                  "inline-flex cursor-pointer items-center gap-1.5 border-0 bg-transparent p-0 text-[12px] leading-5 transition-opacity focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-arco-primary-6",
                  visible ? "text-arco-text-2 hover:text-arco-text-1" : "text-arco-text-4 opacity-60",
                )}
              >
                <span
                  aria-hidden="true"
                  className="h-2 w-2 shrink-0 rounded-[2px]"
                  style={{
                    backgroundColor: visible ? chartToneColor(item.tone) : "var(--color-text-4)",
                  }}
                />
                <span className={visible ? undefined : "line-through"}>{item.label}</span>
              </button>
            );
          })}
        </div>
        {allowModeSwitch ? (
          <div
            className="inline-flex items-center rounded-arco-medium bg-arco-fill-2 p-0.5"
            role="group"
            aria-label={t("charts.modeLabel")}
          >
            {(["line", "bar", "stacked"] as TrendMode[]).map((item) => {
              const active = mode === item;
              return (
                <button
                  key={item}
                  type="button"
                  aria-pressed={active}
                  onClick={() => setMode(item)}
                  className={cn(
                    "cursor-pointer rounded-arco-small border-0 px-2.5 py-1 text-[12px] leading-4 transition-colors focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-arco-primary-6",
                    active
                      ? "bg-arco-bg-2 font-medium text-arco-text-1"
                      : "bg-transparent text-arco-text-2 hover:text-arco-text-1",
                  )}
                >
                  {modeText[item]}
                </button>
              );
            })}
          </div>
        ) : null}
      </div>

      <div
        role="group"
        tabIndex={0}
        aria-label={t("charts.trendAria")}
        onKeyDown={handleKeyDown}
        onFocus={handleFocus}
        onBlur={handleBlur}
        className="relative mt-2.5 w-full rounded-arco-medium outline-none focus-visible:outline-2 focus-visible:outline-arco-primary-6"
      >
        <VChartPlot
          spec={spec}
          style={{ height }}
          events={events}
          tooltipRender={tooltipRender}
          ariaHidden
        />
        {showReadout && currentIndex !== null ? (
          <ReadoutContent
            role="status"
            label={readoutLabel}
            series={visibleSeries}
            index={currentIndex}
            formatter={formatValue ?? formatCompactNumber}
          />
        ) : null}
        {currentIndex !== null && onSelectIndex && selectLabel ? (
          <div className="mt-2 flex justify-end">
            <Button
              size="sm"
              variant="secondary"
              data-testid={selectButtonTestId}
              onClick={() => onSelectIndex(currentIndex)}
            >
              {selectLabel}
            </Button>
          </div>
        ) : null}
      </div>
    </div>
  );
}
