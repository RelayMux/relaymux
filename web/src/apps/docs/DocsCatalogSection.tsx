import { Check, ChevronRight, Copy } from "lucide-react";
import { useMemo, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  EmptyState,
  FilterBar,
  Panel,
  SkeletonBar,
  type ColumnDef,
} from "@/components/ui";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import type { CatalogRow } from "./catalog";
import { DocsMetricBadges } from "./DocsMetricBadges";
import { DocsModelCard } from "./DocsModelCard";
import { DocsModelDrawer } from "./DocsModelDrawer";
import { DocsModelPrice } from "./DocsModelPrice";
import { useCopyFeedback } from "./m6-copy";
import { priceSortValue } from "./m6-pricing";
import type { CatalogView, PriceUnit, PublicModelMetric } from "./m6-types";

const PAGE_SIZE_OPTIONS = [20, 50, 100];

export function DocsCatalogSection({
  models,
  loading,
  currency,
  selectedId,
  emptyDescription,
  metrics,
  onSelectModel,
}: {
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
  const [modality, setModality] = useState("all");
  const [query, setQuery] = useState("");
  const [view, setView] = useState<CatalogView>("table");
  const [priceUnit, setPriceUnit] = useState<PriceUnit>("1m");
  const [detailId, setDetailId] = useState<string | null>(null);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return models.filter((m) => {
      const matchModality = modality === "all" || m.modality === modality;
      const matchQuery =
        !q ||
        m.id.toLowerCase().includes(q) ||
        m.displayName.toLowerCase().includes(q) ||
        m.endpoint.toLowerCase().includes(q) ||
        m.capabilities.some((cap) => tx(cap).toLowerCase().includes(q));
      return matchModality && matchQuery;
    });
  }, [models, modality, query, tx]);

  function resetFilters() {
    setQuery("");
    setModality("all");
  }

  const columns: ColumnDef<CatalogRow>[] = [
    {
      key: "id",
      header: t("common.modelId"),
      sortable: true,
      sortValue: (row) => row.id,
      cell: (row) => {
        const copied = copiedKey === `model-${row.id}`;
        return (
          <div className="flex min-w-0 flex-col gap-1.5">
            <div className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
              <span className="break-all font-medium text-primary tabular-mono">{row.id}</span>
              {row.displayName && row.displayName !== row.id ? (
                <span className="text-[12px] text-secondary">{row.displayName}</span>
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
                  <Check className="h-3.5 w-3.5 text-healthy" />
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
                  setDetailId(row.id);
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
      sortable: true,
      sortValue: (row) => row.modality,
      cell: (row) => <Badge className="text-[12px]">{row.modality}</Badge>,
    },
    {
      key: "endpoint",
      header: t("docs.endpoint"),
      sortable: true,
      sortValue: (row) => row.endpoint,
      cell: (row) => (
        <span className="whitespace-nowrap text-[12px] text-secondary tabular-mono">
          {row.endpoint}
        </span>
      ),
    },
    {
      key: "price",
      header: currency ? `${t("docs.price")} (${currency})` : t("docs.priceCredits"),
      sortable: true,
      sortValue: priceSortValue,
      align: "right",
      cell: (row) => (
        <DocsModelPrice model={row} currency={currency} unit={priceUnit} align="right" />
      ),
    },
    {
      key: "capabilities",
      header: t("docs.capabilities"),
      sortable: true,
      sortValue: (row) => row.capabilities.map((cap) => tx(cap)).join(", "),
      cell: (row) => (
        <div className="flex flex-wrap gap-1">
          {row.capabilities.map((cap) => (
            <Badge key={cap} tone="neutral" className="text-[12px]">
              {tx(cap)}
            </Badge>
          ))}
        </div>
      ),
    },
  ];

  if (loading) {
    return (
      <Panel className="space-y-3 p-5">
        <SkeletonBar className="h-5 w-1/3" />
        <SkeletonBar className="h-9 w-full" />
        <SkeletonBar className="h-9 w-full" />
      </Panel>
    );
  }

  if (models.length === 0) {
    return <EmptyState title={t("docs.emptyCatalog")} description={emptyDescription} />;
  }

  const detailModel = detailId ? models.find((model) => model.id === detailId) ?? null : null;

  return (
    <div id="catalog-table" className="min-w-0 space-y-6">
      <Panel className="p-5">
        <FilterBar
          query={query}
          onQueryChange={setQuery}
          placeholder={t("docs.filterModels")}
          activeValue={modality}
          onValueChange={setModality}
          options={[
            { value: "all", label: t("common.all") },
            { value: "LLM", label: "LLM" },
            { value: "Image", label: "Image" },
            { value: "Video", label: "Video" },
            { value: "Audio", label: "Audio" },
            { value: "Embedding", label: "Embedding" },
          ]}
        />
        <div className="mt-3 flex flex-wrap items-center justify-between gap-2 border-t border-hairline pt-3">
          <div
            className="flex flex-wrap items-center gap-1.5"
            role="group"
            aria-label={t("docs.viewMode")}
          >
            <Button
              size="sm"
              variant={view === "table" ? "primary" : "secondary"}
              aria-pressed={view === "table"}
              onClick={() => setView("table")}
              data-testid="docs-view-table"
            >
              {t("docs.viewTable")}
            </Button>
            <Button
              size="sm"
              variant={view === "cards" ? "primary" : "secondary"}
              aria-pressed={view === "cards"}
              onClick={() => setView("cards")}
              data-testid="docs-view-cards"
            >
              {t("docs.viewCards")}
            </Button>
          </div>
          <div
            className="flex flex-wrap items-center gap-1.5"
            role="group"
            aria-label={t("docs.priceUnit")}
          >
            <Button
              size="sm"
              variant={priceUnit === "1m" ? "primary" : "secondary"}
              aria-pressed={priceUnit === "1m"}
              onClick={() => setPriceUnit("1m")}
              data-testid="docs-unit-1m"
            >
              /1M
            </Button>
            <Button
              size="sm"
              variant={priceUnit === "1k" ? "primary" : "secondary"}
              aria-pressed={priceUnit === "1k"}
              onClick={() => setPriceUnit("1k")}
              data-testid="docs-unit-1k"
            >
              /1K
            </Button>
          </div>
        </div>
      </Panel>

      {view === "table" ? (
        <DataTable
          columns={columns}
          rows={filtered}
          rowKey={(row) => row.id}
          selectedKey={selectedId}
          onRowSelect={(row) => onSelectModel(row.id)}
          emptyMessage={t("docs.noMatchingModels")}
          enableColumnToggle
          pageSizeOptions={PAGE_SIZE_OPTIONS}
          onResetFilters={resetFilters}
          hasActiveFilters={query.trim() !== "" || modality !== "all"}
        />
      ) : filtered.length === 0 ? (
        <EmptyState title={t("docs.noMatchingModels")} description={emptyDescription} />
      ) : (
        <div
          data-testid="docs-model-cards"
          className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3"
        >
          {filtered.map((row) => (
            <DocsModelCard
              key={row.id}
              model={row}
              metric={metrics[row.id]}
              currency={currency}
              priceUnit={priceUnit}
              selected={row.id === selectedId}
              copied={copiedKey === `model-${row.id}`}
              onCopyId={() => void copyText(`model-${row.id}`, row.id)}
              onSelect={() => onSelectModel(row.id)}
              onOpenDetails={() => setDetailId(row.id)}
            />
          ))}
        </div>
      )}

      <DocsModelDrawer
        model={detailModel}
        metric={detailModel ? metrics[detailModel.id] : undefined}
        currency={currency}
        onClose={() => setDetailId(null)}
      />
    </div>
  );
}
