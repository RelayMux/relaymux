import type { ThemeMode } from "@/lib/brand";
import palettes from "./openrouter-themes.json";

export type ChartTone = "accent" | "healthy" | "warning" | "danger" | "secondary";

export type TrendMode = "line" | "bar" | "stacked";

export interface TrendSeries {
  key: string;
  label: string;
  tone?: ChartTone;
  values: Array<number | null>;
}

const TONE_TOKEN = {
  accent: "primary",
  healthy: "positive",
  warning: "warning",
  danger: "negative",
  secondary: "info",
} as const;

export function chartToneColor(tone: ChartTone | undefined): string {
  return `var(--${TONE_TOKEN[tone ?? "accent"]})`;
}

export function readChartTheme(): ThemeMode {
  return typeof document !== "undefined" && document.documentElement.dataset.theme === "light"
    ? "light" : "dark";
}

export function resolveChartToken(token: keyof typeof palettes.dark, mode = readChartTheme()): string {
  const color = typeof document !== "undefined" && getComputedStyle(document.documentElement)
    .getPropertyValue(`--${token}`).trim();
  return color || palettes[mode][token];
}

export function resolvedChartToneColor(tone: ChartTone | undefined): string {
  return resolveChartToken(TONE_TOKEN[tone ?? "accent"]);
}

export function formatCompactNumber(value: number): string {
  const abs = Math.abs(value);
  if (abs >= 1_000_000_000) return `${(value / 1_000_000_000).toFixed(1).replace(/\.0$/, "")}B`;
  if (abs >= 1_000_000) return `${(value / 1_000_000).toFixed(1).replace(/\.0$/, "")}M`;
  if (abs >= 1_000) return `${(value / 1_000).toFixed(1).replace(/\.0$/, "")}k`;
  if (abs > 0 && abs < 1) return value.toFixed(2).replace(/0+$/, "").replace(/\.$/, "");
  if (Number.isInteger(value)) return String(value);
  return value.toFixed(1).replace(/\.0$/, "");
}
