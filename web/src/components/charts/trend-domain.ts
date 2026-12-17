import type { TrendMode, TrendSeries } from "./chart-tones";

export interface TrendDomain {
  min: number;
  max: number;
}

function niceCeil(value: number): number {
  if (value <= 0) return 1;
  const exponent = Math.floor(Math.log10(value));
  const fraction = value / 10 ** exponent;
  const nice = fraction <= 1 ? 1 : fraction <= 2 ? 2 : fraction <= 5 ? 5 : 10;
  return nice * 10 ** exponent;
}

function safeValue(series: TrendSeries, idx: number): number | null {
  const raw = series.values[idx];
  return typeof raw === "number" && Number.isFinite(raw) ? raw : null;
}

export function computeTrendDomain(
  mode: TrendMode,
  series: TrendSeries[],
  count: number,
): TrendDomain {
  let rawMin = 0;
  let rawMax = 0;
  if (mode === "stacked") {
    for (let idx = 0; idx < count; idx += 1) {
      let positive = 0;
      let negative = 0;
      for (const item of series) {
        const value = safeValue(item, idx);
        if (value === null) continue;
        if (value >= 0) positive += value;
        else negative += value;
      }
      rawMax = Math.max(rawMax, positive);
      rawMin = Math.min(rawMin, negative);
    }
  } else {
    for (const item of series) {
      for (let idx = 0; idx < count; idx += 1) {
        const value = safeValue(item, idx);
        if (value === null) continue;
        rawMax = Math.max(rawMax, value);
        rawMin = Math.min(rawMin, value);
      }
    }
  }
  if (rawMin < 0 && rawMax > 0) {
    const limit = niceCeil(Math.max(-rawMin, rawMax));
    return { min: -limit, max: limit };
  }
  if (rawMax > 0) return { min: 0, max: niceCeil(rawMax) };
  if (rawMin < 0) return { min: -niceCeil(-rawMin), max: 0 };
  return { min: 0, max: 1 };
}
