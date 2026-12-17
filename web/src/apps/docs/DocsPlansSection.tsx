import { Badge, Button, EmptyState, Panel, PanelHeader } from "@/components/ui";
import { useI18n } from "@/i18n";
import { formatMicroAmount } from "@/lib/api";
import type { PublicPlan } from "./catalog";

export function DocsPlansSection({
  plans,
  currency,
  onOpenConsole,
}: {
  plans: PublicPlan[];
  currency: string;
  onOpenConsole: () => void;
}) {
  const { t } = useI18n();

  if (plans.length === 0) {
    return (
      <EmptyState
        title={t("docs.plansTitle")}
        description={t("docs.plansEmpty")}
      />
    );
  }

  return (
    <Panel id="subscription-plans">
      <PanelHeader title={t("docs.plansTitle")} />
      <div className="grid grid-cols-1 gap-4 p-4 md:grid-cols-3">
        {plans.map((plan) => (
          <div
            key={`${plan.id}-${plan.revision}`}
            className="flex flex-col justify-between gap-3 rounded-control border border-hairline bg-canvas p-4"
          >
            <div>
              <div className="flex items-center justify-between gap-2">
                <span className="text-[14px] font-medium text-primary">{plan.name}</span>
                <Badge tone="accent" className="tabular-mono">
                  {plan.duration_days}d
                </Badge>
              </div>
              <div className="mt-2 text-[20px] font-semibold text-primary tabular-mono">
                {formatMicroAmount(plan.price_micro, currency)}
              </div>
              <div className="mt-2 space-y-1 text-[12px] text-secondary tabular-mono">
                {plan.quota_5h_micro ? (
                  <div>5h Window: {formatMicroAmount(plan.quota_5h_micro, currency)}</div>
                ) : null}
                {plan.quota_7d_micro ? (
                  <div>7d Window: {formatMicroAmount(plan.quota_7d_micro, currency)}</div>
                ) : null}
              </div>
            </div>
            <Button variant="secondary" size="sm" onClick={onOpenConsole}>
              {t("common.openConsole")}
            </Button>
          </div>
        ))}
      </div>
    </Panel>
  );
}
