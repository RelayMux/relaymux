import type { IPieChartSpec } from "@visactor/vchart";
import { useState, type PointerEvent } from "react";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import {
  resolveArcoColor,
  resolveChartToneColor,
  useArcoThemeMode,
  useReducedMotion,
} from "./chart-runtime";
import { chartToneColor, formatCompactNumber, type ChartTone } from "./chart-tones";
import { VChartPlot } from "./VChartPlot";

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

function safeValue(value: number): number {
  return typeof value === "number" && Number.isFinite(value)
    ? Math.max(0, value)
    : 0;
}

function sliceIdFromEvent(params: unknown): string | null {
  if (!params || typeof params !== "object") return null;
  const record = params as { datum?: unknown; data?: unknown; item?: unknown };
  const itemDatum =
    record.item && typeof record.item === "object"
      ? (record.item as { datum?: unknown }).datum
      : undefined;
  for (const candidate of [record.datum, record.data, itemDatum]) {
    if (!candidate || typeof candidate !== "object") continue;
    const id = (candidate as { id?: unknown }).id;
    if (typeof id === "string") return id;
  }
  return null;
}

function isTouchEvent(params: unknown): boolean {
  if (!params || typeof params !== "object") return false;
  const event = (params as { event?: unknown }).event;
  if (!event || typeof event !== "object") return false;
  return (event as { pointerType?: unknown }).pointerType === "touch";
}

