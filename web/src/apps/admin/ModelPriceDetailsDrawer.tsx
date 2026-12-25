import { useEffect, useState } from "react";
import { Badge, Button, Drawer, PriceUnitToggle } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { formatCatalogRate, isTokenMeter, priceConditions, type PriceItem, type PriceUnit } from "@/lib/catalog-pricing";
import { useDisplayCurrency } from "@/lib/display-currency-context";
import type { AdminPriceDisplay } from "./AdminModelPriceCell";
import { adminPriceUnit, adminRetailItems, formatAdminPrice, parseAdminCost, priceMeterLabel, priceMeters,
  type AdminCostBook, type AdminPriceText } from "./adminCostItems";
import type { AdminModel, AdminRouteWithProvider } from "./types";

const number = (value: string | number) => BigInt(value).toLocaleString();

function rangeLabel(item: PriceItem, index: number, ta: AdminPriceText) {
  if (item.tiers.length === 1 && !Number(item.tiers[0].through)) return "";
  const previous = item.tiers[index - 1]?.through ?? 0;
  const upper = item.tiers[index].through;
  const lowerComparison = index === 0 && !item.incremental ? "≤" : "<";
  const range = upper && Number(upper) ? `${number(previous)} ${lowerComparison} x ≤ ${number(upper)}` : `x > ${number(previous)}`;
  const unit = !item.incremental ? ta("modelPriceTierContext") : isTokenMeter(item.meter) ? ta("modelPriceTierTokens") :
    item.meter.endsWith("_ms") ? "ms" : priceMeterLabel(item.meter, ta);
  return `${range} ${unit}`;
}

function MeterRates({ book, meter, missing, original, display }: {
  book: AdminCostBook; meter: string; missing: string; original?: boolean; display: AdminPriceDisplay;
}) {
  const items = book.items.filter((item) => item.meter === meter);
  if (items.length === 0) return <span className="text-fg-2">{missing}</span>;
  const { unit, currency, fx, ta } = display;
  return (
    <ul className="space-y-2">
      {items.map((item, index) => {
        const condition = priceConditions(item).map(({ name, value }) => `${name}: ${value}`).join(" · ");
        const bounds = [["modelPriceMinimum", item.min], ["modelPriceMaximum", item.max],
          ["modelPriceStep", item.step], ["modelPriceMaxPerUnit", item.max_per_unit]] as const;
        return (
          <li key={index}>
            {condition ? <div className="text-xs text-fg-2">{condition}</div> : null}
            {item.tiers.map((tier, idx) => (
              <div key={idx} className="flex flex-wrap items-baseline gap-x-2">
                <span className="[overflow-wrap:anywhere] tabular-mono">{formatAdminPrice(book, item, tier, unit, currency, fx)}</span>
                {original && currency !== book.currency ? (
                  <span className="text-xs text-fg-2" data-testid="admin-original-rate">
                    {book.currency} {formatAdminPrice(book, item, tier, unit, book.currency)}
                  </span>
                ) : null}
                <span className="text-xs text-fg-2">{rangeLabel(item, idx, ta)}</span>
              </div>
            ))}
            {bounds.map(([key, value]) => value && Number(value) > 0 ? (
              <span key={key} className="mr-2 text-xs text-fg-2">{ta(key)} {number(value)}</span>
            ) : null)}
          </li>
        );
      })}
    </ul>
  );
}

function ContractInfo({ book, ta }: { book: AdminCostBook; ta: AdminPriceText }) {
  return (
    <div className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-fg-2">
      <span>{ta("modelPriceOriginalCurrency")} {book.currency || ta("modelPriceMissing")}</span>
      {book.fixedRate ? <span>{ta("modelPriceFixedFx")} {formatCatalogRate(book.fixedRate, "", "")}</span> : null}
      {book.bundle ? <span>{ta("modelPriceBundle")} {number(book.bundle.points)} {ta("modelPricePoints")} / {formatCatalogRate(book.bundle.micro, book.currency, book.currency)}</span> : null}
      {book.specs.length > 0 ? <span>{ta("modelPriceSpecs")} {book.specs.map((spec) => Object.entries(spec).map(([key, value]) => `${key}: ${value}`).join(" · ")).join(" / ")}</span> : null}
    </div>
  );
}

function RouteMetadata({ id, provider, upstream, priority, weight, ta }: {
  id: string; provider: string; upstream: string; priority?: number; weight?: number; ta: AdminPriceText;
}) {
  return (
    <dl className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-fg-2">
      {([["providerLabel", provider], ["routeIdLabel", id], ["colUpstreamModel", upstream],
        ["colPriority", priority], ["colWeight", weight]] as const).map(([key, value]) => (
        <div key={key} className="min-w-0 [overflow-wrap:anywhere]"><dt className="inline font-medium">{ta(key)} </dt><dd className="inline">{value ?? "—"}</dd></div>
      ))}
    </dl>
  );
}

