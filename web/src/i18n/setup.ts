import { useI18n } from "@/i18n";
import { setupEn } from "./en-setup";
import { setupZh } from "./zh-setup";

export function useSetupText() {
  return useI18n().locale === "zh-CN" ? setupZh : setupEn;
}
