import { useCallback } from "react";
import { useI18n, type Locale } from "@/i18n";
import { adminEnCatalog, type AdminCatalogKey } from "./i18n/en-catalog";
import { adminZhCatalog } from "./i18n/zh-catalog";

export function adminCatalogText(locale: Locale, key: AdminCatalogKey): string {
  return locale === "zh-CN" ? adminZhCatalog[key] : adminEnCatalog[key];
}

export function useAdminCatalogText(): (key: AdminCatalogKey) => string {
  const { locale } = useI18n();
  return useCallback((key: AdminCatalogKey) => adminCatalogText(locale, key), [locale]);
}
