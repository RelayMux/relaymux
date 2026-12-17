import { ChevronDown } from "lucide-react";
import { useState } from "react";
import { Button, Panel } from "@/components/ui";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";

const STEPS = [
  { titleKey: "docs.onboardingStep1Title", bodyKey: "docs.onboardingStep1Body" },
  { titleKey: "docs.onboardingStep2Title", bodyKey: "docs.onboardingStep2Body" },
  { titleKey: "docs.onboardingStep3Title", bodyKey: "docs.onboardingStep3Body" },
] as const;

export function DocsOnboarding({ onOpenConsole }: { onOpenConsole: () => void }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(true);

  return (
    <Panel
      id="docs-quickstart-onboarding"
      data-testid="docs-quickstart-onboarding"
      className="min-w-0"
    >
      <div className="flex flex-wrap items-start justify-between gap-3 border-b border-hairline px-5 py-4">
        <div className="min-w-0">
          <h2 className="text-[16px] font-semibold text-primary">{t("docs.onboardingTitle")}</h2>
          <p className="mt-0.5 text-[13px] text-secondary">{t("docs.onboardingSubtitle")}</p>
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
          className="rm-view-enter grid list-none grid-cols-1 gap-5 p-5 md:grid-cols-3"
        >
          {STEPS.map((step, index) => (
            <li
              key={step.titleKey}
              data-testid={`docs-onboarding-step-${index + 1}`}
              className="flex min-w-0 flex-col gap-2"
            >
              <div className="flex items-center gap-2.5">
                <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded-control border border-accent-border bg-accent-subtle text-[12px] font-semibold text-accent tabular-mono">
                  {index + 1}
                </span>
                <span className="text-[14px] font-medium text-primary">{t(step.titleKey)}</span>
              </div>
              <p className="text-[14px] text-secondary">{t(step.bodyKey)}</p>
              {index === 0 ? (
                <div>
                  <Button size="sm" variant="secondary" onClick={onOpenConsole}>
                    {t("docs.onboardingOpenConsole")}
                  </Button>
                </div>
              ) : null}
            </li>
          ))}
        </ol>
      ) : null}
    </Panel>
  );
}
