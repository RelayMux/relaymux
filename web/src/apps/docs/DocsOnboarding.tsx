import { ChevronDown } from "lucide-react";
import { useState } from "react";
import { Button } from "@/components/ui";
import { DocsCard, DocsText, DocsTitle } from "@/components/ui/docs-layout";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";

const STEPS = [
  { titleKey: "docs.onboardingStep1Title", bodyKey: "docs.onboardingStep1Body" },
  { titleKey: "docs.onboardingStep2Title", bodyKey: "docs.onboardingStep2Body" },
  { titleKey: "docs.onboardingStep3Title", bodyKey: "docs.onboardingStep3Body" },
] as const;

export function DocsOnboarding() {
  const { t } = useI18n();
  const [open, setOpen] = useState(true);

  return (
    <DocsCard
      id="docs-quickstart-onboarding"
      data-testid="docs-quickstart-onboarding"
      bodyStyle={{ padding: 0 }}
    >
      <div className="flex flex-wrap items-start justify-between gap-3 px-4 py-4 md:px-5">
        <div className="min-w-0">
          <DocsTitle>
            {t("docs.onboardingTitle")}
          </DocsTitle>
          <DocsText type="secondary" className="text-[13px]">
            {t("docs.onboardingSubtitle")}
          </DocsText>
        </div>
        <Button
          size="sm"
          variant="ghost"
          onClick={() => setOpen((prev) => !prev)}
          aria-expanded={open}
          aria-controls="docs-onboarding-steps"
          data-testid="docs-onboarding-toggle"
        >
          <span>{open ? t("docs.onboardingCollapse") : t("docs.onboardingExpand")}</span>
          <ChevronDown
            className={cn(
              "h-3.5 w-3.5 transition-transform duration-200",
              open ? "rotate-180" : "rotate-0",
            )}
          />
        </Button>
      </div>
      {open ? (
        <ol
          id="docs-onboarding-steps"
          className="m-0 grid list-none grid-cols-1 divide-y divide-arco-border-2 border-t border-arco-border-2 p-0 md:grid-cols-3 md:divide-x md:divide-y-0"
        >
          {STEPS.map((step, index) => (
            <li
              key={step.titleKey}
              data-testid={`docs-onboarding-step-${index + 1}`}
              className="flex min-w-0 flex-col gap-2 px-4 py-4 md:px-5"
            >
              <div className="flex items-center gap-2.5">
                <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded-arco-medium border border-arco-primary-light-3 bg-arco-primary-light-1 text-[12px] font-semibold text-arco-primary-6 tabular-mono">
                  {index + 1}
                </span>
                <span className="text-[14px] font-medium text-arco-text-1">
                  {t(step.titleKey)}
                </span>
              </div>
              <p className="m-0 text-[14px] leading-5 text-arco-text-2">{t(step.bodyKey)}</p>
            </li>
          ))}
        </ol>
      ) : null}
    </DocsCard>
  );
}
