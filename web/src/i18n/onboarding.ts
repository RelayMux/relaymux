import { useCallback } from "react";
import { useI18n } from "@/i18n";
import { onboardingEn, type OnboardingKey } from "./en-onboarding";
import { onboardingZh } from "./zh-onboarding";

export type { OnboardingKey } from "./en-onboarding";

export function useOnboardingText(): (key: OnboardingKey) => string {
  const { locale } = useI18n();
  return useCallback(
    (key: OnboardingKey) =>
      (locale === "zh-CN" ? onboardingZh[key] : onboardingEn[key]) ?? onboardingEn[key],
    [locale],
  );
}
