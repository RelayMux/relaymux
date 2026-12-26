import { useCallback } from "react";
import { useI18n } from "@/i18n";
import { playgroundEn, type PlaygroundMessageKey } from "./en-playground";
import { playgroundZh } from "./zh-playground";

export type { PlaygroundMessageKey } from "./en-playground";

export function usePlaygroundText(): (key: PlaygroundMessageKey) => string {
  const { locale } = useI18n();
  return useCallback(
    (key: PlaygroundMessageKey) => (locale === "zh-CN" ? playgroundZh[key] : playgroundEn[key]) ?? playgroundEn[key],
    [locale],
  );
}
