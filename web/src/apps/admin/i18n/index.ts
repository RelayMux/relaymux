import { useCallback } from "react";
import { useI18n, type Locale } from "@/i18n";
import { adminEnCatalog } from "./en-catalog";
import { adminEnCommerce } from "./en-commerce";
import { adminEnCompute } from "./en-compute";
import { adminEnComputeIter4 } from "./en-compute-iter4";
import { adminEnCore } from "./en-core";
import { adminEnM10 } from "./en-m10";
import { adminEnM11 } from "./en-m11";
import { adminEnM16 } from "./en-m16";
import { adminEnOps } from "./en-ops";
import { adminEnReferenceSync } from "./en-reference-sync";
import { adminEnRuntimeOps } from "./en-runtime-ops";
import { adminEnStatus } from "./en-status";
import { adminEnTelemetry } from "./en-telemetry";
import { adminZhCatalog } from "./zh-catalog";
import { adminZhCommerce } from "./zh-commerce";
import { adminZhCompute } from "./zh-compute";
import { adminZhComputeIter4 } from "./zh-compute-iter4";
import { adminZhCore } from "./zh-core";
import { adminZhM10 } from "./zh-m10";
import { adminZhM11 } from "./zh-m11";
import { adminZhM16 } from "./zh-m16";
import { adminZhOps } from "./zh-ops";
import { adminZhReferenceSync } from "./zh-reference-sync";
import { adminZhRuntimeOps } from "./zh-runtime-ops";
import { adminZhStatus } from "./zh-status";
import { adminZhTelemetry } from "./zh-telemetry";

export const adminEn = {
  ...adminEnCore,
  ...adminEnOps,
  ...adminEnTelemetry,
  ...adminEnCatalog,
  ...adminEnCommerce,
  ...adminEnCompute,
  ...adminEnComputeIter4,
  ...adminEnM10,
  ...adminEnM11,
  ...adminEnM16,
  ...adminEnReferenceSync,
  ...adminEnRuntimeOps,
  ...adminEnStatus,
} as const;

export type AdminMessageKey = keyof typeof adminEn;

export const adminZhCN: Record<AdminMessageKey, string> = {
  ...adminZhCore,
  ...adminZhOps,
  ...adminZhTelemetry,
  ...adminZhCatalog,
  ...adminZhCommerce,
  ...adminZhCompute,
  ...adminZhComputeIter4,
  ...adminZhM10,
  ...adminZhM11,
  ...adminZhM16,
  ...adminZhReferenceSync,
  ...adminZhRuntimeOps,
  ...adminZhStatus,
};

export function adminText(locale: Locale, key: AdminMessageKey): string {
  return locale === "zh-CN" ? adminZhCN[key] : adminEn[key];
}

export function useAdminText(): (key: AdminMessageKey) => string {
  const { locale } = useI18n();
  return useCallback((key: AdminMessageKey) => adminText(locale, key), [locale]);
}
