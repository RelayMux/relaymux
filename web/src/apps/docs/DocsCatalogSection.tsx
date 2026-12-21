import { Check, ChevronRight, Copy } from "lucide-react";
import { useState } from "react";
import { Badge, Button, type ColumnDef } from "@/components/ui";
import { ModelCatalog } from "@/components/ui/model-catalog";
import { ModelFlowBadge } from "@/components/ui/model-catalog-card";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import type { CatalogRow } from "./catalog";
import { DocsPriceUnit } from "./DocsCatalogToolbar";
import { DocsMetricBadges } from "./DocsMetricBadges";
import { DocsModelCard } from "./DocsModelCard";
import { DocsModelPrice } from "./DocsModelPrice";
import { useCopyFeedback } from "./m6-copy";
import { priceSortValue } from "./m6-pricing";
import type { PriceUnit, PublicModelMetric } from "./m6-types";

export function DocsCatalogSection({ models, loading, currency, selectedId, emptyDescription, metrics, onSelectModel }: {
  models: CatalogRow[];
  loading: boolean;
  currency: string;
  selectedId: string;
  emptyDescription: string;
  metrics: Record<string, PublicModelMetric>;
  onSelectModel: (id: string) => void;
}) {
  const { t } = useI18n();
  const tx = useSurfaceText();
  const { copiedKey, copyText } = useCopyFeedback();
  const [priceUnit, setPriceUnit] = useState<PriceUnit>("1m");
  const columns: ColumnDef<CatalogRow>[] = [
    {
      key: "id",
      header: t("common.modelId"),
      width: 244,
      sortable: true,
      sortValue: (row) => row.id,
      cell: (row) => {
        const copied = copiedKey === `model-${row.id}`;
        return (
          <div className="flex min-w-0 flex-col gap-1.5">
            <div className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
              <span className="break-all font-medium text-fg tabular-mono">
                {row.id}
              </span>
              {row.displayName && row.displayName !== row.id ? (
                <span className="text-[12px] text-fg-2">{row.displayName}</span>
              ) : null}
            </div>
            <div className="flex flex-wrap items-center gap-1">
              <Button
                size="sm"
                variant="ghost"
                className="h-7 px-2 text-[12px]"
                onClick={(event) => {
                  event.stopPropagation();
                  void copyText(`model-${row.id}`, row.id);
                }}
                aria-label={`${copied ? t("common.copied") : t("docs.copyModelId")} ${row.id}`}
                data-testid={`docs-copy-model-${row.id}`}
              >
                {copied ? (
                  <Check className="h-3.5 w-3.5 text-positive-fg" />
                ) : (
                  <Copy className="h-3.5 w-3.5" />
                )}
                <span>{copied ? t("common.copied") : t("docs.copyModelId")}</span>
              </Button>
              <Button
                size="sm"
                variant="ghost"
                className="h-7 px-2 text-[12px]"
                onClick={(event) => {
                  event.stopPropagation();
                  onSelectModel(row.id);
                }}
                aria-label={`${t("docs.modelDetails")} ${row.id}`}
                data-testid={`docs-model-detail-${row.id}`}
              >
                <span>{t("docs.modelDetails")}</span>
                <ChevronRight className="h-3.5 w-3.5" />
              </Button>
            </div>
            <DocsMetricBadges metric={metrics[row.id]} testId={`docs-metrics-${row.id}`} />
          </div>
        );
      },
    },
    {
      key: "modality",
      header: t("common.modality"),
      width: 96,
      sortable: true,
      sortValue: (row) => row.modality,
      cell: (row) => <ModelFlowBadge entry={row.catalog} />,
    },
    {
      key: "endpoint",
      header: t("docs.endpoint"),
      width: 168,
      sortable: true,
      sortValue: (row) => row.endpoint,
      cell: (row) => (
        <span className="block break-all text-[12px] text-fg-3 tabular-mono">
          {row.endpoint}
        </span>
      ),
    },
    {
      key: "price",
      header: currency ? `${t("docs.price")} (${currency})` : t("docs.priceCredits"),
      width: 164,
      sortable: true,
      sortValue: priceSortValue,
      align: "right",
      cell: (row) => (
        <DocsModelPrice model={row} currency={currency} unit={priceUnit} align="right" />
      ),
    },
    {
      key: "latency",
      header: t("catalog.latency"),
      sortable: true,
      align: "right",
      sortValue: (row) => metrics[row.id]?.avg_latency_ms ?? Number.MAX_SAFE_INTEGER,
      cell: (row) => {
        const ms = metrics[row.id]?.avg_latency_ms;
        return <span className="text-fg-2 tabular-mono">{ms == null ? "—" : `${Math.round(ms)} ms`}</span>;
      },
    },
    {
      key: "capabilities",
      header: t("docs.capabilities"),
      sortable: true,
      sortValue: (row) => row.capabilities.map((cap) => tx(cap)).join(", "),
      cell: (row) => (
        <div className="flex min-w-0 max-w-full flex-wrap gap-1">
          {row.capabilities.map((cap) => (
            <Badge key={cap} tone="neutral" className="text-[12px]">
              {tx(cap)}
            </Badge>
          ))}
        </div>
      ),
    },
  ];


  return (
    <section id="catalog-table" aria-label={t("docs.modelsNav")} className="min-w-0">
      <ModelCatalog models={models.map((row) => ({ row, entry: row.catalog }))} columns={columns}
        loading={loading} currency={currency} searchLabel={t("docs.filterModels")} searchId="docs-filter-query"
        emptyMessage={models.length ? t("docs.noMatchingModels") : `${t("docs.emptyCatalog")} · ${emptyDescription}`}
        selectedId={selectedId} rowKey={(row) => row.id} onSelect={(row) => onSelectModel(row.id)}
        testIdPrefix="docs-view" initialListId="docs-model-cards"
        unitControl={<DocsPriceUnit unit={priceUnit} onChange={setPriceUnit} />}
        renderCard={(row) => <DocsModelCard model={row} metric={metrics[row.id]} currency={currency}
          priceUnit={priceUnit} selected={selectedId === row.id} copied={copiedKey === `model-${row.id}`}
          onCopyId={() => void copyText(`model-${row.id}`, row.id)}
          onOpenDetails={() => onSelectModel(row.id)} />} />
    </section>
  );
}
