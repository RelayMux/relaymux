import { Activity, Calculator, GitBranch, Pencil, Plus, Search, Trash2 } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Drawer,
  EmptyState,
  Input,
  MetricStrip,
  Panel,
  Radio,
  Select,
  SelectOption,
  StatusDot,
  type ColumnDef,
} from "@/components/ui";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { AdminPageHeader } from "./AdminPageHeader";
import { adminEnumLabel, adminModalityLabel } from "./adminEnums";
import type { AdminMessageKey } from "./i18n";
import { ModelFormPanel } from "./ModelFormPanel";
import { ModelRoutesTable } from "./ModelRoutesTable";
import { PriceSimulatorPanel } from "./PriceSimulatorPanel";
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
  const [modelQuery, setModelQuery] = useState("");
  const [modality, setModality] = useState("All");
  const [accessFilter, setAccessFilter] = useState("all");
  const [selectedModelId, setSelectedModelId] = useState("");
  const [inspectorOpen, setInspectorOpen] = useState(false);
  const [routes, setRoutes] = useState<AdminRouteWithProvider[]>([]);
  const [margins, setMargins] = useState<Record<string, RouteMarginInfo>>({});
  const [modelDrawerOpen, setModelDrawerOpen] = useState(false);
  const [editingModel, setEditingModel] = useState<AdminModel | null>(null);
  const [routeDrawerOpen, setRouteDrawerOpen] = useState(false);
  const [editingRoute, setEditingRoute] = useState<AdminRouteWithProvider["route"] | null>(null);
  const [simulateOpen, setSimulateOpen] = useState(false);
  const [probingRoutes, setProbingRoutes] = useState(false);
  const [statusMsg, setStatusMsg] = useState("");
  const [errorMsg, setErrorMsg] = useState("");
  const handledCreateSignal = useRef(0);
  const onCreateHandledRef = useRef(onCreateHandled);
  onCreateHandledRef.current = onCreateHandled;

  const loadCatalog = useCallback(async () => {
    const [mRes, pRes, sRes] = await Promise.all([
      apiRequest<{ data: AdminModel[] }>("/api/v1/admin/models"),
      apiRequest<{ data: AdminProvider[] }>("/api/v1/admin/providers"),
      apiRequest<{ settings: { base_currency: string } }>("/api/v1/admin/settings"),
    ]);
    const list = mRes.data ?? [];
    setModels(list);
    setProviders(pRes.data ?? []);
    setCurrency(sRes.settings?.base_currency || "");
    setSelectedModelId((prev) => {
      if (prev && list.some((m) => m.id === prev)) return prev;
      return "";
    });
  }, []);

  const loadRoutes = useCallback(async (modelId: string) => {
    if (!modelId) {
      setRoutes([]);
      setMargins({});
      return;
    }
    const [rRes, mgRes] = await Promise.all([
      apiRequest<{ data: AdminRouteWithProvider[] }>(`/api/v1/admin/models/${encodeURIComponent(modelId)}/routes`),
      apiRequest<{ routes?: RouteMarginInfo[] }>(`/api/v1/admin/models/${encodeURIComponent(modelId)}/margin`),
    ]);
    setRoutes(rRes.data ?? []);
    const map: Record<string, RouteMarginInfo> = {};
    for (const info of mgRes.routes ?? []) map[info.route_id] = info;
    setMargins(map);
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
      void loadRoutes(selectedModelId);
    } else if (!selectedModelId) {
      setRoutes([]);
      setMargins({});
    }
  }, [inspectorOpen, selectedModelId, loadRoutes]);

  const filteredModels = useMemo(() => {
    const q = modelQuery.trim().toLowerCase();
    return models.filter((m) => {
      const modMatch = modality === "All" || m.modality.toLowerCase() === modality.toLowerCase();
      const accessMatch = accessFilter === "all" || m.access_mode === accessFilter;
      const qMatch = !q || m.id.toLowerCase().includes(q) || m.display_name.toLowerCase().includes(q);
      return modMatch && accessMatch && qMatch;
    });
  }, [models, modelQuery, modality, accessFilter]);

  const activeModel = models.find((m) => m.id === selectedModelId) ?? null;
  const hasActiveFilters = modelQuery.trim() !== "" || modality !== "All" || accessFilter !== "all";

  function resetFilters() {
    setModelQuery("");
    setModality("All");
    setAccessFilter("all");
  }

  function formatRetailPricing(model: AdminModel): string {
    if (model.billing_mode === "per_call") {
      return ta("pricingPerCall").replace("{amount}", formatMicroAmount(model.fixed_micro, currency));
    }
    if (model.billing_mode === "items") {
      return ta("pricingTieredSpec");
    }
    return ta("pricingTokenSummary")
      .replace("{input}", formatMicroAmount(model.input_micro_per_1m, currency))
      .replace("{output}", formatMicroAmount(model.output_micro_per_1m, currency));
  }

  function openRoutesInspector(model: AdminModel) {
    setErrorMsg("");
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
    if (activeId) await loadRoutes(activeId);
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
      await loadRoutes(activeModel.id);
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : ta("routeDeleteFailed"));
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

  const modelColumns: ColumnDef<AdminModel>[] = [
    {
      key: "model",
      header: ta("catalogColModel"),
      sortable: true,
      sortValue: (r) => r.id,
      cell: (r) => (
        <div className="min-w-0">
          <div className="truncate font-medium text-arco-text-1">{r.id}</div>
          {r.display_name && r.display_name !== r.id ? (
            <div className="truncate text-[12px] text-arco-text-3">{r.display_name}</div>
          ) : null}
        </div>
      ),
    },
    {
      key: "modality",
      header: ta("modalityLabel"),
      cell: (r) => <Badge>{adminModalityLabel(ta, r.modality)}</Badge>,
    },
    {
      key: "pricing",
      header: ta("catalogColRetailPricing"),
      mono: true,
      cell: (r) => <span className="text-[13px] text-arco-text-2">{formatRetailPricing(r)}</span>,
    },
    {
      key: "routing",
      header: ta("catalogColRouting"),
      cell: (r) => (
        <span className="text-[13px] text-arco-text-2">
          {r.sticky_enabled
            ? `${adminEnumLabel(ta, r.routing_strategy)}${ta("routingStickySuffix")}`
            : adminEnumLabel(ta, r.routing_strategy)}
        </span>
      ),
    },
    {
      key: "access",
      header: ta("catalogColAccess"),
      cell: (r) => (
        <div className="flex flex-wrap items-center gap-1.5">
          <StatusDot
            tone={r.enabled ? "healthy" : "neutral"}
            label={r.enabled ? ta("enabledLabel") : ta("disabledLabel")}
          />
          {r.access_mode === "whitelist_only" ? (
            <Badge tone="warning" className="text-[12px]">
              {adminEnumLabel(ta, r.access_mode)}
            </Badge>
          ) : null}
        </div>
      ),
    },
    {
      key: "actions",
      header: "",
      align: "right",
      hideable: false,
      cell: (r) => (
        <div className="flex items-center justify-end gap-1" onClick={(e) => e.stopPropagation()}>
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
            <Pencil className="h-3.5 w-3.5 text-arco-text-2" />
          </Button>
          <Button
            type="button"
            size="icon"
            variant="ghost"
            aria-label={`${ta("modelsDeleteModelBtn")} ${r.id}`}
            onClick={() => void handleDeleteModel(r.id)}
          >
            <Trash2 className="h-3.5 w-3.5 text-arco-danger-6" />
          </Button>
        </div>
      ),
    },
  ];

  const activeRetailSummary = activeModel ? formatRetailPricing(activeModel) : "";

  return (
    <div className="w-full min-w-0 space-y-4 px-6 pt-3 pb-6">
      <AdminPageHeader
        section="models"
        actions={
          <Button variant="primary" data-testid="create-model" onClick={openCreateModel}>
            <Plus className="h-3.5 w-3.5" />
            <span>{ta("addModel")}</span>
          </Button>
        }
      />

      {statusMsg ? (
        <div className="rounded-arco-medium bg-arco-success-light-1 px-3 py-2 text-[13px] text-arco-success-6">
          {statusMsg}
        </div>
      ) : null}
      {errorMsg ? (
        <div role="alert" className="rounded-arco-medium bg-arco-danger-light-1 px-3 py-2 text-[13px] text-arco-danger-6">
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
            <Radio.Group
              type="button"
              size="small"
              value={modality}
              onChange={(val) => setModality(String(val))}
            >
              {MODALITY_FILTERS.map((opt) => (
                <Radio key={opt.value} value={opt.value}>
                  {ta(opt.key)}
                </Radio>
              ))}
            </Radio.Group>

            <div className="flex flex-wrap items-center gap-2">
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
              <span className="text-[12px] text-arco-text-3 tabular-mono">
                {ta("catalogModelCount").replace("{count}", String(filteredModels.length))}
              </span>
            </div>
          </div>

          <DataTable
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
                onClick={openAttachRoute}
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
                onClose={() => setSimulateOpen(false)}
              />
            ) : null}

            <section className="space-y-2.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h3 className="text-[14px] font-semibold text-arco-text-1">
                  {ta("modelsMetricAttachedRoutes")}
                </h3>
                <span className="text-[12px] text-arco-text-3">
                  {ta("recordsCount").replace("{count}", String(routes.length))}
                </span>
              </div>
              <div className="rounded-arco-large border border-arco-border-1 bg-arco-bg-2">
                <ModelRoutesTable
                  ta={ta}
                  routes={routes}
                  margins={margins}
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
      <RouteFormPanel
        open={routeDrawerOpen && Boolean(activeModel)}
        modelId={activeModel?.id ?? ""}
        providers={providers}
        defaultProviderId={providers[0]?.id ?? ""}
        editing={editingRoute}
        onSaved={handleRouteSaved}
        onClose={closeRouteDrawer}
      />
    </div>
  );
}
