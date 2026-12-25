import { Activity, Calculator, Plus, Search } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Button,
  DataTable,
  Drawer,
  EmptyState,
  Input,
  MetricStrip,
  Panel,
  PriceUnitToggle,
  RadioGroup,
  RadioGroupItem,
  Select,
  SelectOption,
} from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import type { PriceUnit } from "@/lib/catalog-pricing";
import { useReferenceMoney } from "@/lib/display-currency-context";
import { AdminPageHeader } from "./AdminPageHeader";
import { adminEnumLabel, MARGIN_FILTERS } from "./adminEnums";
import type { AdminMessageKey } from "./i18n";
import { formatRetailPricing, modelCatalogColumns } from "./modelCatalogColumns";
import { ModelFormPanel } from "./ModelFormPanel";
import { ModelPriceDetailsDrawer } from "./ModelPriceDetailsDrawer";
import { ModelRoutesTable } from "./ModelRoutesTable";
import { PriceReferenceDrawer } from "./PriceReferenceDrawer";
import { PriceSimulatorPanel } from "./PriceSimulatorPanel";
import { ReferencePlanEditor } from "./ReferencePlanEditor";
import { RouteFormPanel } from "./RouteFormPanel";
import type { AdminModel, AdminProvider, AdminRouteWithProvider, ProbeResult, RouteMarginInfo } from "./types";

const MODALITY_FILTERS: ReadonlyArray<{ value: string; key: AdminMessageKey }> = [
  { value: "All", key: "modalityAll" },
  { value: "LLM", key: "modalityLlm" },
  { value: "Image", key: "modalityImageLabel" },
  { value: "Video", key: "modalityVideoLabel" },
  { value: "Audio", key: "modalityAudioLabel" },
  { value: "Embedding", key: "modalityEmbeddingLabel" },
  { value: "Rerank", key: "modalityRerankLabel" },
];

