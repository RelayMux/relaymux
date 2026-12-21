import { Button, Panel } from "@/components/ui";
import { ChevronDown } from "lucide-react";
import { useState } from "react";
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
    <Panel bodyPadding="default"
      id="docs-quickstart-onboarding"
      data-testid="docs-quickstart-onboarding"
      bodyStyle={{ padding: 0 }}
    >
      <div className="flex flex-wrap items-start justify-between gap-3 px-4 py-4 md:px-5">
        <div className="min-w-0">
          <h2 className="text-base font-semibold text-fg">
            {t("docs.onboardingTitle")}
          </h2>
          <span className="text-fg-2 text-[13px]">
            {t("docs.onboardingSubtitle")}
          </span>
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
          className="m-0 grid list-none grid-cols-1 divide-y divide-border border-t border-border p-0 md:grid-cols-3 md:divide-x md:divide-y-0"
        >
          {STEPS.map((step, index) => (
            <li
              key={step.titleKey}
              data-testid={`docs-onboarding-step-${index + 1}`}
              className="flex min-w-0 flex-col gap-2 px-4 py-4 md:px-5"
            >
              <div className="flex items-center gap-2.5">
                <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded-md border border-primary-border bg-primary-soft text-[12px] font-semibold text-primary tabular-mono">
                  {index + 1}
                </span>
                <span className="text-[14px] font-medium text-fg">
                  {t(step.titleKey)}
                </span>
              </div>
              <p className="m-0 text-[14px] leading-5 text-fg-2">{t(step.bodyKey)}</p>
            </li>
          ))}
        </ol>
      ) : null}
    </Panel>
  );
}
