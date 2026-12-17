import { Activity, Calculator, GripVertical, Pencil, Plus, Search, Trash2 } from "lucide-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import { Badge, Button, DataTable, EmptyState, Input, MetricStrip, SplitInspector, StatusDot, type ColumnDef } from "@/components/ui";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { cn } from "@/lib/cn";
import { AdminPageHeader } from "./AdminPageHeader";
import { adminEnumLabel, adminModalityLabel } from "./adminEnums";
import type { AdminMessageKey } from "./i18n";
import { ModelFormPanel } from "./ModelFormPanel";
import { PriceSimulatorPanel } from "./PriceSimulatorPanel";
import { RouteFormPanel } from "./RouteFormPanel";
import type { AdminModel, AdminProvider, AdminRouteWithProvider, RouteMarginInfo } from "./types";

interface RouteRow {
  id: string;
  rawRoute: AdminRouteWithProvider["route"];
  priority: string;
  weight: string;
  providerName: string;
  upstreamModel: string;
  zone: string;
  marginStatus: string;
  override: boolean;
  health: "healthy" | "warning" | "danger";
}

type ActivePanel = "none" | "createModel" | "editModel" | "attachRoute" | "editRoute" | "simulate";

const MODALITY_OPTIONS = ["All", "LLM", "Image", "Video", "Audio"] as const;
const MODALITY_KEYS: Record<(typeof MODALITY_OPTIONS)[number], AdminMessageKey> = {
  All: "modalityAll",
  LLM: "modalityLlm",
  Image: "modalityImageLabel",
  Video: "modalityVideoLabel",
  Audio: "modalityAudioLabel",
};