export function ModelsRoutesView({
  ta,
  createSignal,
  onCreateHandled,
}: {
  ta: (key: AdminMessageKey) => string;
  createSignal: number;
  onCreateHandled?: () => void;
}) {
  const [models, setModels] = useState<AdminModel[]>([]);
  const [providers, setProviders] = useState<AdminProvider[]>([]);
  const [currency, setCurrency] = useState("");
  const [fxRatePPM, setFxRatePPM] = useState(0);
  const [marginFloorBPS, setMarginFloorBPS] = useState(0);
  const [modelQuery, setModelQuery] = useState("");
  const [priceUnit, setPriceUnit] = useState<PriceUnit>("1m");
  const [priceDetailsId, setPriceDetailsId] = useState("");
  const [modality, setModality] = useState("All");
  const [accessFilter, setAccessFilter] = useState("all");
  const [marginFilter, setMarginFilter] = useState("all");
  const [selectedModelId, setSelectedModelId] = useState("");
  const [inspectorOpen, setInspectorOpen] = useState(false);
  const [routes, setRoutes] = useState<AdminRouteWithProvider[]>([]);
  const [margins, setMargins] = useState<Record<string, RouteMarginInfo>>({});
  const [modelDrawerOpen, setModelDrawerOpen] = useState(false);
  const [editingModel, setEditingModel] = useState<AdminModel | null>(null);
  const [routeDrawerOpen, setRouteDrawerOpen] = useState(false);
  const [editingRoute, setEditingRoute] = useState<AdminRouteWithProvider["route"] | null>(null);
  const [simulateOpen, setSimulateOpen] = useState(false);
  const [priceReferenceOpen, setPriceReferenceOpen] = useState(false);
  const [probingRoutes, setProbingRoutes] = useState(false);
  const [statusMsg, setStatusMsg] = useState("");
  const [errorMsg, setErrorMsg] = useState("");
  const [routeToggleError, setRouteToggleError] = useState("");
  const [pendingRouteIds, setPendingRouteIds] = useState<ReadonlySet<string>>(new Set());
  const pendingRoutes = useRef(new Set<string>());
  const inspectedModelId = useRef("");
  const catalogLoadSequence = useRef(0);
  const routeLoadSequence = useRef(0);
  const handledCreateSignal = useRef(0);
  const onCreateHandledRef = useRef(onCreateHandled);
  onCreateHandledRef.current = onCreateHandled;

  const loadCatalog = useCallback(async () => {
    const sequence = ++catalogLoadSequence.current;
    const [mRes, pRes, sRes] = await Promise.all([
      apiRequest<{ data: AdminModel[] }>("/api/v1/admin/models"),
      apiRequest<{ data: AdminProvider[] }>("/api/v1/admin/providers"),
      apiRequest<{ settings: { base_currency: string; margin_floor_bps: number }; usd_cny?: { rate_ppm: number } }>("/api/v1/admin/settings"),
    ]);
    if (catalogLoadSequence.current !== sequence) return;
    const list = mRes.data ?? [];
    setModels(list);
    setProviders(pRes.data ?? []);
    setCurrency(sRes.settings?.base_currency || "");
    setMarginFloorBPS(sRes.settings?.margin_floor_bps ?? 0);
    setFxRatePPM(sRes.usd_cny?.rate_ppm ?? 0);
    setSelectedModelId((prev) => {
      if (prev && list.some((m) => m.id === prev)) return prev;
      return "";
    });
  }, []);

  const loadRoutes = useCallback(async (modelId: string) => {
    if (inspectedModelId.current !== modelId) return;
    const sequence = ++routeLoadSequence.current;
    const path = `/api/v1/admin/models/${encodeURIComponent(modelId)}`;
    const isCurrent = () => inspectedModelId.current === modelId && routeLoadSequence.current === sequence;
    const results = await Promise.allSettled([
      apiRequest<{ data: AdminRouteWithProvider[] }>(`${path}/routes`).then(({ data }) => {
        if (isCurrent()) setRoutes(data ?? []);
      }),
      apiRequest<{ routes?: RouteMarginInfo[] }>(`${path}/margin`).then(({ routes }) => {
        if (isCurrent()) setMargins(Object.fromEntries((routes ?? []).map((info) => [info.route_id, info])));
      }),
    ]);
    for (const result of results) {
      if (result.status === "rejected") throw result.reason;
    }
  }, []);

  useEffect(() => {
    void loadCatalog();
  }, [loadCatalog]);

  useEffect(() => {
    if (createSignal <= 0) {
      handledCreateSignal.current = 0;
      return;
    }
    if (createSignal === handledCreateSignal.current) return;
    handledCreateSignal.current = createSignal;
    setEditingModel(null);
    setModelDrawerOpen(true);
    onCreateHandledRef.current?.();
  }, [createSignal]);

  useEffect(() => {
    if (inspectorOpen && selectedModelId) {
      void loadRoutes(selectedModelId).catch(() => {
        if (inspectedModelId.current === selectedModelId) setRouteToggleError(ta("catalogMarginRefreshFailed"));
      });
    } else if (!selectedModelId) {
      setRoutes([]);
      setMargins({});
    }
  }, [inspectorOpen, selectedModelId, loadRoutes, ta]);

  const filteredModels = useMemo(() => {
    const q = modelQuery.trim().toLowerCase();
    return models.filter((m) => {
      const modMatch = modality === "All" || m.modality.toLowerCase() === modality.toLowerCase();
      const accessMatch = accessFilter === "all" || m.access_mode === accessFilter;
      const margin = m.margin_summary?.status ?? "cost_unknown";
      const marginMatch = marginFilter === "all" || marginFilter === margin ||
        (marginFilter === "needs_setup" && (margin === "cost_unknown" || margin === "no_routes"));
      const qMatch = !q || m.id.toLowerCase().includes(q) || m.display_name.toLowerCase().includes(q);
      return modMatch && accessMatch && marginMatch && qMatch;
    });
  }, [models, modelQuery, modality, accessFilter, marginFilter]);

  const activeModel = models.find((m) => m.id === selectedModelId) ?? null;
  const hasActiveFilters = modelQuery.trim() !== "" || modality !== "All" || accessFilter !== "all" || marginFilter !== "all";

  function resetFilters() {
    setModelQuery("");
    setModality("All");
    setAccessFilter("all");
    setMarginFilter("all");
  }

  function openRoutesInspector(model: AdminModel) {
    setErrorMsg("");
    setRouteToggleError("");
    if (inspectedModelId.current !== model.id) {
      setRoutes([]);
      setMargins({});
      inspectedModelId.current = model.id;
    }
    setSimulateOpen(false);
    setSelectedModelId(model.id);
    setInspectorOpen(true);
  }

  function openCreateModel() {
    setErrorMsg("");
    setEditingModel(null);
    setModelDrawerOpen(true);
  }

  function openEditModel(model: AdminModel) {
    setErrorMsg("");
    setEditingModel(model);
    setModelDrawerOpen(true);
  }

  function closeModelDrawer() {
    setModelDrawerOpen(false);
    setEditingModel(null);
  }

  function openAttachRoute() {
    if (!activeModel) return;
    setErrorMsg("");
    setEditingRoute(null);
    setRouteDrawerOpen(true);
  }

  function openEditRoute(route: AdminRouteWithProvider["route"]) {
    setErrorMsg("");
    setEditingRoute(route);
    setRouteDrawerOpen(true);
  }

  function closeRouteDrawer() {
    setRouteDrawerOpen(false);
    setEditingRoute(null);
  }

  async function handleModelSaved(id: string) {
    closeModelDrawer();
    setStatusMsg(ta("modelSavedMsg").replace("{id}", id));
    await loadCatalog();
    if (inspectorOpen && selectedModelId === id) {
      await loadRoutes(id);
    }
  }

  async function handleRouteSaved() {
    const activeId = activeModel?.id;
    closeRouteDrawer();
    setStatusMsg(ta("routeSavedMsg"));
    try {
      await Promise.all([loadCatalog(), activeId && loadRoutes(activeId)]);
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : ta("catalogMarginRefreshFailed"));
    }
  }

  async function handleToggleRoute(route: AdminRouteWithProvider["route"], enabled: boolean) {
    const pending = pendingRoutes.current;
    if (pending.has(route.id)) return;
    pending.add(route.id);
    setPendingRouteIds(new Set(pending));
    setRouteToggleError("");

    try {
      let error = "";
      try {
        const saved = await apiRequest<typeof route>(`/api/v1/admin/routes/${encodeURIComponent(route.id)}/enabled`, {
          method: "PATCH",
          body: { enabled, cost_revision: route.cost_revision },
        });
        setRoutes((current) => current.map((row) => row.route.id === saved.id && row.route.cost_revision < saved.cost_revision
          ? { ...row, route: saved } : row));
      } catch (err) {
        error = err instanceof ApiError && err.status === 409 && err.code === "conflict"
          ? ta("routeToggleConflict")
          : [ta("routeToggleFailed"), err instanceof ApiError ? err.message : ""].filter(Boolean).join(" ");
        if (inspectedModelId.current === route.model_id) setRouteToggleError(error);
      }
      const refreshed = await Promise.allSettled([loadCatalog(), loadRoutes(route.model_id)]);
      if (inspectedModelId.current === route.model_id && refreshed.some((result) => result.status === "rejected")) {
        setRouteToggleError([error, ta("catalogMarginRefreshFailed")].filter(Boolean).join(" "));
      }
    } finally {
      pending.delete(route.id);
      setPendingRouteIds(new Set(pending));
    }
  }

  async function handleDeleteModel(id: string) {
    setErrorMsg("");
    setStatusMsg("");
    try {
      await apiRequest(`/api/v1/admin/models/${encodeURIComponent(id)}`, { method: "DELETE" });
      setStatusMsg(ta("modelsDeletedMsg").replace("{id}", id));
      if (selectedModelId === id) {
        setInspectorOpen(false);
        setSelectedModelId("");
      }
      closeModelDrawer();
      closeRouteDrawer();
      await loadCatalog();
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : ta("modelDeleteFailed"));
    }
  }

  async function handleDeleteRoute(routeId: string) {
    if (!activeModel) return;
    setErrorMsg("");
    try {
      await apiRequest(`/api/v1/admin/routes/${routeId}`, { method: "DELETE" });
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : ta("routeDeleteFailed"));
      return;
    }
    try {
      await Promise.all([loadCatalog(), loadRoutes(activeModel.id)]);
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : ta("catalogMarginRefreshFailed"));
    }
  }

  async function handleProbeRoutes() {
    if (probingRoutes) return;
    setErrorMsg("");
    setStatusMsg("");
    const uniqueProvIds = [...new Set(routes.map((r) => r.provider.id))];
    if (uniqueProvIds.length === 0) {
      setStatusMsg(ta("routeProbeEmpty"));
      return;
    }
    setProbingRoutes(true);
    try {
      await apiRequest<{ results: Record<string, ProbeResult> }>("/api/v1/admin/providers/probe-batch", {
        method: "POST",
        body: { provider_ids: uniqueProvIds },
      });
      setStatusMsg(ta("routeProbeDone").replace("{count}", String(uniqueProvIds.length)));
      if (activeModel) await loadRoutes(activeModel.id);
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : ta("probeActionFailed"));
    } finally {
      setProbingRoutes(false);
    }
  }

  const referenceMoney = useReferenceMoney();
  const modelColumns = modelCatalogColumns(ta, currency, priceUnit, setPriceDetailsId, openRoutesInspector, openEditModel, handleDeleteModel);
  const priceDetails = models.find((model) => model.id === priceDetailsId);
  const activeRetailSummary = activeModel ? formatRetailPricing(activeModel, currency, ta, referenceMoney) : "";

  return (
    <div className="w-full min-w-0 space-y-6 px-6 pt-3 pb-6">
      <AdminPageHeader
        section="models"
        actions={
          <>
            <Button variant="secondary" onClick={() => setPriceReferenceOpen(true)}>{ta("priceReferenceTitle")}</Button>
            <Button variant="primary" data-testid="create-model" onClick={openCreateModel}>
              <Plus className="h-3.5 w-3.5" />
              <span>{ta("addModel")}</span>
            </Button>
          </>
        }
      />
      {priceReferenceOpen ? <PriceReferenceDrawer onClose={() => setPriceReferenceOpen(false)} ta={ta} /> : null}

      {statusMsg ? (
        <div className="rounded-md bg-positive-bg px-3 py-2 text-[13px] text-positive-fg">
          {statusMsg}
        </div>
      ) : null}
      {errorMsg ? (
        <div role="alert" className="rounded-md bg-negative-bg px-3 py-2 text-[13px] text-negative-fg">
          {errorMsg}
        </div>
      ) : null}

      {models.length === 0 ? (
        <Panel bodyPadding="default">
          <EmptyState
            title={ta("modelsEmptyTitle")}
            description={ta("modelsEmptyDesc")}
            action={
              <Button variant="primary" onClick={openCreateModel}>
                <Plus className="h-3.5 w-3.5" />
                <span>{ta("addModel")}</span>
              </Button>
            }
          />
        </Panel>
      ) : (
        <Panel bodyPadding="default" className="space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <RadioGroup orientation="horizontal" aria-label={ta("modalityLabel")} value={modality}
              onValueChange={setModality} className="flex-row flex-wrap gap-0.5 rounded-lg border border-border bg-bg p-0.5">
              {MODALITY_FILTERS.map((opt) => (
                <RadioGroupItem key={opt.value} value={opt.value} variant="segmented">
                  {ta(opt.key)}
                </RadioGroupItem>
              ))}
            </RadioGroup>

            <div className="flex flex-wrap items-center gap-2">
              <PriceUnitToggle unit={priceUnit} onChange={setPriceUnit} label={ta("modelPriceUnit")} testId="admin-model-price-unit" />
              <Input
                id="models-filter-query"
                value={modelQuery}
                onChange={(e) => setModelQuery(e.target.value)}
                placeholder={ta("modelsFilterPlaceholder")}
                leadingIcon={<Search className="h-3.5 w-3.5" />}
                containerClassName="w-[220px]"
              />
              <Select
                id="models-filter-access"
                value={accessFilter}
                onChange={setAccessFilter}
                className="w-[150px]"
              >
                <SelectOption value="all">{ta("modalityAll")}</SelectOption>
                <SelectOption value="public">{adminEnumLabel(ta, "public")}</SelectOption>
                <SelectOption value="whitelist_only">{adminEnumLabel(ta, "whitelist_only")}</SelectOption>
              </Select>
              <Select
                id="models-filter-margin"
                aria-label={ta("marginStatusFilter")}
                value={marginFilter}
                onChange={setMarginFilter}
                className="w-[170px]"
              >
                {MARGIN_FILTERS.map(({ value, key }) => (
                  <SelectOption key={value} value={value}>{value === "all" ? ta("marginStatusFilter") : ta(key)}</SelectOption>
                ))}
              </Select>
              <span className="text-[12px] text-fg-2 tabular-mono">
                {ta("catalogModelCount").replace("{count}", String(filteredModels.length))}
              </span>
            </div>
          </div>

          <DataTable
            className="lg:[&_table]:min-w-0 lg:[&_table]:table-fixed lg:[&_td]:px-2 lg:[&_th]:px-2"
            columns={modelColumns}
            rows={filteredModels}
            rowKey={(r) => r.id}
            selectedKey={inspectorOpen ? selectedModelId : undefined}
            onRowSelect={openRoutesInspector}
            emptyMessage={ta("modelsEmptyFilter")}
            framed={false}
            hasActiveFilters={hasActiveFilters}
            onResetFilters={hasActiveFilters ? resetFilters : undefined}
            pageSizeOptions={[20, 50, 100]}
          />
        </Panel>
      )}

      {priceDetails ? <ModelPriceDetailsDrawer key={priceDetails.id} model={priceDetails} baseCurrency={currency}
        unit={priceUnit} setUnit={setPriceUnit} onClose={() => setPriceDetailsId("")} ta={ta} /> : null}

      <Drawer
        open={inspectorOpen && Boolean(activeModel)}
        width={920}
        onOpenChange={(open) => {
          if (!open) {
            setInspectorOpen(false);
            setSimulateOpen(false);
          }
        }}
        title={activeModel?.id ?? ""}
        subtitle={
          activeModel
            ? `${activeRetailSummary} · ${currency || ta("currencyUnset")} · ${ta("revLabel").replace("{rev}", String(activeModel.retail_revision))}`
            : undefined
        }
        footer={
          activeModel ? (
            <div className="flex w-full flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  type="button"
                  variant="secondary"
                  size="default"
                  data-testid="probe-batch"
                  loading={probingRoutes}
                  disabled={probingRoutes}
                  onClick={() => void handleProbeRoutes()}
                >
                  <Activity className="h-3.5 w-3.5" />
                  <span>{ta("testRouteProbe")}</span>
                </Button>
                <Button
                  type="button"
                  variant="secondary"
                  size="default"
                  onClick={() => setSimulateOpen((open) => !open)}
                  data-testid="open-simulator-btn"
                >
                  <Calculator className="h-3.5 w-3.5" />
                  <span>{ta("simulatePricing")}</span>
                </Button>
                <Button
                  type="button"
                  variant="secondary"
                  size="default"
                  onClick={() => openEditModel(activeModel)}
                >
                  {ta("editRetailPricing")}
                </Button>
              </div>
              <Button
                type="button"
                variant="primary"
                size="default"
                data-testid="create-route"
                onClick={(event) => {
                  // WebKit can activate a button without focusing it. Preserve the drawer opener.
                  event.currentTarget.focus({ preventScroll: true });
                  openAttachRoute();
                }}
              >
                <Plus className="h-3.5 w-3.5" />
                <span>{ta("attachRoute")}</span>
              </Button>
            </div>
          ) : null
        }
      >
        {activeModel ? (
          <div className="space-y-4">
            <MetricStrip
              compact
              items={[
                {
                  label: ta("modelsMetricRoutingPolicy"),
                  value: activeModel.sticky_enabled
                    ? `${adminEnumLabel(ta, activeModel.routing_strategy)}${ta("routingStickySuffix")}`
                    : adminEnumLabel(ta, activeModel.routing_strategy),
                },
                { label: ta("modelsMetricAttachedRoutes"), value: `${routes.length}` },
                { label: ta("modelsMetricAccessMode"), value: adminEnumLabel(ta, activeModel.access_mode) },
                { label: ta("modelsMetricBillingMode"), value: adminEnumLabel(ta, activeModel.billing_mode) },
              ]}
            />

            {simulateOpen ? (
              <PriceSimulatorPanel
                key={activeModel.id}
                modelId={activeModel.id}
                modality={activeModel.modality}
                onClose={() => setSimulateOpen(false)}
              />
            ) : null}

            <ReferencePlanEditor key={activeModel.id} modelID={activeModel.id} modality={activeModel.modality} routes={routes} />
            <section className="space-y-2.5">
              {routeToggleError ? (
                <div role="alert" className="rounded-md bg-negative-bg px-3 py-2 text-[13px] text-negative-fg">
                  {routeToggleError}
                </div>
              ) : null}
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h3 className="text-[14px] font-semibold text-fg">
                  {ta("modelsMetricAttachedRoutes")}
                </h3>
                <span className="text-[12px] text-fg-2">
                  {ta("recordsCount").replace("{count}", String(routes.length))}
                </span>
              </div>
              <div className="rounded-xl border border-border bg-card">
                <ModelRoutesTable
                  ta={ta}
                  routes={routes}
                  margins={margins}
                  pendingRouteIds={pendingRouteIds}
                  onToggleRoute={(route, enabled) => void handleToggleRoute(route, enabled)}
                  onEditRoute={openEditRoute}
                  onDeleteRoute={(routeId) => void handleDeleteRoute(routeId)}
                />
              </div>
            </section>
          </div>
        ) : null}
      </Drawer>

      <ModelFormPanel
        open={modelDrawerOpen}
        initial={editingModel}
        currency={currency}
        onSaved={handleModelSaved}
        onClose={closeModelDrawer}
      />
      {activeModel ? (
        <RouteFormPanel
          open={routeDrawerOpen}
          model={activeModel}
          baseCurrency={currency}
          fxRatePPM={fxRatePPM}
          marginFloorBPS={marginFloorBPS}
          providers={providers}
          defaultProviderId={providers[0]?.id ?? ""}
          editing={editingRoute}
          onSaved={handleRouteSaved}
          onClose={closeRouteDrawer}
        />
      ) : null}
    </div>
  );
}
