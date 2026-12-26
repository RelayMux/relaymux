import { GitBranch, Pencil, Trash2 } from "lucide-react";
import { Badge, Button, ModelVendorIcon, StatusDot, type ColumnDef } from "@/components/ui";
import { formatMicroAmount } from "@/lib/api";
import type { PriceUnit } from "@/lib/catalog-pricing";
import { adminEnumLabel, adminModalityLabel, marginPresentation } from "./adminEnums";
import { AdminModelPriceCell } from "./AdminModelPriceCell";
import type { AdminMessageKey } from "./i18n";
import { formatRetailSpecSummary } from "./retailSpecForm";
import type { AdminModel, ModelMarginSummary } from "./types";

type AdminText = (key: AdminMessageKey) => string;

function renderModelMargin(summary: ModelMarginSummary | undefined, ta: AdminText) {
  const { tone, label } = marginPresentation(summary?.status ?? "cost_unknown", summary?.min_margin_bps, ta);
  return (
    <div className="flex flex-wrap gap-1" data-testid="model-margin-status">
      <Badge tone={tone} className="tabular-mono">{label}</Badge>
      {summary?.status === "lossy" && summary.has_lossy_override ? (
        <Badge tone="warning">{ta("marginAuditedOverride")}</Badge>
      ) : null}
    </div>
  );
}

function retailSummaryLabels(ta: AdminText) {
  return {
    perCall: ta("pricingPerCall"),
    perSecond: ta("pricingPerSecondSummary"),
    perImage: ta("pricingPerImageSummary"),
    per1KChars: ta("pricingPer1KCharsSummary"),
    tierCountSuffix: ta("pricingTierCountSuffix"),
  };
}

export function formatRetailPricing(model: AdminModel, currency: string, ta: AdminText, money = formatMicroAmount): string {
  if (model.billing_mode === "per_call") {
    return ta("pricingPerCall").replace("{amount}", money(model.fixed_micro, currency));
  }
  if (model.billing_mode === "items") {
    const formatted = formatRetailSpecSummary(model.retail_spec_json, currency, retailSummaryLabels(ta), money);
    return formatted?.summary ?? ta("pricingTieredSpec");
  }
  const input = money(model.input_micro_per_1m, currency);
  if (model.modality === "embedding") return ta("pricingEmbeddingSummary").replace("{input}", input);
  return ta("pricingTokenSummary")
    .replace("{input}", input)
    .replace("{output}", money(model.output_micro_per_1m, currency));
}

export function modelCatalogColumns(
  ta: AdminText,
  currency: string,
  priceUnit: PriceUnit,
  openPriceDetails: (id: string) => void,
  openRoutesInspector: (model: AdminModel) => void,
  openEditModel: (model: AdminModel) => void,
  handleDeleteModel: (id: string) => Promise<void>,
): ColumnDef<AdminModel>[] {
  return [
    {
      key: "model",
      header: ta("catalogColModel"),
      width: "15%",
      sortable: true,
      sortValue: (r) => r.id,
      cell: (r) => (
        <div className="min-w-0">
          <div className="flex min-w-0 items-center gap-2">
            <ModelVendorIcon modelId={r.id} displayName={r.display_name} size="sm" />
            <div className="truncate font-medium tabular-mono text-fg" title={r.id}>{r.id}</div>
          </div>
          {r.display_name && r.display_name !== r.id ? (
            <div className="truncate text-[12px] text-fg-2">{r.display_name}</div>
          ) : null}
          <Button type="button" size="sm" variant="ghost" className="mt-1 h-auto px-1 py-1 whitespace-normal text-xs"
            onClick={(event) => { event.stopPropagation(); openPriceDetails(r.id); }}>{ta("modelPriceDetails")}</Button>
        </div>
      ),
    },
    {
      key: "modality",
      header: ta("modalityLabel"),
      width: "8%",
      cell: (r) => <Badge className="max-w-full whitespace-normal [overflow-wrap:anywhere]">{adminModalityLabel(ta, r.modality)}</Badge>,
    },
    {
      key: "pricing",
      header: ta("modelPriceComparison"),
      width: "32%",
      cell: (r) => <AdminModelPriceCell model={r} baseCurrency={currency} unit={priceUnit} ta={ta} />,
    },
    {
      key: "margin-status",
      header: ta("modelMarginStatus"),
      width: "11%",
      cell: (r) => renderModelMargin(r.margin_summary, ta),
    },
    {
      key: "routing",
      header: ta("catalogColRouting"),
      width: "9%",
      cell: (r) => (
        <span className="[overflow-wrap:anywhere] text-[13px] text-fg-2">
          {r.sticky_enabled
            ? `${adminEnumLabel(ta, r.routing_strategy)}${ta("routingStickySuffix")}`
            : adminEnumLabel(ta, r.routing_strategy)}
        </span>
      ),
    },
    {
      key: "access",
      header: ta("catalogColAccess"),
      width: "10%",
      cell: (r) => (
        <div className="flex flex-wrap items-center gap-1.5">
          <StatusDot
            tone={r.enabled ? "healthy" : "neutral"}
            label={r.enabled ? ta("enabledLabel") : ta("disabledLabel")}
          />
          <Badge className="max-w-full whitespace-normal [overflow-wrap:anywhere]" tone={r.access_mode === "whitelist_only" ? "warning" : "neutral"}>
            {adminEnumLabel(ta, r.access_mode)}
          </Badge>
        </div>
      ),
    },
    {
      key: "actions",
      header: "",
      align: "right",
      hideable: false,
      cell: (r) => (
        <div className="flex flex-wrap items-center justify-end gap-1" onClick={(e) => e.stopPropagation()}>
          <Button
            type="button"
            size="sm"
            variant="secondary"
            data-testid="manage-model-routes"
            onClick={() => openRoutesInspector(r)}
          >
            <GitBranch className="h-3.5 w-3.5" />
            <span>{ta("catalogManageRoutes")}</span>
          </Button>
          <Button
            type="button"
            size="icon"
            variant="ghost"
            aria-label={`${ta("editRetailPricing")} ${r.id}`}
            onClick={() => openEditModel(r)}
          >
            <Pencil className="h-3.5 w-3.5 text-fg-2" />
          </Button>
          <Button
            type="button"
            size="icon"
            variant="ghost"
            aria-label={`${ta("modelsDeleteModelBtn")} ${r.id}`}
            onClick={() => void handleDeleteModel(r.id)}
          >
            <Trash2 className="h-3.5 w-3.5 text-negative-fg" />
          </Button>
        </div>
      ),
    },
  ];
}
