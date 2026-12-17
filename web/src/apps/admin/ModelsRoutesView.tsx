import { Activity, Calculator, Plus, Trash2 } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Badge, Button, EmptyState, MetricStrip, SplitInspector, StatusDot } from "@/components/ui";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { AdminPageHeader } from "./AdminPageHeader";
import { adminEnumLabel, adminModalityLabel } from "./adminEnums";
import type { AdminMessageKey } from "./i18n";
import { ModelFormPanel } from "./ModelFormPanel";
import { ModelsListPane } from "./ModelsListPane";
import { ModelRoutesTable } from "./ModelRoutesTable";
import { PriceSimulatorPanel } from "./PriceSimulatorPanel";
import { RouteFormPanel } from "./RouteFormPanel";
import type { AdminModel, AdminProvider, AdminRouteWithProvider, ProbeResult, RouteMarginInfo } from "./types";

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
  const [selectedModelId, setSelectedModelId] = useState("");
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
    if (list.length > 0) {
      setSelectedModelId((prev) => (prev && list.some((m) => m.id === prev) ? prev : list[0].id));
    } else {
      setSelectedModelId("");
    }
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
    if (selectedModelId) {
      void loadRoutes(selectedModelId);
    } else {
      setRoutes([]);
      setMargins({});
    }
  }, [selectedModelId, loadRoutes]);
  const filteredModels = useMemo(() => {
    const q = modelQuery.trim().toLowerCase();
    return models.filter((m) => {
      const modMatch = modality === "All" || m.modality.toLowerCase() === modality.toLowerCase();
      const qMatch = !q || m.id.toLowerCase().includes(q) || m.display_name.toLowerCase().includes(q);
      return modMatch && qMatch;
    });
  }, [models, modelQuery, modality]);
  const activeModel = models.find((m) => m.id === selectedModelId) ?? filteredModels[0] ?? models[0] ?? null;
  function openCreateModel() {
    setErrorMsg("");
    setEditingModel(null);
    setModelDrawerOpen(true);
  }
  function openEditModel() {
    if (!activeModel) return;
    setErrorMsg("");
    setEditingModel(activeModel);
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
    setSelectedModelId(id);
    setStatusMsg(ta("modelSavedMsg").replace("{id}", id));
    await loadCatalog();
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

  const retailSummary = activeModel
    ? activeModel.billing_mode === "per_call"
      ? ta("pricingPerCall").replace("{amount}", formatMicroAmount(activeModel.fixed_micro, currency))
      : activeModel.billing_mode === "items"
        ? ta("pricingTieredSpec")
        : ta("pricingTokenSummary")
            .replace("{input}", formatMicroAmount(activeModel.input_micro_per_1m, currency))
            .replace("{output}", formatMicroAmount(activeModel.output_micro_per_1m, currency))
    : "";

  return (
    <div className="mx-auto flex min-h-[calc(100vh-48px)] w-full max-w-[1320px] flex-col">
      <div className="border-b border-arco-border-2 bg-arco-bg-2 px-4 py-5 md:px-6">
        <AdminPageHeader
          section="models"
          actions={
            <Button variant="primary" data-testid="create-model" onClick={openCreateModel}>
              <Plus className="h-3.5 w-3.5" />
              <span>{ta("addModel")}</span>
            </Button>
          }
        />
      </div>
      <SplitInspector
        className="min-h-0 flex-1"
        listPane={
          <ModelsListPane
            ta={ta}
            query={modelQuery}
            onQueryChange={setModelQuery}
            modality={modality}
            onModalityChange={setModality}
            models={filteredModels}
            activeModelId={activeModel?.id}
            onSelectModel={setSelectedModelId}
          />
        }
        inspectorPane={
          <div className="space-y-5">
            {statusMsg ? (
              <div className="rounded-arco-medium bg-arco-success-light-1 px-3 py-2 text-[12px] text-arco-success-6">{statusMsg}</div>
            ) : null}
            {errorMsg ? (
              <div role="alert" className="rounded-arco-medium bg-arco-danger-light-1 px-3 py-2 text-[12px] text-arco-danger-6">
                {errorMsg}
              </div>
            ) : null}

            {activeModel ? (
              <>
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <h2 className="break-all text-[20px] font-semibold text-arco-text-1 tabular-mono md:text-[22px]">{activeModel.id}</h2>
                      <Badge>{adminModalityLabel(ta, activeModel.modality)}</Badge>
                      <Badge tone="accent">
                        {currency || ta("currencyUnset")} · {ta("revLabel").replace("{rev}", String(activeModel.retail_revision))}
                      </Badge>
                    </div>
                    <div className="mt-2 flex flex-wrap items-center gap-3 text-[14px] text-arco-text-2">
                      <span>{retailSummary}</span>
                      <Badge tone="healthy">
                        <StatusDot tone="healthy" label={adminEnumLabel(ta, activeModel.routing_strategy)} />
                      </Badge>
                    </div>
                  </div>
                  <Button size="sm" variant="ghost" onClick={() => void handleDeleteModel(activeModel.id)}>
                    <Trash2 className="h-3.5 w-3.5 text-arco-danger-6" />
                    <span className="text-arco-danger-6">{ta("modelsDeleteModelBtn")}</span>
                  </Button>
                </div>

                {simulateOpen ? (
                  <PriceSimulatorPanel key={activeModel.id} modelId={activeModel.id} onClose={() => setSimulateOpen(false)} />
                ) : null}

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

                <section className="space-y-3">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <h3 className="text-[14px] font-semibold text-arco-text-1">{ta("modelsMetricAttachedRoutes")}</h3>
                    <span className="text-[12px] text-arco-text-3">
                      {ta("recordsCount").replace("{count}", String(routes.length))}
                    </span>
                  </div>
                  <ModelRoutesTable
                    ta={ta}
                    routes={routes}
                    margins={margins}
                    onEditRoute={openEditRoute}
                    onDeleteRoute={(routeId) => void handleDeleteRoute(routeId)}
                  />
                </section>
              </>
            ) : (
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
            )}
          </div>
        }
        footerPane={
          <>
            <div className="flex flex-wrap items-center gap-2">
              <Button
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
                variant="secondary"
                size="default"
                disabled={!activeModel}
                onClick={() => setSimulateOpen((open) => !open)}
                data-testid="open-simulator-btn"
              >
                <Calculator className="h-3.5 w-3.5" />
                <span>{ta("simulatePricing")}</span>
              </Button>
              <Button variant="secondary" size="default" disabled={!activeModel} onClick={openEditModel}>
                {ta("editRetailPricing")}
              </Button>
            </div>
            <Button
              variant="primary"
              size="default"
              data-testid="create-route"
              disabled={!activeModel}
              onClick={openAttachRoute}
            >
              <Plus className="h-3.5 w-3.5" />
              <span>{ta("attachRoute")}</span>
            </Button>
          </>
        }
      />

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
