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

const DEFAULT_BRAND: BrandConfig = {
  host: "default",
  brandName: "RelayMux",
  subtitle: "Model-First AI Gateway",
  description:
    "Unified OpenAI, Anthropic, Gemini, and asynchronous multimodal endpoints under one API key.",
  accentDark: "#4C86C6",
  accentLight: "#2E64A4",
  faviconUrl: "",
  defaultTheme: "dark",
  apiBaseUrl: "https://api.relaymux.com/v1",
  commercialLicense: false,
  hideAttribution: false,
};

export function getRuntimeBrand(): BrandConfig {
  const injected = typeof window !== "undefined" ? window.__BRAND__ : undefined;
  const originFallback =
    typeof window !== "undefined" && window.location?.origin
      ? `${window.location.origin}/v1`
      : DEFAULT_BRAND.apiBaseUrl;

  return {
    host: injected?.host || DEFAULT_BRAND.host,
    brandName: injected?.brandName || DEFAULT_BRAND.brandName,
    subtitle: injected?.subtitle || DEFAULT_BRAND.subtitle,
    description: injected?.description || DEFAULT_BRAND.description,
    accentDark: injected?.accentDark || DEFAULT_BRAND.accentDark,
    accentLight: injected?.accentLight || DEFAULT_BRAND.accentLight,
    faviconUrl: injected?.faviconUrl || DEFAULT_BRAND.faviconUrl,
    defaultTheme: injected?.defaultTheme === "light" ? "light" : DEFAULT_BRAND.defaultTheme,
    apiBaseUrl: injected?.apiBaseUrl || originFallback,
    commercialLicense: Boolean(injected?.commercialLicense),
    hideAttribution: Boolean(injected?.commercialLicense && injected?.hideAttribution),
  };
}
