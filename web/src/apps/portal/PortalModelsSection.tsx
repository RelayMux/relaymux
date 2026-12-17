import { ArrowLeftRight, Eye, LayoutGrid, Search, Table2 } from "lucide-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Input,
  Panel,
  SkeletonBar,
  type ColumnDef,
} from "@/components/ui";
import { Select, SelectOption } from "@/components/ui/form-controls";
import { PageHeader } from "@/components/ui/pro-layout";
import { useI18n } from "@/i18n";
import { useMarketText } from "@/i18n/market";
import { apiRequest } from "@/lib/api";
import { PortalMarketCard } from "./PortalMarketCard";
import { CopyModelIdButton } from "./PortalMarketCopy";
import { MarketHealthCell } from "./PortalMarketHealth";
import { MarketPrice } from "./PortalMarketPrice";
import {
  modalityKey,
  modalityLabel,
  MODALITY_OPTIONS,
  priceSortValue,
  type MarketModelMetric,
  type ModalityKey,
  type PortalModelsResponse,
  type PriceUnit,
  type PublicModelMetricsResponse,
} from "./PortalMarketUtils";
import { PortalModelDetailDrawer } from "./PortalModelDetailDrawer";
import { TABLE_PAGE_SIZE_OPTIONS } from "./portal-labels";
import type { PortalModelItem } from "./types";

type AvailabilityFilter = "all" | "available" | "restricted";

