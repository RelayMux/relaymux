import { useCallback } from "react";
import { useI18n, type Locale } from "@/i18n";
import { adminEnCore, type AdminCoreKey } from "./en-core";
import { adminEnOps, type AdminOpsKey } from "./en-ops";
import { adminZhCore } from "./zh-core";
import { adminZhOps } from "./zh-ops";

export const adminEn = { ...adminEnCore, ...adminEnOps } as const;
export const adminZhCN: Record<AdminCoreKey | AdminOpsKey, string> = {
  ...adminZhCore,
  ...adminZhOps,
};

export type AdminMessageKey = keyof typeof adminEn;

export function adminText(locale: Locale, key: AdminMessageKey): string {
  return locale === "zh-CN" ? adminZhCN[key] : adminEn[key];
}

export function useAdminText(): (key: AdminMessageKey) => string {
  const { locale } = useI18n();
  return useCallback((key: AdminMessageKey) => adminText(locale, key), [locale]);
}
