import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "./styles/index.css";
import App from "./App";
import {
  applyRuntimeBrandMetadata,
  applyRuntimeBrandTokens,
  getRuntimeBrand,
  type BrandConfig,
} from "@/lib/brand";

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

function applyDevRuntimeBrand(brand: BrandConfig): void {
  applyRuntimeBrandTokens(brand);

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

  applyRuntimeBrandMetadata(brand, { fallbackFaviconHref: DEV_FAVICON_SVG_DATA_URI });
}

async function bootstrap(rootEl: HTMLElement): Promise<void> {
  if (import.meta.env.DEV) {
    await hydrateDevBrand();
  }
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