export function PortalModelsSection() {
  const { t } = useI18n();
  const mtx = useMarketText();
  const [items, setItems] = useState<PortalModelItem[]>([]);
  const [tierName, setTierName] = useState("");
  const [currency, setCurrency] = useState("");
  const [loading, setLoading] = useState(true);
  const [modality, setModality] = useState<"all" | ModalityKey>("all");
  const [availability, setAvailability] = useState<AvailabilityFilter>("all");
  const [query, setQuery] = useState("");
  const [view, setView] = useState<"table" | "cards">("table");
  const [unit, setUnit] = useState<PriceUnit>("1M");
  const [metricsById, setMetricsById] = useState<Record<string, MarketModelMetric>>({});
  const [selectedModel, setSelectedModel] = useState<PortalModelItem | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const [modelsRes, metricsRes] = await Promise.all([
        apiRequest<PortalModelsResponse>("/api/v1/portal/models"),
        apiRequest<PublicModelMetricsResponse>("/api/v1/public/models/metrics").catch(
          () => ({ data: [] }) as PublicModelMetricsResponse,
        ),
      ]);
      setCurrency(modelsRes.base_currency ?? "");
      setTierName(modelsRes.tier_name ?? "");
      setItems(Array.isArray(modelsRes.data) ? modelsRes.data : []);
      const nextMetrics: Record<string, MarketModelMetric> = {};
      for (const metric of metricsRes.data ?? []) {
        if (metric && typeof metric.id === "string") nextMetrics[metric.id] = metric;
      }
      setMetricsById(nextMetrics);
    } catch {
      setItems([]);
      setMetricsById({});
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return items.filter((m) => {
      const key = modalityKey(m.modality);
      const matchModality = modality === "all" || key === modality;
      const matchAvailability =
        availability === "all" || (availability === "available" ? m.available : !m.available);
      const localizedModality = modalityLabel(m.modality, mtx).toLowerCase();
      const matchQuery =
        !q ||
        m.id.toLowerCase().includes(q) ||
        (m.display_name || "").toLowerCase().includes(q) ||
        localizedModality.includes(q) ||
        m.modality.toLowerCase().includes(q);
      return matchModality && matchAvailability && matchQuery;
    });
  }, [items, modality, availability, query, mtx]);

  const hasActiveFilters =
    query.trim() !== "" || modality !== "all" || availability !== "all";

  function resetFilters() {
    setQuery("");
    setModality("all");
    setAvailability("all");
  }

  const columns: ColumnDef<PortalModelItem>[] = [
    {
      key: "id",
      header: t("common.modelId"),
      sortable: true,
      sortValue: (r) => r.id,
      cell: (r) => (
        <div className="flex flex-col items-start gap-1">
          <span className="break-all font-medium text-arco-text-1 tabular-mono">{r.id}</span>
          <CopyModelIdButton modelId={r.id} />
        </div>
      ),
    },
    {
      key: "name",
      header: t("portal.displayName"),
      sortable: true,
      sortValue: (r) => r.display_name || r.id,
      cell: (r) => <span className="text-arco-text-2">{r.display_name || r.id}</span>,
    },
    {
      key: "modality",
      header: t("portal.modality"),
      sortable: true,
      sortValue: (r) => modalityLabel(r.modality, mtx),
      cell: (r) => <Badge className="text-[12px]">{modalityLabel(r.modality, mtx)}</Badge>,
    },
    {
      key: "availability",
      header: t("portal.availability"),
      sortable: true,
      sortValue: (r) => (r.available ? t("portal.available") : t("portal.restricted")),
      cell: (r) => (
        <Badge tone={r.available ? "healthy" : "warning"} className="text-[12px]">
          {r.available ? t("portal.available") : t("portal.restricted")}
        </Badge>
      ),
    },
    {
      key: "price",
      header: `${t("portal.price")} (${currency || t("portal.credits")})`,
      sortable: true,
      sortValue: priceSortValue,
      align: "right",
      cell: (r) => <MarketPrice model={r} currency={currency} unit={unit} align="right" />,
    },
    {
      key: "health",
      header: mtx("market.columnHealth"),
      align: "right",
      cell: (r) => <MarketHealthCell metric={metricsById[r.id]} modelId={r.id} />,
    },
    {
      key: "actions",
      header: mtx("market.columnActions"),
      align: "right",
      cell: (r) => (
        <Button
          type="button"
          variant="secondary"
          size="sm"
          data-testid="portal-model-detail"
          aria-haspopup="dialog"
          aria-label={mtx("market.viewDetailsAria").replace("{model}", r.id)}
          onClick={() => setSelectedModel(r)}
        >
          <Eye className="h-3.5 w-3.5" />
          <span>{mtx("market.details")}</span>
        </Button>
      ),
    },
  ];

  return (
    <div data-testid="portal-models-section" className="space-y-4">
      <PageHeader
        title={t("portal.modelsPricing")}
        subtitle={mtx("market.detailSubtitle")}
        actions={
          tierName ? (
            <Badge tone="accent" className="text-[12px]">
              {t("portal.tierLabel")}: {tierName}
            </Badge>
          ) : undefined
        }
      />

      <Panel bodyPadding="none" className="min-w-0 overflow-hidden">
        <div className="flex min-w-0 flex-col gap-3 border-b border-arco-border-2 p-4 xl:flex-row xl:items-center xl:justify-between">
          <div className="grid min-w-0 flex-1 grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
            <Input
              id="portal-models-query"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={t("portal.searchModels")}
              aria-label={t("portal.searchModels")}
              leadingIcon={<Search className="h-3.5 w-3.5" />}
              containerClassName="min-w-0"
            />
            <Select
              id="portal-models-modality"
              value={modality}
              onChange={(value) => setModality(String(value) as "all" | ModalityKey)}
              aria-label={t("portal.modality")}
              className="w-full min-w-0"
            >
              <SelectOption value="all">{mtx("market.modalityAll")}</SelectOption>
              {MODALITY_OPTIONS.map((key) => (
                <SelectOption key={key} value={key}>
                  {modalityLabel(key, mtx)}
                </SelectOption>
              ))}
            </Select>
            <Select
              id="portal-models-availability"
              value={availability}
              onChange={(value) => setAvailability(String(value) as AvailabilityFilter)}
              aria-label={mtx("market.availabilityFilterAria")}
              className="w-full min-w-0"
            >
              <SelectOption value="all">{t("common.all")}</SelectOption>
              <SelectOption value="available">{t("portal.available")}</SelectOption>
              <SelectOption value="restricted">{t("portal.restricted")}</SelectOption>
            </Select>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2 xl:justify-end">
            <Button
              type="button"
              size="sm"
              variant="secondary"
              data-testid="portal-market-unit"
              aria-label={mtx("market.unitToggleAria")}
              title={mtx("market.unitToggleAria")}
              onClick={() => setUnit((prev) => (prev === "1M" ? "1K" : "1M"))}
            >
              <ArrowLeftRight className="h-3.5 w-3.5" />
              <span className="tabular-mono">/{unit}</span>
            </Button>
            <div
              role="group"
              aria-label={mtx("market.viewToggleAria")}
              className="flex items-center gap-1.5"
            >
              <Button
                type="button"
                size="sm"
                variant={view === "table" ? "primary" : "secondary"}
                aria-pressed={view === "table"}
                data-testid="portal-market-table"
                onClick={() => setView("table")}
              >
                <Table2 className="h-3.5 w-3.5" />
                <span>{mtx("market.viewTable")}</span>
              </Button>
              <Button
                type="button"
                size="sm"
                variant={view === "cards" ? "primary" : "secondary"}
                aria-pressed={view === "cards"}
                data-testid="portal-market-cards"
                onClick={() => setView("cards")}
              >
                <LayoutGrid className="h-3.5 w-3.5" />
                <span>{mtx("market.viewCards")}</span>
              </Button>
            </div>
          </div>
        </div>

        {loading && items.length === 0 ? (
          <div className="p-4">
            <SkeletonBar className="h-32 w-full" />
          </div>
        ) : view === "table" ? (
          <DataTable
            columns={columns}
            rows={filtered}
            rowKey={(r) => r.id}
            emptyMessage={items.length === 0 ? t("portal.noModels") : t("portal.noMatchingModels")}
            framed={false}
            enableColumnToggle
            pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
            onResetFilters={resetFilters}
            hasActiveFilters={hasActiveFilters}
          />
        ) : filtered.length === 0 ? (
          <div className="p-8 text-center text-[14px] text-arco-text-2">
            {items.length === 0 ? t("portal.noModels") : t("portal.noMatchingModels")}
          </div>
        ) : null}
      </Panel>

      {view === "cards" && filtered.length > 0 && !(loading && items.length === 0) ? (
        <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
          {filtered.map((model) => (
            <PortalMarketCard
              key={model.id}
              model={model}
              currency={currency}
              unit={unit}
              metric={metricsById[model.id]}
              onDetails={setSelectedModel}
            />
          ))}
        </div>
      ) : null}

      <PortalModelDetailDrawer
        model={selectedModel}
        metric={selectedModel ? metricsById[selectedModel.id] : undefined}
        currency={currency}
        unit={unit}
        tierName={tierName}
        onClose={() => setSelectedModel(null)}
      />
    </div>
  );
}
