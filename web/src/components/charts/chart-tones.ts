export type ChartTone = "accent" | "healthy" | "warning" | "danger" | "secondary";

export type TrendMode = "line" | "bar" | "stacked";

export interface TrendSeries {
  key: string;
  label: string;
  tone?: ChartTone;
  values: Array<number | null>;
}

const TONE_COLOR: Record<ChartTone, string> = {
  accent: "rgb(var(--primary-6))",
  healthy: "rgb(var(--success-6))",
  warning: "rgb(var(--warning-6))",
  danger: "rgb(var(--danger-6))",
  // Native Arco purple stays distinct from the primary series and keeps
  // graphic contrast above 3:1 on both light and dark surfaces.
  secondary: "rgb(var(--purple-6))",
};

export function chartToneColor(tone: ChartTone | undefined): string {
  return TONE_COLOR[tone ?? "accent"];
}

let colorProbe: HTMLSpanElement | null = null;

/** Resolve a chart tone to the browser-computed color (Canvas cannot parse var()). */
export function resolvedChartToneColor(tone: ChartTone | undefined): string {
  const cssValue = chartToneColor(tone);
  if (typeof document === "undefined" || !document.body) return cssValue;
  if (!colorProbe) {
    colorProbe = document.createElement("span");
    colorProbe.setAttribute("aria-hidden", "true");
    colorProbe.style.position = "absolute";
    colorProbe.style.width = "0";
    colorProbe.style.height = "0";
    colorProbe.style.overflow = "hidden";
    colorProbe.style.pointerEvents = "none";
    colorProbe.style.visibility = "hidden";
    document.body.appendChild(colorProbe);
  }
  colorProbe.style.color = cssValue;
  const resolved = window.getComputedStyle(colorProbe).color;
  return resolved && resolved !== "rgba(0, 0, 0, 0)" ? resolved : cssValue;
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
