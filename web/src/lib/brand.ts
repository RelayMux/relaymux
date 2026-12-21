import { contrastForeground, sanitizeHexColor } from "./color";

export type ThemeMode = "dark" | "light";

export interface BrandConfig {
  host: string;
  brandName: string;
  subtitle: string;
  description: string;
  accentDark: string;
  accentLight: string;
  faviconUrl: string;
  defaultTheme: ThemeMode;
  apiBaseUrl: string;
  commercialLicense: boolean;
  hideAttribution: boolean;
}

declare global {
  interface Window {
    __BRAND__?: Partial<BrandConfig>;
  }
}

export const BRAND_UPDATED_EVENT = "relaymux:brand-updated";

const LEGACY_SEEDED_ACCENT_DARK = "#4C86C6";
const LEGACY_SEEDED_ACCENT_LIGHT = "#2E64A4";

const DEFAULT_BRAND: BrandConfig = {
  host: "default",
  brandName: "RelayMux",
  subtitle: "Model-First AI Gateway",
  description:
    "Unified OpenAI, Anthropic, Gemini, and asynchronous multimodal endpoints under one API key.",
  accentDark: "#C8FF00",
  accentLight: "#7624F4",
  faviconUrl: "",
  defaultTheme: "dark",
  apiBaseUrl: "https://api.relaymux.com/v1",
  commercialLicense: false,
  hideAttribution: false,
};

export function normalizeBrandAccents(
  host: string,
  accentDark: unknown,
  accentLight: unknown,
): { accentDark: string; accentLight: string } {
  const normalizedHost = host.trim().toLowerCase() || DEFAULT_BRAND.host;
  const dark = sanitizeHexColor(accentDark, DEFAULT_BRAND.accentDark);
  const light = sanitizeHexColor(accentLight, DEFAULT_BRAND.accentLight);
  if (
    normalizedHost === DEFAULT_BRAND.host &&
    dark === LEGACY_SEEDED_ACCENT_DARK &&
    light === LEGACY_SEEDED_ACCENT_LIGHT
  ) {
    return {
      accentDark: DEFAULT_BRAND.accentDark,
      accentLight: DEFAULT_BRAND.accentLight,
    };
  }
  return { accentDark: dark, accentLight: light };
}

export function hasCustomBrandAccents(
  brand: Pick<BrandConfig, "accentDark" | "accentLight">,
): boolean {
  const dark = sanitizeHexColor(brand.accentDark, DEFAULT_BRAND.accentDark);
  const light = sanitizeHexColor(brand.accentLight, DEFAULT_BRAND.accentLight);
  return dark !== DEFAULT_BRAND.accentDark || light !== DEFAULT_BRAND.accentLight;
}

export function getRuntimeBrand(): BrandConfig {
  const injected = typeof window !== "undefined" ? window.__BRAND__ : undefined;
  const host = (typeof injected?.host === "string" ? injected.host.trim() : "") || DEFAULT_BRAND.host;
  const { accentDark, accentLight } = normalizeBrandAccents(
    host,
    injected?.accentDark,
    injected?.accentLight,
  );
  const originFallback =
    typeof window !== "undefined" && window.location?.origin
      ? `${window.location.origin}/v1`
      : DEFAULT_BRAND.apiBaseUrl;

  return {
    host,
    brandName: injected?.brandName || DEFAULT_BRAND.brandName,
    subtitle: injected?.subtitle || DEFAULT_BRAND.subtitle,
    description: injected?.description || DEFAULT_BRAND.description,
    accentDark,
    accentLight,
    faviconUrl: injected?.faviconUrl || DEFAULT_BRAND.faviconUrl,
    defaultTheme: injected?.defaultTheme === "light" ? "light" : DEFAULT_BRAND.defaultTheme,
    apiBaseUrl: injected?.apiBaseUrl || originFallback,
    commercialLicense: Boolean(injected?.commercialLicense),
    hideAttribution: Boolean(injected?.commercialLicense && injected?.hideAttribution),
  };
}

export function applyRuntimeBrandTokens(
  brand: Pick<BrandConfig, "host" | "accentDark" | "accentLight">,
): void {
  if (typeof document === "undefined") return;
  const normalizedHost = brand.host.trim().toLowerCase() || DEFAULT_BRAND.host;
  const { accentDark, accentLight } = normalizeBrandAccents(
    normalizedHost,
    brand.accentDark,
    brand.accentLight,
  );
  const existing = document.getElementById("brand-tokens");
  if (
    normalizedHost === DEFAULT_BRAND.host &&
    !hasCustomBrandAccents({ accentDark, accentLight })
  ) {
    existing?.remove();
    return;
  }
  const style = existing instanceof HTMLStyleElement ? existing : document.createElement("style");
  style.id = "brand-tokens";
  style.textContent = (["dark", "light"] as const)
    .map((theme) => {
      const accent = theme === "dark" ? accentDark : accentLight;
      return `html[data-theme="${theme}"]{--primary:${accent};--primary-fg:${contrastForeground(accent)};}`;
    })
    .join("");
  if (!style.isConnected) document.head.appendChild(style);
}

export function applyRuntimeBrandMetadata(
  brand: BrandConfig,
  options?: { fallbackFaviconHref?: string },
): void {
  if (typeof document === "undefined") return;
  document.title = brand.subtitle ? `${brand.brandName} — ${brand.subtitle}` : brand.brandName;
  const description = document.querySelector('meta[name="description"]');
  if (description) description.setAttribute("content", brand.description);

  const hasSafeFavicon = Boolean(
    brand.faviconUrl && /^(https?:\/\/|\/(?!\/))/.test(brand.faviconUrl),
  );
  if (!hasSafeFavicon && !options?.fallbackFaviconHref) return;

  let icon = document.querySelector<HTMLLinkElement>('link[rel="icon"]');
  if (!icon) {
    icon = document.createElement("link");
    icon.rel = "icon";
    document.head.appendChild(icon);
  }
  if (hasSafeFavicon) {
    icon.removeAttribute("type");
    icon.href = brand.faviconUrl;
  } else if (options?.fallbackFaviconHref) {
    icon.type = "image/svg+xml";
    icon.href = options.fallbackFaviconHref;
  }
}

export function applyRuntimeBrand(next: Partial<BrandConfig>): BrandConfig {
  if (typeof window !== "undefined") {
    window.__BRAND__ = next;
  }
  const resolved = getRuntimeBrand();
  applyRuntimeBrandTokens(resolved);
  applyRuntimeBrandMetadata(resolved);
  if (typeof window !== "undefined") {
    window.dispatchEvent(new CustomEvent<BrandConfig>(BRAND_UPDATED_EVENT, { detail: resolved }));
  }
  return resolved;
}
