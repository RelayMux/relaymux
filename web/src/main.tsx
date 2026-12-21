import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "./styles/index.css";
import App from "./App";
import { getRuntimeBrand, type BrandConfig } from "@/lib/brand";

import { contrastForeground } from "@/lib/color";

const DEV_BRAND_TIMEOUT_MS = 2000;
const DEV_FAVICON_SVG_DATA_URI =
  "data:image/svg+xml,%3Csvg%20xmlns%3D%22http%3A%2F%2Fwww.w3.org%2F2000%2Fsvg%22%20viewBox%3D%220%200%2016%2016%22%3E%3C%2Fsvg%3E";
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
  if (brand.host.toLowerCase() === "default") {
    existing?.remove();
    return;
  }
  const style = existing instanceof HTMLStyleElement ? existing : document.createElement("style");
  style.id = "brand-tokens";
  style.textContent = (["dark", "light"] as const).map((theme) => {
    const accent = theme === "dark" ? brand.accentDark : brand.accentLight;
    return `html[data-theme="${theme}"]{--primary:${accent};--primary-fg:${contrastForeground(accent)};}`;
  }).join("");
  if (!style.isConnected) document.head.appendChild(style);
}

function applyDevRuntimeBrand(brand: BrandConfig): void {
  applyDevBrandTokens(brand);

  const query = new URLSearchParams(window.location.search).get("theme");
  let stored: string | null = null;
  try {
    stored = window.localStorage.getItem("relaymux-theme");
  } catch {
    // A disabled storage API still permits URL and brand preferences.
  }
  const theme = query === "light" || query === "dark" ? query
    : stored === "light" || stored === "dark" ? stored : brand.defaultTheme;
  document.documentElement.dataset.theme = theme;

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