export function DonutShareChart({
  slices,
  centerLabel,
  formatValue = formatCompactNumber,
  emptyMessage,
  className,
}: DonutShareChartProps) {
  const { t } = useI18n();
  const themeMode = useArcoThemeMode();
  const reducedMotion = useReducedMotion();
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [hoverId, setHoverId] = useState<string | null>(null);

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

  const total = slices.reduce((sum, slice) => sum + safeValue(slice.value), 0);
  const chartSlices = slices.map((slice) => {
    const value = safeValue(slice.value);
    const pct = total > 0 ? (value / total) * 100 : 0;
    return {
      id: slice.id,
      label: slice.label,
      value,
      tone: slice.tone ?? "accent",
      formattedValue: formatValue(slice.value),
      percentText: `${pct.toFixed(1)}%`,
    };
  });
  const activeId = hoverId ?? selectedId;
  const activeSlice = chartSlices.find((slice) => slice.id === activeId) ?? null;
  const activePct =
    activeSlice && total > 0 ? (activeSlice.value / total) * 100 : 0;
  const sliceColors = chartSlices.map((slice) =>
    resolveChartToneColor(slice.tone, themeMode),
  );
  const emptyCircleFill = resolveArcoColor("--color-fill-3");

  function toggleSlice(id: string) {
    if (!chartSlices.some((slice) => slice.id === id)) return;
    setSelectedId((prev) => (prev === id ? null : id));
  }

  function previewSlice(id: string | null) {
    setHoverId(id);
  }

  function handleChartPointerTap(params: unknown) {
    const id = sliceIdFromEvent(params);
    if (id) toggleSlice(id);
  }

  function handleChartPointerOver(params: unknown) {
    if (isTouchEvent(params)) return;
    const id = sliceIdFromEvent(params);
    if (id && chartSlices.some((slice) => slice.id === id)) previewSlice(id);
  }

  function handleChartPointerOut(params: unknown) {
    if (isTouchEvent(params)) return;
    const id = sliceIdFromEvent(params);
    if (id) setHoverId((prev) => (prev === id ? null : prev));
  }

  function handleButtonPointerEnter(
    event: PointerEvent<HTMLButtonElement>,
    id: string,
  ) {
    if (event.pointerType !== "touch") previewSlice(id);
  }

  function handleButtonPointerLeave(
    event: PointerEvent<HTMLButtonElement>,
    id: string,
  ) {
    if (event.pointerType !== "touch") {
      setHoverId((prev) => (prev === id ? null : prev));
    }
  }

  const spec: IPieChartSpec = {
    type: "pie",
    data: [
      {
        id: "share",
        values: chartSlices.map((slice) => ({
          id: slice.id,
          label: slice.label,
          value: slice.value,
          formattedValue: slice.formattedValue,
          percentText: slice.percentText,
          tone: slice.tone,
        })),
      },
    ],
    categoryField: "id",
    valueField: "value",
    outerRadius: 0.88,
    innerRadius: 0.72,
    padding: 0,
    background: "transparent",
    color: {
      type: "ordinal",
      domain: chartSlices.map((slice) => slice.id),
      range: sliceColors,
    },
    label: { visible: false },
    legends: { visible: false },
    pie: {
      style: {
        opacity: (datum) => {
          if (activeId === null) return 1;
          return datum?.id === activeId ? 1 : 0.3;
        },
      },
    },
    emptyPlaceholder: {
      showEmptyCircle: true,
      ...(emptyCircleFill
        ? { emptyCircle: { style: { fill: emptyCircleFill } } }
        : {}),
    },
    tooltip: {
      confine: true,
      mark: {
        title: { visible: false },
        content: [
          {
            key: (datum) => String(datum?.label ?? ""),
            value: (datum) => {
              const formatted =
                datum?.formattedValue == null
                  ? ""
                  : String(datum.formattedValue);
              const share =
                datum?.percentText == null ? "" : String(datum.percentText);
              return share ? `${formatted} · ${share}` : formatted;
            },
          },
        ],
      },
    },
    animation: !reducedMotion,
  };

  const events = {
    pointertap: handleChartPointerTap,
    pointerover: handleChartPointerOver,
    pointerout: handleChartPointerOut,
  };

  return (
    <div className={cn("flex flex-wrap items-center justify-center gap-5", className)}>
      <div className="relative h-32 w-32 shrink-0">
        <div
          role="img"
          aria-label={centerLabel ?? t("charts.shareAria")}
          className="h-full w-full"
        >
          <VChartPlot
            spec={spec}
            events={events}
            style={{ width: "100%", height: "100%" }}
          />
        </div>
        <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center px-4 text-center">
          {activeSlice ? (
            <>
              <span className="max-w-full truncate text-[12px] text-arco-text-3">
                {activeSlice.label}
              </span>
              <span className="font-mono text-[14px] font-semibold tabular-nums text-arco-text-1">
                {activeSlice.formattedValue}
              </span>
              <span className="font-mono text-[12px] tabular-nums text-arco-text-3">
                {activePct.toFixed(1)}%
              </span>
            </>
          ) : (
            <>
              {centerLabel ? (
                <span className="max-w-full truncate text-[12px] text-arco-text-3">
                  {centerLabel}
                </span>
              ) : null}
              <span className="font-mono text-[15px] font-semibold tabular-nums text-arco-text-1">
                {formatValue(total)}
              </span>
            </>
          )}
        </div>
      </div>
      <div className="flex min-w-[200px] flex-1 flex-col gap-1">
        {chartSlices.map((slice) => {
          const active = activeId === slice.id;
          const selected = selectedId === slice.id;
          return (
            <button
              key={slice.id}
              type="button"
              aria-pressed={selected}
              onPointerEnter={(event) =>
                handleButtonPointerEnter(event, slice.id)
              }
              onPointerLeave={(event) =>
                handleButtonPointerLeave(event, slice.id)
              }
              onFocus={() => previewSlice(slice.id)}
              onBlur={() =>
                setHoverId((prev) => (prev === slice.id ? null : prev))
              }
              onClick={() => toggleSlice(slice.id)}
              className={cn(
                "flex w-full cursor-pointer items-center justify-between gap-2 rounded-arco-medium border-0 px-2.5 py-2 text-left transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-arco-primary-6",
                active ? "bg-arco-fill-2" : "bg-transparent hover:bg-arco-fill-1",
              )}
            >
              <span className="flex min-w-0 items-center gap-2">
                <span
                  aria-hidden="true"
                  className="h-2.5 w-2.5 shrink-0 rounded-[2px]"
                  style={{ backgroundColor: chartToneColor(slice.tone) }}
                />
                <span className="truncate text-[13px] text-arco-text-2">
                  {slice.label}
                </span>
              </span>
              <span className="shrink-0 font-mono text-[13px] font-medium tabular-nums text-arco-text-1">
                {slice.formattedValue}
                <span className="ml-2 font-normal text-[12px] text-arco-text-3">
                  {slice.percentText}
                </span>
              </span>
            </button>
          );
        })}
      </div>
    </div>
  );
}
