export type ChartTone = "accent" | "healthy" | "warning" | "danger" | "secondary";

export type TrendMode = "line" | "bar" | "stacked";

export interface TrendSeries {
  key: string;
  label: string;
  tone?: ChartTone;
  values: Array<number | null>;
}

export const TONE_STROKE: Record<ChartTone, string> = {
  accent: "stroke-accent",
  healthy: "stroke-healthy",
  warning: "stroke-warning",
  danger: "stroke-danger",
  secondary: "stroke-secondary",
};

export const TONE_FILL: Record<ChartTone, string> = {
  accent: "fill-accent",
  healthy: "fill-healthy",
  warning: "fill-warning",
  danger: "fill-danger",
  secondary: "fill-secondary",
};

export const TONE_BG: Record<ChartTone, string> = {
  accent: "bg-accent",
  healthy: "bg-healthy",
  warning: "bg-warning",
  danger: "bg-danger",
  secondary: "bg-secondary",
};

export function formatCompactNumber(value: number): string {
  const abs = Math.abs(value);
  if (abs >= 1_000_000_000) return `${(value / 1_000_000_000).toFixed(1).replace(/\.0$/, "")}B`;
  if (abs >= 1_000_000) return `${(value / 1_000_000).toFixed(1).replace(/\.0$/, "")}M`;
  if (abs >= 1_000) return `${(value / 1_000).toFixed(1).replace(/\.0$/, "")}k`;
  if (abs > 0 && abs < 1) return value.toFixed(2).replace(/0+$/, "").replace(/\.$/, "");
  if (Number.isInteger(value)) return String(value);
  return value.toFixed(1).replace(/\.0$/, "");
}
