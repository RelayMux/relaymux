import { useCallback } from "react";
import { useI18n } from "@/i18n";
import { usageEn, type UsageMessageKey } from "./en-usage";
import { usageZh } from "./zh-usage";

export type { UsageMessageKey } from "./en-usage";

export function useUsageText(): (key: UsageMessageKey) => string {
  const { locale } = useI18n();
  return useCallback(
    (key: UsageMessageKey) => (locale === "zh-CN" ? usageZh[key] : usageEn[key]) ?? usageEn[key],
    [locale],
  );
}
