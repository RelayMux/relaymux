import { useCallback } from "react";
import { useI18n } from "@/i18n";
import { storefrontEn, type StorefrontKey } from "./en-storefront";
import { storefrontZh } from "./zh-storefront";

export type { StorefrontKey } from "./en-storefront";

export function useStorefrontText(): (key: StorefrontKey) => string {
  const { locale } = useI18n();
  return useCallback((key: StorefrontKey) => (locale === "zh-CN" ? storefrontZh : storefrontEn)[key], [locale]);
}
