import { initVChartArcoTheme } from "@visactor/vchart-arco-theme";

let initialized = false;

export function ensureVChartArcoTheme(): void {
  if (initialized || typeof document === "undefined" || !document.body) return;
  initialized = true;
  initVChartArcoTheme({ isWatchingMode: true });
}
