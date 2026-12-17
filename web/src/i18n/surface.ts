import { useCallback } from "react";
import { useI18n } from "@/i18n";
import { surfaceEn, type SurfaceKey } from "./en-surface";
import { surfaceZh } from "./zh-surface";

export type { SurfaceKey } from "./en-surface";

export function useSurfaceText(): (key: SurfaceKey) => string {
  const { locale } = useI18n();
  return useCallback(
    (key: SurfaceKey) => (locale === "zh-CN" ? surfaceZh[key] : surfaceEn[key]) ?? surfaceEn[key],
    [locale],
  );
}
