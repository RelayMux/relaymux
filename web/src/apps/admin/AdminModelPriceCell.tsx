import { Badge } from "@/components/ui";
import { priceBasis, priceConditions, type PriceItem, type PriceUnit } from "@/lib/catalog-pricing";
import { useDisplayCurrency, type DisplayFX } from "@/lib/display-currency-context";
import { adminPriceUnit, adminRetailItems, formatAdminPrice, parseAdminCost, priceMeterLabel, priceMeters,
  type AdminCostBook, type AdminPriceText } from "./adminCostItems";
import type { AdminModel } from "./types";

function formatMultiplierPPM(ppm?: number): string {
  if (!ppm || !Number.isSafeInteger(ppm) || ppm <= 0) return "1×";
  const exact = BigInt(ppm);
  const whole = exact / 1_000_000n;
  const frac = (exact % 1_000_000n).toString().padStart(6, "0").replace(/0+$/, "");
  return `${whole}${frac ? `.${frac}` : ""}×`;
}

export type AdminPriceDisplay = { unit: PriceUnit; currency: string; fx?: DisplayFX; ta: AdminPriceText };

export const priceComparisonGrid = "grid grid-cols-[minmax(0,0.9fr)_repeat(2,minmax(0,1fr))] items-start gap-x-2";

function compactRate(items: PriceItem[], book: AdminCostBook, { unit, currency, fx, ta }: AdminPriceDisplay, missing: string) {
  const rates = items.flatMap((item) => item.tiers.map((tier) => ({ item, tier })));
  if (rates.length === 0) return { amount: missing, tiered: false };
  rates.sort((a, b) => {
    const diff = BigInt(a.tier.price_micro) * priceBasis(b.item) - BigInt(b.tier.price_micro) * priceBasis(a.item);
    return diff === 0n ? 0 : diff > 0n ? 1 : -1;
  });
  const first = rates[0];
  const last = rates[rates.length - 1];
  const low = formatAdminPrice(book, first.item, first.tier, unit, currency, fx);
  const high = formatAdminPrice(book, last.item, last.tier, unit, currency, fx);
  return { amount: low === high ? low : `${low}–${high}`,
    tiered: rates.length > 1 || book.specs.length > 0 || items.some((item) => priceConditions(item).length > 0),
    hint: ta("modelPriceTiered") + (rates.length > 1 ? ta("pricingTierCountSuffix").replace("{count}", String(rates.length)) : "") };
}

export function AdminModelPriceCell({ model, baseCurrency, unit, ta }: {
  model: AdminModel; baseCurrency: string; unit: PriceUnit; ta: AdminPriceText;
}) {
  const { selected, fx } = useDisplayCurrency();
  const currency = selected || baseCurrency;
  const display = { unit, currency, fx, ta };
  const retail = adminRetailItems(model, baseCurrency);
  const summary = model.margin_summary;
  const primary = parseAdminCost(summary?.primary_cost_spec_json);
  const allMeters = priceMeters(retail, primary);
  const meters = allMeters.filter((meter) => !meter.startsWith("cache_") && meter !== "reasoning_tokens");
  const missing = ta("modelPriceMissing");
  const noPrimary = ta(summary?.primary_route_id ? "modelPriceMissing" : "modelPriceNoPrimary");
  return (
    <div data-testid="admin-model-price" className="space-y-1 text-xs">
      <div className={`${priceComparisonGrid} font-medium text-fg-2`}>
        <span className="flex flex-wrap items-center gap-1">
          <span>{currency}</span>
          {model.reference_pricing?.pricing_mode === "follow_reference" ? (
            <Badge tone="accent" className="px-1 py-0 text-[10px] tabular-mono" data-testid="model-follow-multiplier-badge">
              {ta("refSyncModeFollowShort")} {formatMultiplierPPM(model.reference_pricing.multiplier_ppm)}
            </Badge>
          ) : null}
        </span>
        <span>{ta("modelSitePrice")}</span><span>{ta("modelPrimaryCost")}</span>
      </div>
      {(meters.length > 0 ? meters : allMeters).map((meter) => {
        const site = compactRate(retail.items.filter((item) => item.meter === meter), retail, display, missing);
        const cost = compactRate(primary.items.filter((item) => item.meter === meter), primary, display, noPrimary);
        return (
          <div key={meter} className={priceComparisonGrid} data-testid={`admin-price-${meter}`}>
            <div className="text-fg-2">
              <span>{priceMeterLabel(meter, ta)}</span>{" "}
              <span className="whitespace-nowrap">{adminPriceUnit(meter, unit, ta)}</span>
            </div>
            {[site, cost].map(({ amount, tiered, hint }, index) => (
              <div key={index}>
                <span className="[overflow-wrap:anywhere] tabular-mono" data-testid={index === 0 ? "admin-site-rate" : "admin-primary-rate"}>{amount}</span>
                {tiered ? <div className="text-fg-2">{hint}</div> : null}
              </div>
            ))}
          </div>
        );
      })}
      {allMeters.length === 0 ? <div className={priceComparisonGrid}><span /><span>{missing}</span><span>{noPrimary}</span></div> : null}
    </div>
  );
}
