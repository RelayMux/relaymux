import { useCallback } from "react";
import { useI18n, type Locale } from "@/i18n";
import { adminEnCatalog } from "./en-catalog";
import { adminEnCommerce } from "./en-commerce";
import { adminEnCompute } from "./en-compute";
import { adminEnCore } from "./en-core";
import { adminEnOps } from "./en-ops";
import { adminEnTelemetry } from "./en-telemetry";
import { adminZhCatalog } from "./zh-catalog";
import { adminZhCommerce } from "./zh-commerce";
import { adminZhCompute } from "./zh-compute";
import { adminZhCore } from "./zh-core";
import { adminZhOps } from "./zh-ops";
import { adminZhTelemetry } from "./zh-telemetry";

export const adminEn = {
  ...adminEnCore,
  ...adminEnOps,
  ...adminEnTelemetry,
  ...adminEnCatalog,
  ...adminEnCommerce,
  ...adminEnCompute,
} as const;

export type AdminMessageKey = keyof typeof adminEn;

export const adminZhCN: Record<AdminMessageKey, string> = {
  ...adminZhCore,
  ...adminZhOps,
  ...adminZhTelemetry,
  ...adminZhCatalog,
  ...adminZhCommerce,
  ...adminZhCompute,
};

export function adminText(locale: Locale, key: AdminMessageKey): string {
  return locale === "zh-CN" ? adminZhCN[key] : adminEn[key];
}

export function useAdminText(): (key: AdminMessageKey) => string {
  const { locale } = useI18n();
  return useCallback((key: AdminMessageKey) => adminText(locale, key), [locale]);
}
