import type { ISpec, ITooltipActual, TooltipHandlerParams } from "@visactor/vchart";
import {
  formatCompactNumber,
  resolvedChartToneColor,
  type TrendMode,
  type TrendSeries,
} from "./chart-tones";

interface TrendDatum {
  idx: number;
  bucket: string;
  series: string;
  value: number | null;
}

export interface TrendSpecInput {
  mode: TrendMode;
  labels: string[];
  visibleSeries: TrendSeries[];
  formatValue?: (v: number) => string;
}

export function safeValue(item: TrendSeries, idx: number): number | null {
  const raw = item.values[idx];
  return typeof raw === "number" && Number.isFinite(raw) ? raw : null;
}

function readDatumIndex(value: unknown): number | null {
  if (!value || typeof value !== "object") return null;
  const idx = (value as { idx?: unknown }).idx;
  return typeof idx === "number" && Number.isFinite(idx) ? Math.trunc(idx) : null;
}

function readDimensionInfoIndex(info: unknown): number | null {
  if (!info || typeof info !== "object") return null;
  const record = info as { data?: unknown; index?: unknown };
  if (Array.isArray(record.data)) {
    for (const entry of record.data) {
      if (!entry || typeof entry !== "object") continue;
      const datums = (entry as { datum?: unknown }).datum;
      if (!Array.isArray(datums)) continue;
      for (const datum of datums) {
        const idx = readDatumIndex(datum);
        if (idx !== null) return idx;
      }
    }
  }
  return typeof record.index === "number" && Number.isFinite(record.index)
    ? Math.trunc(record.index)
    : null;
}

export function readEventIndex(params: unknown): number | null {
  if (!params || typeof params !== "object") return null;
  const record = params as { dimensionInfo?: unknown; datum?: unknown };
  if (Array.isArray(record.dimensionInfo)) {
    for (const info of record.dimensionInfo) {
      const idx = readDimensionInfoIndex(info);
      if (idx !== null) return idx;
    }
  }
  return readDatumIndex(record.datum);
}

export function readTooltipIndex(
  actualTooltip: ITooltipActual | undefined,
  params: TooltipHandlerParams | undefined,
): number | null {
  const fromParams = readEventIndex(params);
  if (fromParams !== null) return fromParams;
  if (!actualTooltip) return null;
  for (const line of actualTooltip.content ?? []) {
    const idx = readDatumIndex(line.datum);
    if (idx !== null) return idx;
  }
  if (Array.isArray(actualTooltip.data)) {
    for (const item of actualTooltip.data) {
      const fromDimension = readDimensionInfoIndex(item);
      if (fromDimension !== null) return fromDimension;
      const direct = readDatumIndex(item);
      if (direct !== null) return direct;
    }
  }
  return null;
}

function resolveFontFamily(): string {
  if (typeof window === "undefined" || !document.body) return "sans-serif";
  return window.getComputedStyle(document.body).fontFamily || "sans-serif";
}

export function buildTrendSpec({
  mode,
  labels,
  visibleSeries,
  formatValue,
}: TrendSpecInput): ISpec {
  const count = labels.length;
  const bucketKeys = labels.map((_, idx) => String(idx));
  const chartSeries: TrendSeries[] =
    visibleSeries.length > 0
      ? visibleSeries
      : [{ key: "__empty", label: "", tone: "accent", values: labels.map(() => null) }];
  const isLine = mode === "line";
  const rows: TrendDatum[] = [];
  for (const item of chartSeries) {
    for (let idx = 0; idx < count; idx += 1) {
      const value = safeValue(item, idx);
      rows.push({ idx, bucket: String(idx), series: item.key, value });
    }
  }
  const numericValues = rows
    .map((row) => row.value)
    .filter((value): value is number => value !== null);
  const maxVal = numericValues.length > 0 ? Math.max(...numericValues) : 0;
  const allIntegers =
    numericValues.length > 0 && numericValues.every((value) => Number.isInteger(value));
  const yAxisTickStep =
    numericValues.length === 0 || maxVal === 0
      ? 1
      : allIntegers && maxVal <= 5
        ? 1
        : undefined;
  const yAxisMax = numericValues.length === 0 || maxVal === 0 ? 4 : undefined;
  const formatter = formatValue ?? formatCompactNumber;
  const seriesKeys = chartSeries.map((item) => item.key);
  const seriesColors = chartSeries.map((item) => resolvedChartToneColor(item.tone));
  const primarySeriesKey = seriesKeys[0];
  const primaryColor = seriesColors[0];
  const spec = {
    type: isLine ? "area" : "bar",
    background: "transparent",
    padding: { top: 16, right: 16, bottom: 4, left: 4 },
    data: [{ id: "trend", values: rows }],
    xField: mode === "bar" ? ["bucket", "series"] : "bucket",
    yField: "value",
    seriesField: "series",
    stack: mode === "stacked",
    invalidType: isLine ? "break" : "ignore",
    color: { type: "ordinal", domain: seriesKeys, range: seriesColors },
    ...(isLine
      ? {
          line: { style: { lineWidth: 2, curveType: "monotone" } },
          area: {
            style: {
              curveType: "monotone",
              fill: {
                gradient: "linear",
                x0: 0,
                y0: 0,
                x1: 0,
                y1: 1,
                stops: [
                  { offset: 0, color: primaryColor, opacity: 0.16 },
                  { offset: 1, color: primaryColor, opacity: 0 },
                ],
              },
              fillOpacity: (datum: { series?: string }) =>
                datum?.series === primarySeriesKey ? 1 : 0,
            },
          },
          point: {
            visible: false,
            state: {
              dimension_hover: { visible: true, size: 6 },
            },
          },
        }
      : {
          bar: { style: { cornerRadius: [3, 3, 0, 0] } },
          barMaxWidth: 32,
          barGapInGroup: 4,
        }),
    axes: [
      {
        type: "band",
        orient: "bottom",
        domain: bucketKeys,
        bandPadding: 0.2,
        grid: { visible: false },
        tick: { visible: false },
        domainLine: { visible: true },
        label: {
          visible: true,
          style: { fontSize: 12 },
          formatMethod: (value: string | string[]) => {
            const raw = Array.isArray(value) ? value[0] : value;
            const idx = Number(raw);
            return labels[idx] ?? String(raw ?? "");
          },
        },
      },
      {
        type: "linear",
        orient: "left",
        zero: true,
        nice: true,
        ...(yAxisMax !== undefined ? { max: yAxisMax } : {}),
        tick: {
          visible: false,
          ...(yAxisTickStep !== undefined ? { tickStep: yAxisTickStep } : {}),
        },
        domainLine: { visible: false },
        grid: {
          visible: true,
          style: { lineDash: [3, 4], lineWidth: 1 },
        },
        label: {
          visible: true,
          style: { fontSize: 12 },
          formatMethod: (value: string | string[]) => {
            const raw = Array.isArray(value) ? value[0] : value;
            const numeric = typeof raw === "number" ? raw : Number(raw);
            return Number.isFinite(numeric) ? formatter(numeric) : String(raw ?? "");
          },
        },
      },
    ],
    crosshair: {
      xField: {
        visible: true,
        line: { type: "line", visible: true, style: { lineDash: [], lineWidth: 1 } },
        label: { visible: false },
      },
    },
    tooltip: {
      visible: true,
      activeType: "dimension",
      confine: true,
      enterable: false,
    },
    legends: { visible: false },
    theme: { fontFamily: resolveFontFamily() },
  };
  return spec as unknown as ISpec;
}