export function ModelPriceDetailsDrawer({ model, baseCurrency, unit, setUnit, onClose, ta }: {
  model: AdminModel; baseCurrency: string; unit: PriceUnit; setUnit: (unit: PriceUnit) => void;
  onClose: () => void; ta: AdminPriceText;
}) {
  const [routes, setRoutes] = useState<AdminRouteWithProvider[]>();
  const [routeError, setRouteError] = useState("");
  const { selected, select, fx } = useDisplayCurrency();
  const currency = selected || baseCurrency;
  const display = { unit, currency, fx, ta };
  const modelId = model.id;
  useEffect(() => {
    let current = true;
    apiRequest<{ data: AdminRouteWithProvider[] }>(`/api/v1/admin/models/${encodeURIComponent(modelId)}/routes`)
      .then(({ data }) => { if (current) setRoutes(data ?? []); })
      .catch((error: unknown) => { if (current) setRouteError(error instanceof ApiError ? error.message : ta("modelPriceRoutesError")); });
    return () => { current = false; };
  }, [modelId, ta]);

  const summary = model.margin_summary;
  const primaryId = summary?.primary_route_id;
  const primary = parseAdminCost(summary?.primary_cost_spec_json);
  const primaryRoute = routes?.find(({ route }) => route.id === primaryId)?.route;
  const retail = adminRetailItems(model, baseCurrency);
  const missing = ta("modelPriceMissing");
  return (
    <Drawer open onOpenChange={(open) => { if (!open) onClose(); }} title={ta("modelPriceDetails")} subtitle={model.id} width={920}>
      <div className="space-y-4">
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="outline" size="sm" aria-label={ta("modelPriceToggleCurrency")} disabled={!fx}
            onClick={() => select(currency === "CNY" ? "USD" : "CNY")}>{currency}</Button>
          <PriceUnitToggle unit={unit} onChange={setUnit} label={ta("modelPriceUnit")} testId="admin-price-detail-unit" />
          <span className="text-xs text-fg-2">{ta("modelPriceDisplayFx")} {fx ? formatCatalogRate(fx.rate_ppm, "", "") : "—"}</span>
        </div>

        <section className="space-y-2 rounded-lg border border-border p-3" data-testid="admin-primary-route">
          <h3 className="text-sm font-semibold">{ta(primaryId ? "modelPrimaryRoute" : "modelPriceNoPrimary")}</h3>
          {primaryId ? <>
            <RouteMetadata id={primaryId} provider={summary?.primary_provider_name || summary?.primary_provider_id || "—"}
              upstream={summary?.primary_upstream_model || "—"} priority={summary?.primary_priority} weight={primaryRoute?.weight} ta={ta} />
            <ContractInfo book={primary} ta={ta} />
          </> : null}
        </section>

        <table className="w-full table-fixed text-left text-sm" data-testid="admin-price-comparison">
          <thead className="bg-surface text-fg-2">
            <tr>{(["modelPriceMeter", "modelSitePrice", "modelPrimaryCost"] as const).map((key) => (
              <th key={key} scope="col" className="px-2 py-2">{ta(key)}</th>
            ))}</tr>
          </thead>
          <tbody>
            {priceMeters(retail, primary).map((meter) => (
              <tr key={meter} data-testid={`admin-detail-${meter}`} className="border-b border-border align-top">
                <th scope="row" className="px-2 py-2 font-medium">{priceMeterLabel(meter, ta)} <span className="text-xs text-fg-2">{adminPriceUnit(meter, unit, ta)}</span></th>
                <td className="px-2 py-2" data-testid="admin-detail-site"><MeterRates book={retail} meter={meter} missing={missing} display={display} /></td>
                <td className="px-2 py-2" data-testid="admin-detail-cost"><MeterRates book={primary} meter={meter} missing={primaryId ? missing : ta("modelPriceNoPrimary")} display={display} original /></td>
              </tr>
            ))}
          </tbody>
        </table>

        <section className="space-y-2">
          <h3 className="text-sm font-semibold">{ta("modelPriceAllRoutes")}</h3>
          {routeError ? <p role="alert" className="text-sm text-negative-fg">{routeError}</p> : null}
          {!routes && !routeError ? <p role="status" className="text-sm text-fg-2">{ta("loadingLabel")}</p> : null}
          {routes?.length === 0 ? <p className="text-sm text-fg-2">{ta("modelPriceNoRoutes")}</p> : null}
          {routes?.map(({ route, provider, provider_name }) => {
            const book = parseAdminCost(route.cost_spec_json);
            return (
              <article key={route.id} className="space-y-2 rounded-lg border border-border p-3" data-testid="admin-price-route">
                <div className="flex flex-wrap gap-2">
                  {route.id === primaryId ? <Badge tone="accent">{ta("modelPrimaryRoute")}</Badge> : null}
                  <Badge tone={route.enabled ? "healthy" : "neutral"}>{ta(route.enabled ? "enabledLabel" : "routeDisabledLabel")}</Badge>
                </div>
                <RouteMetadata id={route.id} provider={provider_name || provider?.name || route.provider_id} upstream={route.upstream_model}
                  priority={route.priority} weight={route.weight} ta={ta} />
                <ContractInfo book={book} ta={ta} />
                <dl className="grid grid-cols-[minmax(0,1fr)_minmax(0,2fr)] gap-2 text-sm">
                  {priceMeters(book).map((meter) => (
                    <div key={meter} className="contents">
                      <dt>{priceMeterLabel(meter, ta)} <span className="text-xs text-fg-2">{adminPriceUnit(meter, unit, ta)}</span></dt>
                      <dd><MeterRates book={book} meter={meter} missing={missing} display={display} original /></dd>
                    </div>
                  ))}
                </dl>
                {book.items.length === 0 ? <p className="text-sm text-fg-2">{missing}</p> : null}
              </article>
            );
          })}
        </section>
      </div>
    </Drawer>
  );
}
