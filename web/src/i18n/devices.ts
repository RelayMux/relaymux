import { useCallback } from "react";
import { useI18n } from "@/i18n";
import { devicesEn, type DevicesKey } from "./en-devices";
import { devicesZh } from "./zh-devices";

export type { DevicesKey } from "./en-devices";

export function useDevicesText(): (key: DevicesKey) => string {
  const { locale } = useI18n();
  return useCallback(
    (key: DevicesKey) => (locale === "zh-CN" ? devicesZh[key] : devicesEn[key]) ?? devicesEn[key],
    [locale],
  );
}
