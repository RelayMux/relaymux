import { useCallback } from "react";
import { useI18n } from "@/i18n";
import { marketEn, type MarketKey } from "./en-market";
import { marketZh } from "./zh-market";

export type { MarketKey } from "./en-market";

export function useMarketText(): (key: MarketKey) => string {
  const { locale } = useI18n();
  return useCallback(
    (key: MarketKey) => (locale === "zh-CN" ? marketZh[key] : marketEn[key]) ?? marketEn[key],
    [locale],
  );
}
