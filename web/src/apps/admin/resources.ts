import { useCallback } from "react";
import { useI18n } from "@/i18n";
import { adminEnResources, type AdminResourcesKey } from "./i18n/en-resources";
import { adminZhResources } from "./i18n/zh-resources";

export type { AdminResourcesKey } from "./i18n/en-resources";

export function useAdminResourcesText(): (key: AdminResourcesKey) => string {
  const { locale } = useI18n();
  return useCallback(
    (key: AdminResourcesKey) =>
      locale === "zh-CN" ? adminZhResources[key] : adminEnResources[key],
    [locale],
  );
}
