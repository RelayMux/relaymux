import { useCallback, useRef } from "react";
import { useI18n, type Locale } from "@/i18n";
import { adminText, type AdminMessageKey } from "./i18n";
import { adminEnCommerce, type AdminCommerceKey } from "./i18n/en-commerce";
import { adminZhCommerce } from "./i18n/zh-commerce";

export type CommerceTextKey = AdminMessageKey | AdminCommerceKey;

function textFor(locale: Locale, key: CommerceTextKey): string {
  if (key in adminEnCommerce) {
    const commerceKey = key as AdminCommerceKey;
    return locale === "zh-CN"
      ? adminZhCommerce[commerceKey]
      : adminEnCommerce[commerceKey];
  }
  return adminText(locale, key as AdminMessageKey);
}

export function useCommerceText(): (key: CommerceTextKey) => string {
  const { locale } = useI18n();
  return useCallback((key: CommerceTextKey) => textFor(locale, key), [locale]);
}

export function useStableCommerceText(): (key: CommerceTextKey) => string {
  const ta = useCommerceText();
  const ref = useRef(ta);
  ref.current = ta;
  return useCallback((key: CommerceTextKey) => ref.current(key), []);
}
