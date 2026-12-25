import { Badge } from "@/components/ui";
import { formatMicroAmount } from "@/lib/api";
import { marginPresentation } from "./adminEnums";
import { estimateRouteMargin, type CostSpecForm } from "./costSpecForm";
import { useAdminText } from "./i18n";
import type { AdminModel } from "./types";

export function RouteMarginPreview({
  model, cost, baseCurrency, fxRatePPM, marginFloorBPS,
}: {
  model: AdminModel;
  cost: CostSpecForm;
  baseCurrency: string;
  fxRatePPM: number;
  marginFloorBPS: number;
}) {
  const ta = useAdminText();
  const estimate = estimateRouteMargin(model, cost.raw, baseCurrency, fxRatePPM, marginFloorBPS);
  const amount = (micro: number) => formatMicroAmount(micro, baseCurrency);
  let detail = ta(cost.isAdvanced ? "routeMarginAdvancedUnavailable" : "routeMarginUnavailable");
  let badge = null;
  let background = "bg-surface";
  if (estimate.status === "monthly") {
    detail = ta("routeMarginMonthly").replace("{cost}", amount(estimate.costMicro));
  } else if (estimate.status !== "cost_unknown") {
    const { tone, label } = marginPresentation(estimate.status, estimate.marginBps, ta);
    background = {
      healthy: "bg-positive-bg",
      warning: "bg-warning-bg",
      danger: "bg-negative-bg",
      neutral: "bg-surface",
    }[tone];
    badge = <Badge tone={tone} className="tabular-mono">{label}</Badge>;
    detail = estimate.worstSpec
      ? ta("routeMarginWorstTier")
        .replace("{spec}", estimate.worstSpec)
        .replace("{retail}", amount(estimate.retailMicro))
        .replace("{cost}", amount(estimate.costMicro))
      : ta("routeMarginSamplePrices")
        .replace("{retail}", amount(estimate.retailMicro))
        .replace("{cost}", amount(estimate.costMicro));
  }
  return (
    <div
      aria-live="polite"
      className={`flex flex-wrap items-center justify-between gap-2 rounded-md p-3 sm:col-span-2 ${background}`}
      data-testid="route-margin-preview"
    >
      <div className="min-w-0">
        <div className="text-[14px] font-medium text-fg">{ta("routeMarginPreview")}</div>
        <div className="tabular-mono text-[12px] text-fg-2">{detail}</div>
      </div>
      {badge}
    </div>
  );
}
