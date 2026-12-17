import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "./styles/index.css";
import App from "./App";
import { getRuntimeBrand, type BrandConfig } from "@/lib/brand";

const DEV_BRAND_TIMEOUT_MS = 2000;
const DEV_FAVICON_SVG_DATA_URI =
  "data:image/svg+xml,%3Csvg%20xmlns%3D%22http%3A%2F%2Fwww.w3.org%2F2000%2Fsvg%22%20viewBox%3D%220%200%2016%2016%22%3E%3C%2Fsvg%3E";
const HEX_COLOR_RE = /^#[0-9a-fA-F]{6}$/;

function hexToArcoChannels(hex: string): string {
  const value = hex.slice(1);
  const r = Number.parseInt(value.slice(0, 2), 16);
  const g = Number.parseInt(value.slice(2, 4), 16);
  const b = Number.parseInt(value.slice(4, 6), 16);
  return `${r}, ${g}, ${b}`;
}

async function hydrateDevBrand(): Promise<void> {
  if (!import.meta.env.DEV) return;
  if (!window.__BRAND__) {
    const controller = new AbortController();
    const timer = window.setTimeout(() => controller.abort(), DEV_BRAND_TIMEOUT_MS);
    try {
      const response = await fetch("/api/v1/brand", {
        cache: "no-store",
        signal: controller.signal,
      });
      if (response.ok) {
        const payload: unknown = await response.json();
        if (payload && typeof payload === "object") {
          window.__BRAND__ = payload as Partial<BrandConfig>;
        }
      }
    } catch {
      // Fall back to built-in defaults when the dev API proxy is unavailable.
    } finally {
      window.clearTimeout(timer);
    }
  }
  applyDevRuntimeBrand(getRuntimeBrand());
}

function applyDevBrandTokens(brand: BrandConfig): void {
  const existing = document.getElementById("brand-tokens");
  const isNamedHost = brand.host.toLowerCase() !== "default";
  const dark = isNamedHost && HEX_COLOR_RE.test(brand.accentDark) ? brand.accentDark : "";
  const light = isNamedHost && HEX_COLOR_RE.test(brand.accentLight) ? brand.accentLight : "";
  if (!dark && !light) {
    existing?.remove();
    return;
  }
  const style = existing instanceof HTMLStyleElement ? existing : document.createElement("style");
  style.id = "brand-tokens";
  const rules: string[] = [];
  if (light) rules.push(`html[data-theme="light"] body{--arcoblue-6:${hexToArcoChannels(light)};}`);
  if (dark) rules.push(`html[data-theme="dark"] body{--arcoblue-6:${hexToArcoChannels(dark)};}`);
  style.textContent = rules.join("");
  if (!style.isConnected) document.head.appendChild(style);
}

function applyDevRuntimeBrand(brand: BrandConfig): void {
  applyDevBrandTokens(brand);

  // Mirror the Go SSR theme bootstrap so the Vite preview matches release defaults.
  try {
    const params = new URLSearchParams(window.location.search);
    const queryTheme = params.get("theme");
    const storedTheme = window.localStorage.getItem("relaymux-theme");
    const path = window.location.pathname || "/";
    const fallbackTheme =
      path === "/" || path.startsWith("/docs")
        ? "light"
        : brand.defaultTheme === "light"
          ? "light"
          : "dark";
    const theme =
      queryTheme === "light" || queryTheme === "dark"
        ? queryTheme
        : storedTheme === "light" || storedTheme === "dark"
          ? storedTheme
          : fallbackTheme;
    document.documentElement.setAttribute("data-theme", theme);
  } catch {
    // Ignore storage or URL access restrictions.
  }

  document.title = brand.subtitle ? `${brand.brandName} — ${brand.subtitle}` : brand.brandName;
  const description = document.querySelector('meta[name="description"]');
  if (description) description.setAttribute("content", brand.description);
  let icon = document.querySelector<HTMLLinkElement>('link[rel="icon"]');
  if (!icon) {
    icon = document.createElement("link");
    icon.rel = "icon";
    document.head.appendChild(icon);
  }
  const hasSafeFavicon = Boolean(
    brand.faviconUrl && /^(https?:\/\/|\/(?!\/))/.test(brand.faviconUrl),
  );
  if (hasSafeFavicon) {
    icon.removeAttribute("type");
    icon.href = brand.faviconUrl;
  } else {
    icon.type = "image/svg+xml";
    icon.href = DEV_FAVICON_SVG_DATA_URI;
  }
}

function syncDocumentTheme(): void {
  const dark = document.documentElement.getAttribute("data-theme") !== "light";
  if (dark) {
    document.body.setAttribute("arco-theme", "dark");
  } else {
    document.body.removeAttribute("arco-theme");
  }
}

async function bootstrap(rootEl: HTMLElement): Promise<void> {
  if (import.meta.env.DEV) {
    await hydrateDevBrand();
  }
  syncDocumentTheme();
  createRoot(rootEl).render(
    <StrictMode>
      <App />
    </StrictMode>,
  );
}

const rootEl = document.getElementById("root");
if (!rootEl) {
  throw new Error("Missing #root mount element");
}

void bootstrap(rootEl);
