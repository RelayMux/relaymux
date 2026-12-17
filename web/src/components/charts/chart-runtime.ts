import { useEffect, useState } from "react";
import { chartToneColor, type ChartTone } from "./chart-tones";

const TONE_VAR: Record<ChartTone, string> = {
  accent: "--primary-6",
  healthy: "--success-6",
  warning: "--warning-6",
  danger: "--danger-6",
  secondary: "--purple-6",
};

function readBodyVariable(variable: string): string {
  if (typeof document === "undefined" || !document.body) return "";
  return getComputedStyle(document.body).getPropertyValue(variable).trim();
}

function normalizeCssColor(raw: string): string {
  if (!raw) return "";
  if (raw.includes("(") || raw.startsWith("#")) return raw;
  return `rgb(${raw})`;
}

export function resolveArcoColor(variable: string): string {
  return normalizeCssColor(readBodyVariable(variable));
}

export function resolveChartToneColor(
  tone: ChartTone | undefined,
  themeMode: string,
): string {
  const key = tone ?? "accent";
  if (themeMode === "dark" || themeMode === "light") {
    const resolved = resolveArcoColor(TONE_VAR[key]);
    if (resolved) return resolved;
  }
  return chartToneColor(key);
}

function readArcoThemeMode(): string {
  if (typeof document === "undefined" || !document.body) return "light";
  return document.body.getAttribute("arco-theme") === "dark" ? "dark" : "light";
}

export function useArcoThemeMode(): string {
  const [mode, setMode] = useState<string>(readArcoThemeMode);
  useEffect(() => {
    if (typeof document === "undefined" || !document.body) return;
    const body = document.body;
    const update = () => setMode(readArcoThemeMode());
    update();
    const ObserverCtor = window.MutationObserver;
    if (typeof ObserverCtor !== "function") return;
    const observer = new ObserverCtor(update);
    observer.observe(body, { attributes: true, attributeFilter: ["arco-theme"] });
    return () => observer.disconnect();
  }, []);
  return mode;
}

export function useReducedMotion(): boolean {
  const [reduced, setReduced] = useState<boolean>(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
      return false;
    }
    return window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  });
  useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
      return;
    }
    const query = window.matchMedia("(prefers-reduced-motion: reduce)");
    const update = () => setReduced(query.matches);
    update();
    if (typeof query.addEventListener === "function") {
      query.addEventListener("change", update);
      return () => query.removeEventListener("change", update);
    }
    query.addListener(update);
    return () => query.removeListener(update);
  }, []);
  return reduced;
}
