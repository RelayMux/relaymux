import { Eye } from "lucide-react";
import { useEffect, useState } from "react";
import {
  Alert,
  Badge,
  Button,
  ModelVendorIcon,
  PriceUnitToggle,
  type ColumnDef,
} from "@/components/ui";
import { Select, SelectOption } from "@/components/ui/form-controls";
import { PageHeader } from "@/components/ui/pro-layout";
import { ModelCatalog } from "@/components/ui/model-catalog";
import { ModelFlowBadge } from "@/components/ui/model-catalog-card";
import { modelCatalogEntry } from "@/components/ui/model-catalog-data";
import { useI18n } from "@/i18n";
import { useMarketText } from "@/i18n/market";
import { ApiError, apiRequest, fetchSession } from "@/lib/api";
import { notifyCatalogSessionChange } from "@/lib/display-currency-context";
import { PortalMarketCard } from "./PortalMarketCard";
import { CopyModelIdButton } from "./PortalMarketCopy";
import { MarketHealthCell } from "./PortalMarketHealth";
import { MarketPrice } from "./PortalMarketPrice";
import {
  modalityLabel,
  priceSortValue,
  type MarketModelMetric,
  type PortalModelsResponse,
  type PriceUnit,
  type PublicModelMetricsResponse,
} from "./PortalMarketUtils";
import { PortalModelDetailDrawer } from "./PortalModelDetailDrawer";
import type { PortalModelItem } from "./types";

type AvailabilityFilter = "all" | "available" | "restricted";

export function PortalModelsSection({ baseUrl, userId }: { baseUrl: string; userId: string }) {
  const { t } = useI18n();
  const mtx = useMarketText();
  const [items, setItems] = useState<PortalModelItem[]>([]);
  const [tierName, setTierName] = useState("");
  const [currency, setCurrency] = useState("");
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [availability, setAvailability] = useState<AvailabilityFilter>("all");
  const [unit, setUnit] = useState<PriceUnit>("1m");
  const [metricsById, setMetricsById] = useState<Record<string, MarketModelMetric>>({});
  const [selectedModelId, setSelectedModelId] = useState("");
  const selectedModel = items.find((row) => row.id === selectedModelId) ?? null;

  const loadingError = t("portal.loadingFailed");
  useEffect(() => {
    let active = true;
    setLoading(true);
    setError("");
    void Promise.all([
      apiRequest<PortalModelsResponse>("/api/v1/portal/models"),
      apiRequest<PublicModelMetricsResponse>("/api/v1/public/models/metrics").catch(
        (): PublicModelMetricsResponse => ({ data: [] }),
      ),
    ]).then(async ([modelsRes, metricsRes]) => {
      if (!active) return;
      const currentSession = await fetchSession();
      if (!active) return;
      if (currentSession?.user.id !== userId) {
        setItems([]);
        setSelectedModelId("");
        notifyCatalogSessionChange();
        return;
      }
      setCurrency(modelsRes.base_currency ?? "");
      setTierName(modelsRes.tier_name ?? "");
      setItems(Array.isArray(modelsRes.data) ? modelsRes.data : []);
      const nextMetrics: Record<string, MarketModelMetric> = {};
      for (const metric of metricsRes.data ?? []) {
        if (metric && typeof metric.id === "string") nextMetrics[metric.id] = metric;
      }
      setMetricsById(nextMetrics);
    }).catch((reason: unknown) => {
      if (active) setError(reason instanceof ApiError ? reason.message : loadingError);
    }).finally(() => {
      if (active) setLoading(false);
    });
    return () => { active = false; };
  }, [loadingError, userId]);

  const models = items.map((row) => ({
    row, entry: modelCatalogEntry(row, [modalityLabel(row.modality, mtx)]),
  }));
  const byId = new Map(models.map(({ entry }) => [entry.id, entry]));

  const columns: ColumnDef<PortalModelItem>[] = [
    {
      key: "id",
      header: t("common.modelId"),
      sortable: true,
      sortValue: (r) => r.id,
      cell: (r) => (
        <div className="flex flex-col items-start gap-1">
          <div className="flex min-w-0 items-center gap-2">
            <ModelVendorIcon modelId={r.id} series={byId.get(r.id)?.series} displayName={r.display_name} size="sm" />
            <span className="break-all font-medium text-fg tabular-mono">{r.id}</span>
          </div>
          <CopyModelIdButton modelId={r.id} />
        </div>
      ),
    },
    {
      key: "name",
      header: t("portal.displayName"),
      sortable: true,
      sortValue: (r) => r.display_name || r.id,
      cell: (r) => <span className="text-fg-2">{r.display_name || r.id}</span>,
    },
    {
      key: "modality",
      header: t("portal.modality"),
      sortable: true,
      sortValue: (r) => modalityLabel(r.modality, mtx),
      cell: (r) => {
        const entry = byId.get(r.id);
        return entry ? <ModelFlowBadge entry={entry} /> : modalityLabel(r.modality, mtx);
      },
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
      header: t("portal.price"),
      sortable: true,
      sortValue: priceSortValue,
      align: "right",
      cell: (r) => <MarketPrice model={r} currency={currency} unit={unit} align="right" />,
    },
    {
      key: "health",
      header: mtx("market.columnHealth"),
      sortable: true,
      sortValue: (r) => metricsById[r.id]?.avg_latency_ms ?? Number.MAX_SAFE_INTEGER,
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
          onClick={(event) => { event.stopPropagation(); setSelectedModelId(r.id); }}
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

      {error ? <Alert type="error" content={error} /> : null}
      <ModelCatalog models={models} columns={columns} loading={loading} currency={currency}
        searchLabel={t("portal.searchModels")} searchId="portal-models-query" testIdPrefix="portal-market"
        emptyMessage={items.length ? t("portal.noMatchingModels") : t("portal.noModels")}
        externalFilterActive={availability !== "all"} onResetExternal={() => setAvailability("all")}
        isEligible={(row) => availability === "all" || row.available === (availability === "available")}
        extraFilters={<Select value={availability} label={t("portal.availability")}
          aria-label={mtx("market.availabilityFilterAria")} data-testid="portal-models-availability"
          onChange={(value) => setAvailability(value as AvailabilityFilter)}>
          <SelectOption value="all">{t("common.all")}</SelectOption>
          <SelectOption value="available">{t("portal.available")}</SelectOption>
          <SelectOption value="restricted">{t("portal.restricted")}</SelectOption>
        </Select>}
        unitControl={<PriceUnitToggle unit={unit} onChange={setUnit} label={mtx("market.unitToggleAria")}
          testId="portal-market-unit" cycle />}
        rowKey={(row) => row.id} onSelect={(row) => setSelectedModelId(row.id)} selectedId={selectedModelId}
        renderCard={(row, entry) => <PortalMarketCard model={row} entry={entry} currency={currency}
          unit={unit} metric={metricsById[row.id]} onDetails={(model) => setSelectedModelId(model.id)} />} />

      <PortalModelDetailDrawer
        model={selectedModel}
        baseUrl={baseUrl}
        metric={selectedModel ? metricsById[selectedModel.id] : undefined}
        currency={currency}
        unit={unit}
        tierName={tierName}
        onClose={() => setSelectedModelId("")}
      />
    </div>
  );
}
