import { useCallback } from "react";
import { useI18n } from "@/i18n";
import { chatEn, type ChatMessageKey } from "./en-chat";
import { chatZh } from "./zh-chat";

export type { ChatMessageKey } from "./en-chat";

export function useChatText(): (key: ChatMessageKey) => string {
  const { locale } = useI18n();
  return useCallback(
    (key: ChatMessageKey) => (locale === "zh-CN" ? chatZh[key] : chatEn[key]) ?? chatEn[key],
    [locale],
  );
}
