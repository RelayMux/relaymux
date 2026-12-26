import { Badge } from "@/components/ui";
import { formatMicroAmount } from "@/lib/api";
import { useDisplayCurrency } from "@/lib/display-currency-context";
import { marginPresentation } from "./adminEnums";
import { estimateRouteMargin, type CostSpecForm } from "./costSpecForm";
import { CurrencyConversionHint } from "./CurrencyConversionHint";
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
  const { selected } = useDisplayCurrency();
  const estimate = estimateRouteMargin(model, cost.raw, baseCurrency, fxRatePPM, marginFloorBPS);
  const amount = (micro: number) => formatMicroAmount(micro, baseCurrency);
  const showFxHint =
    (selected === "USD" || selected === "CNY") &&
    (baseCurrency === "USD" || baseCurrency === "CNY") &&
    selected !== baseCurrency;

  let detail = ta(cost.isAdvanced ? "routeMarginAdvancedUnavailable" : "routeMarginUnavailable");
  let badge = null;
  let background = "bg-surface";
  let fxHintNode = null;

  if (estimate.status === "monthly") {
    detail = ta("routeMarginMonthly").replace("{cost}", amount(estimate.costMicro));
    if (showFxHint) {
      fxHintNode = (
        <div className="mt-0.5 flex flex-wrap items-center gap-x-2 text-[11px] text-fg-3 tabular-mono" data-testid="route-margin-fx-hint">
          <span>{ta("refSyncMarginFxMonthlyLabel")}</span>
          <CurrencyConversionHint micro={estimate.costMicro} baseCurrency={baseCurrency} fxRatePPM={fxRatePPM} testId="route-margin-fx-monthly" />
        </div>
      );
    }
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
    if (showFxHint) {
      fxHintNode = (
        <div className="mt-0.5 flex flex-wrap items-center gap-x-2 text-[11px] text-fg-3 tabular-mono" data-testid="route-margin-fx-hint">
          <span className="inline-flex items-center gap-1">
            <span>{ta("refSyncMarginFxRetailLabel")}</span>
            <CurrencyConversionHint micro={estimate.retailMicro} baseCurrency={baseCurrency} fxRatePPM={fxRatePPM} testId="route-margin-fx-retail" />
          </span>
          <span>·</span>
          <span className="inline-flex items-center gap-1">
            <span>{ta("refSyncMarginFxCostLabel")}</span>
            <CurrencyConversionHint micro={estimate.costMicro} baseCurrency={baseCurrency} fxRatePPM={fxRatePPM} testId="route-margin-fx-cost" />
          </span>
        </div>
      );
    }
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
        {fxHintNode}
      </div>
      {badge}
    </div>
  );
}
