import { useCallback } from "react";
import { useI18n } from "@/i18n";
import { portalUsageEn, type PortalUsageKey } from "./en-portal-usage";
import { portalUsageZh } from "./zh-portal-usage";

export type { PortalUsageKey } from "./en-portal-usage";

export function usePortalUsageText(): (key: PortalUsageKey) => string {
  const { locale } = useI18n();
  return useCallback(
    (key: PortalUsageKey) =>
      (locale === "zh-CN" ? portalUsageZh[key] : portalUsageEn[key]) ?? portalUsageEn[key],
    [locale],
  );
}
