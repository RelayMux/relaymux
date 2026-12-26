import { useCallback } from "react";
import { useI18n } from "@/i18n";
import { sparklineEn, type SparklineKey } from "./en-sparkline";
import { sparklineZh } from "./zh-sparkline";

export type { SparklineKey } from "./en-sparkline";

export function useSparklineText(): (key: SparklineKey) => string {
  const { locale } = useI18n();
  return useCallback(
    (key: SparklineKey) =>
      (locale === "zh-CN" ? sparklineZh[key] : sparklineEn[key]) ?? sparklineEn[key],
    [locale],
  );
}
