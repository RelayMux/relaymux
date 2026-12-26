import { Check, Copy } from "lucide-react";
import type { ReactNode } from "react";
import { Badge, Button, Drawer, ModelVendorIcon } from "@/components/ui";
import { ModelFlowBadge } from "@/components/ui/model-catalog-card";
import { useI18n } from "@/i18n";
import { useStorefrontText } from "@/i18n/storefront";
import { useSurfaceText } from "@/i18n/surface";
import type { CatalogRow } from "./catalog";
import { DocsModelPrice } from "./DocsModelPrice";
import { useCopyFeedback } from "./m6-copy";
import { formatLatency, formatThroughput } from "./m6-metrics";
import type { PriceUnit, PublicModelMetric } from "./m6-types";

export function ModelCompareDrawer({ models, metrics, currency, priceUnit, open, onOpenChange }: {
  models: CatalogRow[];
  metrics: Record<string, PublicModelMetric>;
  currency: string;
  priceUnit: PriceUnit;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { t } = useI18n();
  const ts = useStorefrontText();
  const tx = useSurfaceText();
  const { copiedKey, copyText } = useCopyFeedback();
  const rows: Array<{ label: string; cell: (model: CatalogRow) => ReactNode }> = [
    {
      label: ts("sfBillingMode"),
      cell: (model) => ts(model.billingMode === "items" ? "sfPerUnit" : model.billingMode === "per_call" ? "sfPerCall" : "sfPerToken"),
    },
    {
      label: t("docs.price"),
      cell: (model) => <DocsModelPrice model={model} currency={currency} unit={priceUnit} align="left" />,
    },
    {
      label: t("common.modality"),
      cell: (model) => <ModelFlowBadge entry={model.catalog} />,
    },
    {
      label: ts("sfLatency24h"),
      cell: (model) => formatLatency(metrics[model.id]?.avg_latency_ms),
    },
    {
      label: ts("sfThroughput24h"),
      cell: (model) => formatThroughput(metrics[model.id]?.avg_tps),
    },
    {
      label: t("docs.capabilities"),
      cell: (model) => (
        <div className="flex flex-wrap gap-1">
          {model.capabilities.map((capability) => <Badge key={capability}>{tx(capability)}</Badge>)}
        </div>
      ),
    },
  ];

  return (
    <Drawer open={open} onOpenChange={onOpenChange} title={ts("sfCompareModels")} width="min(1040px, 100vw)">
      <div data-testid="docs-compare-drawer" className="overflow-x-auto rounded-lg border border-border"
        role="region" aria-label={ts("sfCompareModels")} tabIndex={0}>
        <table className="w-full border-collapse text-left text-sm">
          <thead className="bg-surface">
            <tr>
              <th scope="col" className="min-w-32 p-3 align-top text-fg-2">{ts("sfComparisonMetric")}</th>
              {models.map((model) => (
                <th key={model.id} scope="col" className="min-w-40 border-l border-border p-3 align-top">
                  <div className="flex items-center gap-2">
                    <ModelVendorIcon modelId={model.id} series={model.catalog.series} displayName={model.displayName} size="md" />
                    <div className="min-w-0 break-words">{model.displayName}</div>
                  </div>
                  <div className="mt-1 break-all text-xs font-normal text-fg-2 tabular-mono">{model.id}</div>
                  <Button size="sm" variant="ghost" className="mt-1"
                    aria-label={`${t("docs.copyModelId")} ${model.id}`} onClick={() => void copyText(model.id, model.id)}>
                    {copiedKey === model.id ? <Check className="size-3.5" aria-hidden="true" /> : <Copy className="size-3.5" aria-hidden="true" />}
                    {copiedKey === model.id ? t("common.copied") : t("docs.copyModelId")}
                  </Button>
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map((row) => (
              <tr key={row.label} className="border-t border-border">
                <th scope="row" className="p-3 align-top font-medium text-fg-2">{row.label}</th>
                {models.map((model) => (
                  <td key={model.id} className="border-l border-border p-3 align-top tabular-nums">{row.cell(model)}</td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Drawer>
  );
}
