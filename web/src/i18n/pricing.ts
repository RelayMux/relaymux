import { useI18n } from "./index";
import { pricingEn, type PricingKey } from "./en-pricing";
import { pricingZh } from "./zh-pricing";

export function usePricingText() {
  const { locale } = useI18n();
  const dictionary = locale === "zh-CN" ? pricingZh : pricingEn;
  return (key: PricingKey): string => dictionary[key];
}
