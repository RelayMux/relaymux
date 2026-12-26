import { Check, ChevronRight, Columns3, Copy } from "lucide-react";
import { useState } from "react";
import { Badge, Button, ModelVendorIcon, type ColumnDef } from "@/components/ui";
import { ModelCatalog, type CatalogView, type ModalityTab } from "@/components/ui/model-catalog";
import { ModelFlowBadge } from "@/components/ui/model-catalog-card";
import { catalogModalities } from "@/components/ui/model-catalog-data";
import { useI18n } from "@/i18n";
import { useStorefrontText } from "@/i18n/storefront";
import { cn } from "@/lib/cn";
import { useSurfaceText } from "@/i18n/surface";
import type { CatalogRow } from "./catalog";
import { DocsPriceUnit } from "./DocsCatalogToolbar";
import { DocsMetricBadges } from "./DocsMetricBadges";
import { DocsCompareToggle, DocsModelCard } from "./DocsModelCard";
import { DocsModelPrice } from "./DocsModelPrice";
import { useCopyFeedback } from "./m6-copy";
import { priceSortValue } from "./m6-pricing";
import type { PriceUnit, PublicModelMetric } from "./m6-types";
import { ModelCompareDrawer } from "./ModelCompareDrawer";

const maxComparedModels = 4;

export function DocsCatalogSection({ models, loading, currency, selectedId, emptyDescription, metrics, onSelectModel, search, hash, onNavigate, priceUnit, onUnitChange }: {
  models: CatalogRow[];
  loading: boolean;
  currency: string;
  priceUnit: PriceUnit;
  onUnitChange: (unit: PriceUnit) => void;
  selectedId: string;
  emptyDescription: string;
  metrics: Record<string, PublicModelMetric>;
  onSelectModel: (id: string) => void;
  search: string;
  hash: string;
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  const ts = useStorefrontText();
  const tx = useSurfaceText();
  const { copiedKey, copyText } = useCopyFeedback();
  const [compareIds, setCompareIds] = useState<string[]>([]);
  const [compareOpen, setCompareOpen] = useState(false);
  const params = new URLSearchParams(search);
  const modalityParam = params.get("modality")?.toLowerCase();
  const modality = catalogModalities.find((item) => item.toLowerCase() === modalityParam) ?? "all";
  const view = params.get("view") === "table" ? "table" : "list";
  const compare = params.get("compare") === "1";
  const comparisonModels = compare ? compareIds.flatMap((id) => models.find((model) => model.id === id) ?? []) : [];

  function updateQuery(key: string, value?: string) {
    if (value) params.set(key, value);
    else params.delete(key);
    // An explicit empty query clears the last filter while preserving the hash.
    onNavigate(`/models?${params.toString()}${hash}`);
  }

  function toggleMode() {
    if (compare) {
      setCompareIds([]);
      setCompareOpen(false);
    }
    updateQuery("compare", compare ? undefined : "1");
  }

  function comparisonFor(id: string) {
    const checked = compare && compareIds.includes(id);
    return {
      checked,
      disabled: compare && !checked && compareIds.length >= maxComparedModels,
      onToggle: () => {
        if (!compare) {
          setCompareIds([id]);
          updateQuery("compare", "1");
          return;
        }
        setCompareIds((current) => current.includes(id)
          ? current.filter((item) => item !== id)
          : current.length < maxComparedModels ? [...current, id] : current);
      },
    };
  }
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
            <div className="flex items-center gap-2">
              <ModelVendorIcon modelId={row.id} series={row.catalog.series} displayName={row.displayName} size="sm" />
              <div className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5">
                <span className="break-all font-medium text-fg tabular-mono">
                  {row.id}
                </span>
                {row.displayName && row.displayName !== row.id ? (
                  <span className="text-[12px] text-fg-2">{row.displayName}</span>
                ) : null}
              </div>
            </div>
            <div className="flex flex-wrap items-center gap-1">
              <DocsCompareToggle id={row.id} {...comparisonFor(row.id)} />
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
      header: t("docs.price"),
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
    <section id="catalog-table" aria-label={t("docs.modelsNav")} className={cn("min-w-0", compare && "pb-24")}>
      <ModelCatalog models={models.map((row) => ({ row, entry: row.catalog }))} columns={columns}
        loading={loading} currency={currency} searchLabel={t("docs.filterModels")} searchId="docs-filter-query"
        emptyMessage={models.length ? t("docs.noMatchingModels") : `${t("docs.emptyCatalog")} · ${emptyDescription}`}
        selectedId={selectedId} rowKey={(row) => row.id} onSelect={(row) => onSelectModel(row.id)}
        testIdPrefix="docs-view" initialListId="docs-model-cards"
        modality={modality} view={view}
        onModalityChange={(next: ModalityTab) => updateQuery("modality", next === "all" ? undefined : next.toLowerCase())}
        onViewChange={(next: CatalogView) => updateQuery("view", next)}
        unitControl={<>
          <DocsPriceUnit unit={priceUnit} onChange={onUnitChange} />
          <Button variant="outline" aria-pressed={compare} onClick={toggleMode} data-testid="docs-compare-mode">
            <Columns3 className="size-4" aria-hidden="true" />{ts("sfCompare")}
          </Button>
        </>}
        renderCard={(row) => <DocsModelCard model={row} metric={metrics[row.id]} currency={currency}
          priceUnit={priceUnit} selected={selectedId === row.id} copied={copiedKey === `model-${row.id}`}
          comparison={comparisonFor(row.id)}
          onCopyId={() => void copyText(`model-${row.id}`, row.id)}
          onOpenDetails={() => onSelectModel(row.id)} />} />
      {compare ? (
        <div data-testid="docs-compare-bar" className="fixed inset-x-3 bottom-3 z-20 mx-auto flex w-auto max-w-fit flex-wrap items-center justify-center gap-2 rounded-2xl border border-border-strong bg-card p-2 shadow-floating sm:rounded-full">
          <span role="status" className="px-2 text-xs font-medium text-fg-2">
            {comparisonModels.length > 0
              ? ts("sfCompareSelected").replace("{count}", String(comparisonModels.length))
              : ts("sfCompareHint")}
          </span>
          {comparisonModels.length > 0 ? (
            <Button size="sm" variant="ghost" onClick={() => { setCompareIds([]); setCompareOpen(false); }}>
              {ts("sfClearCompare")}
            </Button>
          ) : null}
          <Button size="sm" variant="primary" disabled={comparisonModels.length < 2}
            aria-haspopup="dialog" onClick={() => setCompareOpen(true)}>
            {ts("sfShowComparison")}
          </Button>
        </div>
      ) : null}
      <ModelCompareDrawer models={comparisonModels} metrics={metrics} currency={currency} priceUnit={priceUnit}
        open={compare && compareOpen && comparisonModels.length >= 2} onOpenChange={setCompareOpen} />
    </section>
  );
}
