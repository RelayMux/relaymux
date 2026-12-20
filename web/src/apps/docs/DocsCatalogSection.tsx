import { Check, ChevronRight, Copy } from "lucide-react";
import { useMemo, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Pagination,
  SkeletonBar,
  type ColumnDef,
} from "@/components/ui";
import { DocsEmpty, DocsWorkArea } from "@/components/ui/docs-layout";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { MODALITY_LABELS, type CatalogRow } from "./catalog";
import { DocsCatalogToolbar } from "./DocsCatalogToolbar";
import { DocsMetricBadges } from "./DocsMetricBadges";
import { DocsModelCard } from "./DocsModelCard";
import { DocsModelDrawer } from "./DocsModelDrawer";
import { DocsModelPrice } from "./DocsModelPrice";
import { useCopyFeedback } from "./m6-copy";
import { priceSortValue } from "./m6-pricing";
import type { CatalogView, PriceUnit, PublicModelMetric } from "./m6-types";

const PAGE_SIZE_OPTIONS = [20, 50, 100];
const CARD_PAGE_SIZE = 20;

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
  const [cardPage, setCardPage] = useState(1);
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
    setCardPage(1);
  }

  const cardPageCount = Math.max(1, Math.ceil(filtered.length / CARD_PAGE_SIZE));
  const currentCardPage = Math.min(cardPage, cardPageCount);
  const cardRows = filtered.slice(
    (currentCardPage - 1) * CARD_PAGE_SIZE,
    currentCardPage * CARD_PAGE_SIZE,
  );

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
              <span className="break-all font-medium text-arco-text-1 tabular-mono">
                {row.id}
              </span>
              {row.displayName && row.displayName !== row.id ? (
                <span className="text-[12px] text-arco-text-2">{row.displayName}</span>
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
                  <Check className="h-3.5 w-3.5 text-arco-success-6" />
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
      width: 96,
      sortable: true,
      sortValue: (row) => row.modality,
      cell: (row) => <Badge className="text-[12px]">{t(MODALITY_LABELS[row.modality])}</Badge>,
    },
    {
      key: "endpoint",
      header: t("docs.endpoint"),
      width: 168,
      sortable: true,
      sortValue: (row) => row.endpoint,
      cell: (row) => (
        <span className="block break-all text-[12px] text-arco-text-3 tabular-mono">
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

  if (loading) {
    return (
      <div id="catalog-table" className="min-w-0">
        <DocsWorkArea>
          <div className="space-y-3 p-5">
            <SkeletonBar className="h-5 w-1/3" />
            <SkeletonBar className="h-9 w-full" />
            <SkeletonBar className="h-9 w-full" />
          </div>
        </DocsWorkArea>
      </div>
    );
  }

  if (models.length === 0) {
    return (
      <div id="catalog-table" className="min-w-0">
        <DocsWorkArea>
          <div className="p-5">
            <DocsEmpty title={t("docs.emptyCatalog")} description={emptyDescription} />
          </div>
        </DocsWorkArea>
      </div>
    );
  }

  const detailModel = detailId ? models.find((model) => model.id === detailId) ?? null : null;

  return (
    <div id="catalog-table" className="min-w-0">
      <DocsWorkArea>
        <div className="border-b border-arco-border-2 p-4 md:p-5">
          <DocsCatalogToolbar
            query={query}
            onQueryChange={(value) => {
              setQuery(value);
              setCardPage(1);
            }}
            modality={modality}
            onModalityChange={(value) => {
              setModality(value);
              setCardPage(1);
            }}
            view={view}
            onViewChange={setView}
            priceUnit={priceUnit}
            onPriceUnitChange={setPriceUnit}
            searchPlaceholder={t("docs.filterModels")}
          />
        </div>

        {view === "table" ? (
          <DataTable
            framed={false}
            columns={columns}
            rows={filtered}
            rowKey={(row) => row.id}
            selectedKey={selectedId || undefined}
            onRowSelect={(row) => onSelectModel(row.id)}
            emptyMessage={t("docs.noMatchingModels")}
            enableColumnToggle
            pageSizeOptions={PAGE_SIZE_OPTIONS}
            onResetFilters={resetFilters}
            hasActiveFilters={query.trim() !== "" || modality !== "all"}
          />
        ) : filtered.length === 0 ? (
          <div className="p-4 md:p-5">
            <DocsEmpty title={t("docs.noMatchingModels")} description={emptyDescription} />
          </div>
        ) : (
          <>
            <div
              data-testid="docs-model-cards"
              className="grid grid-cols-1 gap-4 bg-arco-fill-1 p-4 md:grid-cols-2 md:p-5 xl:grid-cols-3"
            >
              {cardRows.map((row) => (
                <DocsModelCard
                  key={row.id}
                  model={row}
                  metric={metrics[row.id]}
                  currency={currency}
                  priceUnit={priceUnit}
                  selected={Boolean(selectedId) && row.id === selectedId}
                  copied={copiedKey === `model-${row.id}`}
                  onCopyId={() => void copyText(`model-${row.id}`, row.id)}
                  onSelect={() => onSelectModel(row.id)}
                  onOpenDetails={() => setDetailId(row.id)}
                />
              ))}
            </div>
            <Pagination
              page={currentCardPage}
              pageSize={CARD_PAGE_SIZE}
              total={filtered.length}
              onPageChange={setCardPage}
            />
          </>
        )}

        <DocsModelDrawer
          model={detailModel}
          metric={detailModel ? metrics[detailModel.id] : undefined}
          currency={currency}
          onClose={() => setDetailId(null)}
        />
      </DocsWorkArea>
    </div>
  );
}
