import { useCallback } from "react";
import { useI18n, type Locale } from "@/i18n";
import { adminEn, type AdminMessageKey } from "./en";
import { adminZhCN } from "./zh-CN";

export { adminEn, adminZhCN, type AdminMessageKey };

export function adminText(locale: Locale, key: AdminMessageKey): string {
  return locale === "zh-CN" ? adminZhCN[key] : adminEn[key];
}

export function useAdminText(): (key: AdminMessageKey) => string {
  const { locale } = useI18n();
  return useCallback((key: AdminMessageKey) => adminText(locale, key), [locale]);
}
