import { Activity, Calculator, GripVertical, Pencil, Plus, Search, Trash2 } from "lucide-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  EmptyState,
  Input,
  MetricStrip,
  SplitInspector,
  StatusDot,
  type ColumnDef,
} from "@/components/ui";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { cn } from "@/lib/cn";
import type { AdminMessageKey } from "./i18n";
import { ModelFormPanel } from "./ModelFormPanel";
import { PriceSimulatorPanel } from "./PriceSimulatorPanel";
import { RouteFormPanel } from "./RouteFormPanel";
import type {
  AdminModel,
  AdminProvider,
  AdminRouteWithProvider,
  RouteMarginInfo,
} from "./types";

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

export function ModelsRoutesView({
  ta,
  createSignal,
}: {
  ta: (key: AdminMessageKey) => string;
  createSignal: number;
}) {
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
    for (const info of mgRes.routes ?? []) {
      map[info.route_id] = info;
    }
    setMargins(map);
  }, []);

  useEffect(() => {
    void loadCatalog();
  }, [loadCatalog]);

  useEffect(() => {
    if (createSignal > 0) {
      setPanel("createModel");
    }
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

  const activeModel =
    models.find((m) => m.id === selectedModelId) ?? filteredModels[0] ?? models[0] ?? null;

  async function handleDeleteModel(id: string) {
    setErrorMsg("");
    setStatusMsg("");
    try {
      await apiRequest(`/api/v1/admin/models/${encodeURIComponent(id)}`, { method: "DELETE" });
      setStatusMsg(`Deleted model ${id}.`);
      setPanel("none");
      await loadCatalog();
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : "Failed to delete model");
    }
  }

  async function handleDeleteRoute(routeId: string) {
    if (!activeModel) return;
    setErrorMsg("");
    try {
      await apiRequest(`/api/v1/admin/routes/${routeId}`, { method: "DELETE" });
      await loadRoutes(activeModel.id);
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : "Failed to delete route");
    }
  }

  async function handleProbeRoutes() {
    setErrorMsg("");
    setStatusMsg("");
    const uniqueProvIds = [...new Set(routes.map((r) => r.provider.id))];
    if (uniqueProvIds.length === 0) {
      setStatusMsg("No routes attached to probe.");
      return;
    }
    try {
      await Promise.all(
        uniqueProvIds.map((pid) =>
          apiRequest(`/api/v1/admin/providers/${pid}/probe`, { method: "POST" }),
        ),
      );
      setStatusMsg(`Probed ${uniqueProvIds.length} provider(s).`);
      if (activeModel) await loadRoutes(activeModel.id);
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : "Probe failed");
    }
  }

  const routeRows: RouteRow[] = routes.map((rp) => {
    const mg = margins[rp.route.id];
    const mStatus = mg?.status ?? "ok";
    return {
      id: rp.route.id,
      rawRoute: rp.route,
      priority: `P${rp.route.priority}`,
      weight: `${rp.route.weight}`,
      providerName: rp.provider.name,
      upstreamModel: rp.route.upstream_model,
      zone: rp.route.zone || "Global",
      marginStatus: mStatus,
      override: rp.route.allow_lossy_failover,
      health:
        rp.provider.health_status === "healthy"
          ? "healthy"
          : rp.provider.health_status === "circuit_open"
            ? "danger"
            : "warning",
    };
  });

  const routeColumns: ColumnDef<RouteRow>[] = [
    { key: "drag", header: "", cell: () => <GripVertical className="h-3.5 w-3.5 text-tertiary" /> },
    { key: "priority", header: "Priority", mono: true, cell: (r) => r.priority },
    { key: "weight", header: "Weight", mono: true, align: "right", cell: (r) => r.weight },
    { key: "provider", header: "Provider", cell: (r) => <span className="font-medium text-primary">{r.providerName}</span> },
    { key: "upstreamModel", header: "Upstream Model", mono: true, cell: (r) => <span className="text-[12px] text-secondary">{r.upstreamModel}</span> },
    { key: "zone", header: "Zone", cell: (r) => <span className="text-secondary">{r.zone}</span> },
    {
      key: "margin",
      header: "Margin Guard",
      align: "right",
      cell: (r) =>
        r.marginStatus === "margin_inversion" ? (
          <Badge tone={r.override ? "warning" : "danger"} className="tabular-mono">
            {r.override ? "Lossy Override" : "Blocked Inversion"}
          </Badge>
        ) : r.marginStatus === "cost_unknown" ? (
          <Badge tone="warning">Cost Unknown</Badge>
        ) : (
          <Badge tone="healthy">Protected</Badge>
        ),
    },
    { key: "health", header: "Health", align: "right", cell: (r) => <StatusDot tone={r.health} /> },
    {
      key: "actions",
      header: "",
      align: "right",
      cell: (r) => (
        <div className="flex items-center justify-end gap-1">
          <Button
            size="sm"
            variant="ghost"
            aria-label={`Edit route ${r.id}`}
            onClick={() => {
              setEditingRoute(r.rawRoute);
              setPanel("editRoute");
            }}
          >
            <Pencil className="h-3.5 w-3.5 text-secondary" />
          </Button>
          <Button size="sm" variant="ghost" aria-label={`Delete route ${r.id}`} onClick={() => void handleDeleteRoute(r.id)}>
            <Trash2 className="h-3.5 w-3.5 text-danger" />
          </Button>
        </div>
      ),
    },
  ];

  const retailSummary = activeModel
    ? activeModel.billing_mode === "per_call"
      ? `${formatMicroAmount(activeModel.fixed_micro, currency)} / call`
      : activeModel.billing_mode === "items"
        ? "Tiered / Spec Book"
        : `${formatMicroAmount(activeModel.input_micro_per_1m, currency)} / 1M in | ${formatMicroAmount(activeModel.output_micro_per_1m, currency)} / 1M out`
    : "";

  return (
    <SplitInspector
      listPane={
        <div className="flex h-full flex-col">
          <div className="space-y-2.5 border-b border-hairline p-3">
            <Input
              value={modelQuery}
              onChange={(e) => setModelQuery(e.target.value)}
              placeholder="Filter models..."
              leadingIcon={<Search className="h-3.5 w-3.5" />}
            />
            <div className="flex flex-wrap gap-1">
              {["All", "LLM", "Image", "Video", "Audio"].map((mod) => (
                <button
                  key={mod}
                  type="button"
                  onClick={() => setModality(mod)}
                  className={cn(
                    "h-6 rounded-control border px-2 text-[11px] font-medium transition-colors cursor-pointer",
                    modality === mod
                      ? "border-strong bg-elevated text-primary"
                      : "border-transparent text-secondary hover:bg-elevated hover:text-primary",
                  )}
                >
                  {mod}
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
                    <span className="truncate text-[12px] font-medium text-primary tabular-mono">{m.id}</span>
                  </div>
                  <Badge>{m.modality.toUpperCase()}</Badge>
                </button>
              );
            })}
            {filteredModels.length === 0 ? (
              <div className="p-4 text-[12px] text-tertiary">No models found.</div>
            ) : null}
          </div>
        </div>
      }
      inspectorPane={
        <div className="space-y-5">
          {statusMsg ? (
            <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[12px] text-healthy">
              {statusMsg}
            </div>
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
                setStatusMsg(`Saved model ${id}.`);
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
                setStatusMsg("Route published and verified by Margin Guard.");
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
                    <h1 className="text-[22px] font-semibold tracking-[-0.02em] text-primary tabular-mono">
                      {activeModel.id}
                    </h1>
                    <Badge>{activeModel.modality.toUpperCase()}</Badge>
                    <Badge tone="accent">{currency || "UNSET"} · Rev {activeModel.retail_revision}</Badge>
                  </div>
                  <div className="mt-2 flex flex-wrap items-center gap-3 text-[13px] text-secondary tabular-mono">
                    <span>{retailSummary}</span>
                    <Badge tone="healthy">
                      <StatusDot tone="healthy" label={activeModel.routing_strategy} />
                    </Badge>
                  </div>
                </div>
                <Button size="sm" variant="ghost" onClick={() => void handleDeleteModel(activeModel.id)}>
                  <Trash2 className="h-3.5 w-3.5 text-danger" />
                  <span className="text-danger">Delete Model</span>
                </Button>
              </div>

              <MetricStrip
                compact
                items={[
                  { label: "Routing Policy", value: activeModel.sticky_enabled ? `${activeModel.routing_strategy} + Sticky` : activeModel.routing_strategy },
                  { label: "Attached Routes", value: `${routes.length}` },
                  { label: "Access Mode", value: activeModel.access_mode },
                  { label: "Billing Mode", value: activeModel.billing_mode },
                ]}
              />

              <DataTable
                columns={routeColumns}
                rows={routeRows}
                rowKey={(r) => r.id}
                emptyMessage="No routes attached to this model yet."
              />
            </>
          ) : (
            <EmptyState
              title="No models configured"
              description="Create your first model and attach an upstream provider route to start serving traffic."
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
            <Button
              variant="secondary"
              size="default"
              disabled={!activeModel}
              onClick={() => setPanel("editModel")}
            >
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
  );
}