export function ModelsRoutesView({ ta, createSignal }: { ta: (key: AdminMessageKey) => string; createSignal: number }) {
  const [models, setModels] = useState<AdminModel[]>([]);
  const [providers, setProviders] = useState<AdminProvider[]>([]);
  const [currency, setCurrency] = useState("");
  const [modelQuery, setModelQuery] = useState("");
  const [modality, setModality] = useState("All");
  const [selectedModelId, setSelectedModelId] = useState("");
  const [routes, setRoutes] = useState<AdminRouteWithProvider[]>([]);
  const [margins, setMargins] = useState<Record<string, RouteMarginInfo>>({});
  const [panel, setPanel] = useState<ActivePanel>("none");
  const [editingRoute, setEditingRoute] = useState<AdminRouteWithProvider["route"] | null>(null);
  const [statusMsg, setStatusMsg] = useState("");
  const [errorMsg, setErrorMsg] = useState("");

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
    if (createSignal > 0) setPanel("createModel");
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

  async function handleDeleteModel(id: string) {
    setErrorMsg("");
    setStatusMsg("");
    try {
      await apiRequest(`/api/v1/admin/models/${encodeURIComponent(id)}`, { method: "DELETE" });
      setStatusMsg(ta("modelsDeletedMsg").replace("{id}", id));
      setPanel("none");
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
    setErrorMsg("");
    setStatusMsg("");
    const uniqueProvIds = [...new Set(routes.map((r) => r.provider.id))];
    if (uniqueProvIds.length === 0) {
      setStatusMsg(ta("routeProbeEmpty"));
      return;
    }
    try {
      await Promise.all(uniqueProvIds.map((pid) => apiRequest(`/api/v1/admin/providers/${pid}/probe`, { method: "POST" })));
      setStatusMsg(ta("routeProbeDone").replace("{count}", String(uniqueProvIds.length)));
      if (activeModel) await loadRoutes(activeModel.id);
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : ta("probeActionFailed"));
    }
  }

  const routeRows: RouteRow[] = routes.map((rp) => {
    const mg = margins[rp.route.id];
    return {
      id: rp.route.id,
      rawRoute: rp.route,
      priority: `P${rp.route.priority}`,
      weight: `${rp.route.weight}`,
      providerName: rp.provider.name,
      upstreamModel: rp.route.upstream_model,
      zone: rp.route.zone || ta("routeZoneGlobal"),
      marginStatus: mg?.status ?? "ok",
      override: rp.route.allow_lossy_failover,
      health: rp.provider.health_status === "healthy" ? "healthy" : rp.provider.health_status === "circuit_open" ? "danger" : "warning",
    };
  });

  const routeColumns: ColumnDef<RouteRow>[] = [
    { key: "drag", header: "", cell: () => <GripVertical className="h-3.5 w-3.5 text-tertiary" /> },
    { key: "priority", header: ta("colPriority"), mono: true, cell: (r) => r.priority },
    { key: "weight", header: ta("colWeight"), mono: true, align: "right", cell: (r) => r.weight },
    { key: "provider", header: ta("providerLabel"), cell: (r) => <span className="font-medium text-primary">{r.providerName}</span> },
    { key: "upstreamModel", header: ta("colUpstreamModel"), mono: true, cell: (r) => <span className="text-[12px] text-secondary">{r.upstreamModel}</span> },
    { key: "zone", header: ta("colZone"), cell: (r) => <span className="text-secondary">{r.zone}</span> },
    {
      key: "margin",
      header: ta("colMarginGuard"),
      align: "right",
      cell: (r) =>
        r.marginStatus === "margin_inversion" ? (
          <Badge tone={r.override ? "warning" : "danger"}>
            {r.override ? ta("lossyOverride") : ta("marginBlockedInversion")}
          </Badge>
        ) : r.marginStatus === "cost_unknown" ? (
          <Badge tone="warning">{ta("marginCostUnknown")}</Badge>
        ) : (
          <Badge tone="healthy">{ta("marginProtected")}</Badge>
        ),
    },
    { key: "health", header: ta("colHealth"), align: "right", cell: (r) => <StatusDot tone={r.health} /> },
    {
      key: "actions",
      header: "",
      align: "right",
      cell: (r) => (
        <div className="flex items-center justify-end gap-1">
          <Button
            size="sm"
            variant="ghost"
            aria-label={ta("ariaEditRoute").replace("{id}", r.id)}
            onClick={() => {
              setEditingRoute(r.rawRoute);
              setPanel("editRoute");
            }}
          >
            <Pencil className="h-3.5 w-3.5 text-secondary" />
          </Button>
          <Button
            size="sm"
            variant="ghost"
            aria-label={ta("ariaDeleteRoute").replace("{id}", r.id)}
            onClick={() => void handleDeleteRoute(r.id)}
          >
            <Trash2 className="h-3.5 w-3.5 text-danger" />
          </Button>
        </div>
      ),
    },
  ];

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
    <div className="flex min-h-[calc(100vh-48px)] flex-col">
      <div className="border-b border-hairline bg-panel px-4 py-5 md:px-6">
        <AdminPageHeader section="models" />
      </div>
      <SplitInspector
        className="min-h-0 flex-1"
        listPane={
        <div className="flex h-full flex-col">
          <div className="space-y-2.5 border-b border-hairline p-4">
            <Input
              value={modelQuery}
              onChange={(e) => setModelQuery(e.target.value)}
              placeholder={ta("modelsFilterPlaceholder")}
              leadingIcon={<Search className="h-3.5 w-3.5" />}
            />
            <div className="flex flex-wrap gap-1">
              {MODALITY_OPTIONS.map((mod) => (
                <button
                  key={mod}
                  type="button"
                  onClick={() => setModality(mod)}
                  className={cn(
                    "h-9 rounded-control border px-3 text-[12px] font-medium transition-colors cursor-pointer",
                    modality === mod
                      ? "border-strong bg-elevated text-primary"
                      : "border-transparent text-secondary hover:bg-elevated hover:text-primary",
                  )}
                >
                  {ta(MODALITY_KEYS[mod])}
                </button>
              ))}
            </div>
          </div>

          <div className="divide-y divide-hairline">
            {filteredModels.map((m) => {
              const selected = m.id === activeModel?.id;
              return (
                <button
                  key={m.id}
                  type="button"
                  onClick={() => {
                    setSelectedModelId(m.id);
                    setPanel("none");
                  }}
                  className={cn(
                    "flex w-full items-center justify-between gap-2 px-3 py-2.5 text-left transition-colors cursor-pointer",
                    selected ? "border-l-2 border-l-accent bg-elevated" : "hover:bg-elevated",
                  )}
                >
                  <div className="flex min-w-0 items-center gap-2">
                    <StatusDot tone={m.enabled ? "healthy" : "neutral"} />
                    <span className="truncate text-[14px] font-medium text-primary tabular-mono">{m.id}</span>
                  </div>
                  <Badge>{adminModalityLabel(ta, m.modality)}</Badge>
                </button>
              );
            })}
            {filteredModels.length === 0 ? <div className="p-5 text-[14px] text-tertiary">{ta("modelsEmptyFilter")}</div> : null}
          </div>
        </div>
      }
      inspectorPane={
        <div className="space-y-6">
          {statusMsg ? (
            <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[12px] text-healthy">{statusMsg}</div>
          ) : null}
          {errorMsg ? (
            <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[12px] text-danger">
              {errorMsg}
            </div>
          ) : null}

          {panel === "createModel" || (panel === "editModel" && activeModel) ? (
            <ModelFormPanel
              key={panel === "editModel" ? activeModel?.id : "new"}
              initial={panel === "editModel" ? activeModel : null}
              currency={currency}
              onClose={() => setPanel("none")}
              onSaved={async (id) => {
                setPanel("none");
                setSelectedModelId(id);
                setStatusMsg(ta("modelSavedMsg").replace("{id}", id));
                await loadCatalog();
              }}
            />
          ) : null}

          {(panel === "attachRoute" || panel === "editRoute") && activeModel ? (
            <RouteFormPanel
              key={panel === "editRoute" ? editingRoute?.id : "new-route"}
              modelId={activeModel.id}
              providers={providers}
              editing={panel === "editRoute" ? editingRoute : null}
              onClose={() => setPanel("none")}
              onSaved={async () => {
                setPanel("none");
                setEditingRoute(null);
                setStatusMsg(ta("routeSavedMsg"));
                await loadRoutes(activeModel.id);
              }}
            />
          ) : null}

          {panel === "simulate" && activeModel ? (
            <PriceSimulatorPanel modelId={activeModel.id} onClose={() => setPanel("none")} />
          ) : null}

          {activeModel ? (
            <>
              <div className="flex flex-wrap items-start justify-between gap-3">
                <div>
                  <div className="flex flex-wrap items-center gap-2">
                    <h2 className="text-[22px] font-semibold text-primary tabular-mono">{activeModel.id}</h2>
                    <Badge>{adminModalityLabel(ta, activeModel.modality)}</Badge>
                    <Badge tone="accent">
                      {currency || ta("currencyUnset")} · {ta("revLabel").replace("{rev}", String(activeModel.retail_revision))}
                    </Badge>
                  </div>
                  <div className="mt-2 flex flex-wrap items-center gap-3 text-[14px] text-secondary">
                    <span>{retailSummary}</span>
                    <Badge tone="healthy">
                      <StatusDot tone="healthy" label={adminEnumLabel(ta, activeModel.routing_strategy)} />
                    </Badge>
                  </div>
                </div>
                <Button size="sm" variant="ghost" onClick={() => void handleDeleteModel(activeModel.id)}>
                  <Trash2 className="h-3.5 w-3.5 text-danger" />
                  <span className="text-danger">{ta("modelsDeleteModelBtn")}</span>
                </Button>
              </div>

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

              <DataTable columns={routeColumns} rows={routeRows} rowKey={(r) => r.id} emptyMessage={ta("routesEmpty")} />
            </>
          ) : (
            <EmptyState
              title={ta("modelsEmptyTitle")}
              description={ta("modelsEmptyDesc")}
              action={
                <Button variant="primary" onClick={() => setPanel("createModel")}>
                  {ta("addModel")}
                </Button>
              }
            />
          )}
        </div>
      }
      footerPane={
        <>
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="secondary" size="default" onClick={() => void handleProbeRoutes()}>
              <Activity className="h-3.5 w-3.5" />
              <span>{ta("testRouteProbe")}</span>
            </Button>
            <Button
              variant="secondary"
              size="default"
              disabled={!activeModel}
              onClick={() => setPanel((p) => (p === "simulate" ? "none" : "simulate"))}
              data-testid="open-simulator-btn"
            >
              <Calculator className="h-3.5 w-3.5" />
              <span>{ta("simulatePricing")}</span>
            </Button>
            <Button variant="secondary" size="default" disabled={!activeModel} onClick={() => setPanel("editModel")}>
              {ta("editRetailPricing")}
            </Button>
          </div>
          <Button
            variant="primary"
            size="default"
            disabled={!activeModel}
            onClick={() => {
              setEditingRoute(null);
              setPanel((p) => (p === "attachRoute" ? "none" : "attachRoute"));
            }}
          >
            <Plus className="h-3.5 w-3.5" />
            <span>{ta("attachRoute")}</span>
          </Button>
        </>
      }
      />
    </div>
  );
}
