import { useI18n } from "@/i18n";
import type { PricingKey } from "@/i18n/en-pricing";
import { usePricingText } from "@/i18n/pricing";
import {
  catalogPriceItems, formatCatalogRate, isTokenMeter, priceBasis, priceConditions, rateQuantity,
  type CatalogPriceModel, type PriceItem, type PriceUnit,
} from "@/lib/catalog-pricing";
import { useDisplayCurrency } from "@/lib/display-currency-context";

const units: Record<string, PricingKey> = {
  calls: "perCall", images: "perImage", audio_ms: "perSecond", input_video_ms: "perSecond", output_video_ms: "perSecond",
  characters: "perCharacters", searches: "perSearch", documents: "perDocument",
};

export function CatalogPriceComparison({ model, currency, unit, showSource = false, align = "left" }: {
  model: CatalogPriceModel;
  currency: string;
  unit: PriceUnit;
  showSource?: boolean;
  align?: "left" | "right";
}) {
  const { locale, t } = useI18n();
  const tp = usePricingText();
  const { selected, fx } = useDisplayCurrency();
  const rows = catalogPriceItems(model, currency);
  const official = rows.some((row) => row.official) ? model.official_reference : undefined;

  function unitLabel(meter: string) {
    return isTokenMeter(meter) ? tp(unit === "1m" ? "per1M" : "per1K") : units[meter] ? tp(units[meter]) : "";
  }

  function amount(item: PriceItem, tier: number, source: string) {
    const tokenThousands = isTokenMeter(item.meter) && unit === "1k";
    return formatCatalogRate(item.tiers[tier].price_micro, source, selected, fx,
      rateQuantity(item.meter, unit), priceBasis(item), tokenThousands ? 5 : 2);
  }

  if (!rows.length) return <span className="text-fg-2">{t("portal.tieredItemized")}</span>;

  return (
    <div data-testid="catalog-prices" className={`min-w-0 space-y-2 text-[12px] ${align === "right" ? "text-right" : "text-left"}`}>
      {rows.map(({ key, item, currency, exclusive, official: reference }) => (
        <div key={key} data-price-meter={item.meter} className="min-w-0 space-y-0.5">
          <div className="break-words font-medium text-fg-2">
            {tp(item.meter as PricingKey) ?? item.meter} · {unitLabel(item.meter)}
            {priceConditions(item).map(({ name, value }) => ` · ${name}: ${value}`).join("")}
          </div>
          {item.tiers.map((tier, index) => {
            const lower = String(item.tiers[index - 1]?.through ?? "");
            const upper = String(tier.through ?? 0);
            const bracket = upper !== "0" ? tp(lower ? "range" : "through").replace("{from}", lower).replace("{to}", upper)
              : lower ? tp("above").replace("{from}", lower) : "";
            return (
              <div key={upper}>
                {bracket ? <div className="text-fg-2">{bracket}{item.incremental ? ` · ${tp("graduated")}` : ""}</div> : null}
                <div className={`flex flex-wrap items-baseline gap-x-3 gap-y-0.5 ${align === "right" ? "justify-end" : ""}`}>
                  <span className="text-fg-2">
                    {tp(exclusive ? "exclusive" : "site")} <span data-testid="catalog-site-amount" className="text-fg tabular-mono">
                      {exclusive ? amount(exclusive.item, index, exclusive.currency) : amount(item, index, currency)}
                    </span>
                  </span>
                  {reference ? <span className="text-fg-2">
                    {tp("official")} <span data-testid="catalog-official-amount" className="text-fg tabular-mono">
                      {amount(reference.item, index, reference.currency)}
                    </span>
                  </span> : null}
                </div>
              </div>
            );
          })}
        </div>
      ))}
      {showSource && official ? (
        <div data-testid="catalog-reference-source" className="flex flex-wrap gap-x-3 text-fg-2">
          <span>{tp("source")} {official.source_url?.startsWith("https://")
            ? <a href={official.source_url} target="_blank" rel="noreferrer" className="text-primary underline">{official.source_name}</a>
            : official.source_name}</span>
          <span>{tp("updated")} <time dateTime={official.updated_at}>
            {new Date(official.updated_at).toLocaleDateString(locale, { timeZone: "UTC", dateStyle: "medium" })}
          </time></span>
        </div>
      ) : null}
    </div>
  );
}
