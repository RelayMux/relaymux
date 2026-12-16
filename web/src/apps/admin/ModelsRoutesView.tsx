import { Activity, GripVertical, Plus, Search, Trash2 } from "lucide-react";
import { type FormEvent, useCallback, useEffect, useMemo, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  EmptyState,
  Input,
  MetricStrip,
  Panel,
  SplitInspector,
  StatusDot,
  type ColumnDef,
} from "@/components/ui";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { cn } from "@/lib/cn";
import type { AdminMessageKey } from "./i18n";
import type {
  AdminModel,
  AdminProvider,
  AdminRouteWithProvider,
  RouteMarginInfo,
} from "./types";

interface RouteRow {
  id: string;
  providerId: string;
  priority: string;
  weight: string;
  providerName: string;
  upstreamModel: string;
  zone: string;
  marginStatus: string;
  override: boolean;
  health: "healthy" | "warning" | "danger";
}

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

  const [showModelForm, setShowModelForm] = useState(false);
  const [showRouteForm, setShowRouteForm] = useState(false);
  const [statusMsg, setStatusMsg] = useState("");
  const [errorMsg, setErrorMsg] = useState("");

  // Model form fields
  const [mId, setMId] = useState("");
  const [mModality, setMModality] = useState("llm");
  const [mBilling, setMBilling] = useState("per_token");
  const [mInPrice, setMInPrice] = useState("10");
  const [mOutPrice, setMOutPrice] = useState("40");
  const [mFixedPrice, setMFixedPrice] = useState("1");

  // Route form fields
  const [rProviderId, setRProviderId] = useState("");
  const [rUpstreamModel, setRUpstreamModel] = useState("");
  const [rPriority, setRPriority] = useState("10");
  const [rWeight, setRWeight] = useState("100");
  const [rZone, setRZone] = useState("");
  const [rCostSpec, setRCostSpec] = useState(
    '{"v":1,"currency":"CNY","items":[{"meter":"input_tokens","basis":1000000,"tiers":[{"price_micro":5000000}]},{"meter":"output_tokens","basis":1000000,"tiers":[{"price_micro":20000000}]}]}',
  );
  const [rAllowLossy, setRAllowLossy] = useState(false);

  const loadCatalog = useCallback(async () => {
    const [mRes, pRes, sRes] = await Promise.all([
      apiRequest<{ data: AdminModel[] }>("/api/v1/admin/models"),
      apiRequest<{ data: AdminProvider[] }>("/api/v1/admin/providers"),
      apiRequest<{ settings: { base_currency: string } }>("/api/v1/admin/settings"),
    ]);
    const list = mRes.data ?? [];
    const provs = pRes.data ?? [];
    setModels(list);
    setProviders(provs);
    setCurrency(sRes.settings?.base_currency || "");
    if (provs.length > 0 && !rProviderId) {
      setRProviderId(provs[0].id);
    }
    if (list.length > 0) {
      setSelectedModelId((prev) => (prev && list.some((m) => m.id === prev) ? prev : list[0].id));
    }
  }, [rProviderId]);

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
      setShowModelForm(true);
      setShowRouteForm(false);
    }
  }, [createSignal]);

  useEffect(() => {
    if (selectedModelId) {
      void loadRoutes(selectedModelId);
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

  async function handleSaveModel(e: FormEvent) {
    e.preventDefault();
    setErrorMsg("");
    setStatusMsg("");
    try {
      const existing = models.find((m) => m.id === mId.trim());
      await apiRequest<AdminModel>("/api/v1/admin/models", {
        method: "POST",
        body: {
          id: mId.trim(),
          display_name: mId.trim(),
          modality: mModality,
          access_mode: "public",
          routing_strategy: "failover",
          sticky_enabled: true,
          billing_mode: mBilling,
          input_micro_per_1m: Math.round(Number(mInPrice || 0) * 1_000_000),
          output_micro_per_1m: Math.round(Number(mOutPrice || 0) * 1_000_000),
          fixed_micro: Math.round(Number(mFixedPrice || 0) * 1_000_000),
          retail_revision: existing?.retail_revision ?? 0,
          visible_in_storefront: true,
          enabled: true,
        },
      });
      setShowModelForm(false);
      setSelectedModelId(mId.trim());
      setStatusMsg(`Saved model ${mId.trim()}.`);
      await loadCatalog();
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : "Failed to save model");
    }
  }

  async function handleAttachRoute(e: FormEvent) {
    e.preventDefault();
    if (!activeModel) return;
    setErrorMsg("");
    setStatusMsg("");
    try {
      await apiRequest(`/api/v1/admin/models/${encodeURIComponent(activeModel.id)}/routes`, {
        method: "POST",
        body: {
          provider_id: rProviderId,
          upstream_model: rUpstreamModel.trim(),
          priority: Number(rPriority || 10),
          weight: Number(rWeight || 100),
          zone: rZone.trim(),
          cost_spec_json: rCostSpec.trim(),
          allow_lossy_failover: rAllowLossy,
          enabled: true,
        },
      });
      setShowRouteForm(false);
      setRUpstreamModel("");
      setStatusMsg("Route attached and verified by Margin Guard.");
      await loadRoutes(activeModel.id);
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? `${err.code}: ${err.message}` : "Failed to attach route");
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
      providerId: rp.provider.id,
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
    {
      key: "provider",
      header: "Provider",
      cell: (r) => <span className="font-medium text-primary">{r.providerName}</span>,
    },
    {
      key: "upstreamModel",
      header: "Upstream Model",
      mono: true,
      cell: (r) => <span className="text-[12px] text-secondary">{r.upstreamModel}</span>,
    },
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
    {
      key: "health",
      header: "Health",
      align: "right",
      cell: (r) => <StatusDot tone={r.health} />,
    },
    {
      key: "del",
      header: "",
      align: "right",
      cell: (r) => (
        <Button size="sm" variant="ghost" onClick={() => void handleDeleteRoute(r.id)}>
          <Trash2 className="h-3.5 w-3.5 text-danger" />
        </Button>
      ),
    },
  ];

  const retailSummary = activeModel
    ? activeModel.billing_mode === "per_call"
      ? `${formatMicroAmount(activeModel.fixed_micro, currency)} / call`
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
                  onClick={() => setSelectedModelId(m.id)}
                  className={cn(
                    "flex w-full items-center justify-between gap-2 px-3 py-2.5 text-left transition-colors cursor-pointer",
                    selected ? "border-l-2 border-l-accent bg-elevated" : "hover:bg-elevated",
                  )}
                >
                  <div className="flex min-w-0 items-center gap-2">
                    <StatusDot tone={m.enabled ? "healthy" : "neutral"} />
                    <span className="truncate text-[12px] font-medium text-primary tabular-mono">
                      {m.id}
                    </span>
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
            <div
              role="alert"
              className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[12px] text-danger"
            >
              {errorMsg}
            </div>
          ) : null}

          {showModelForm ? (
            <Panel className="p-4">
              <h2 className="text-[14px] font-medium text-primary">Create / Update Model</h2>
              <form onSubmit={handleSaveModel} className="mt-3 grid grid-cols-1 gap-3 md:grid-cols-3">
                <Input label="Model ID" value={mId} onChange={(e) => setMId(e.target.value)} placeholder="gpt-5.2" required className="tabular-mono" />
                <div className="flex flex-col gap-1.5">
                  <label className="text-[12px] font-medium text-secondary">Modality</label>
                  <select
                    value={mModality}
                    onChange={(e) => setMModality(e.target.value)}
                    className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary"
                  >
                    <option value="llm">LLM</option>
                    <option value="image">Image</option>
                    <option value="video">Video</option>
                    <option value="audio">Audio</option>
                  </select>
                </div>
                <div className="flex flex-col gap-1.5">
                  <label className="text-[12px] font-medium text-secondary">Billing Mode</label>
                  <select
                    value={mBilling}
                    onChange={(e) => setMBilling(e.target.value)}
                    className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary"
                  >
                    <option value="per_token">Per Token</option>
                    <option value="per_call">Per Call</option>
                  </select>
                </div>
                {mBilling === "per_call" ? (
                  <Input label={`Fixed Price (${currency || "Credits"})`} value={mFixedPrice} onChange={(e) => setMFixedPrice(e.target.value)} className="tabular-mono" />
                ) : (
                  <>
                    <Input label={`Input / 1M (${currency || "Credits"})`} value={mInPrice} onChange={(e) => setMInPrice(e.target.value)} className="tabular-mono" />
                    <Input label={`Output / 1M (${currency || "Credits"})`} value={mOutPrice} onChange={(e) => setMOutPrice(e.target.value)} className="tabular-mono" />
                  </>
                )}
                <div className="md:col-span-3 flex justify-end gap-2">
                  <Button type="button" variant="ghost" onClick={() => setShowModelForm(false)}>Cancel</Button>
                  <Button type="submit" variant="primary">Save Model</Button>
                </div>
              </form>
            </Panel>
          ) : null}

          {showRouteForm && activeModel ? (
            <Panel className="p-4">
              <h2 className="text-[14px] font-medium text-primary">Attach Provider Route to {activeModel.id}</h2>
              <form onSubmit={handleAttachRoute} className="mt-3 grid grid-cols-1 gap-3 md:grid-cols-3">
                <div className="flex flex-col gap-1.5">
                  <label className="text-[12px] font-medium text-secondary">Provider</label>
                  <select
                    value={rProviderId}
                    onChange={(e) => setRProviderId(e.target.value)}
                    className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary"
                    required
                  >
                    {providers.map((p) => (
                      <option key={p.id} value={p.id}>{p.name}</option>
                    ))}
                  </select>
                </div>
                <Input label="Upstream Model" value={rUpstreamModel} onChange={(e) => setRUpstreamModel(e.target.value)} placeholder="claude-sonnet-4-6" required className="tabular-mono" />
                <Input label="Zone" value={rZone} onChange={(e) => setRZone(e.target.value)} placeholder="global / cn" />
                <Input label="Priority" type="number" value={rPriority} onChange={(e) => setRPriority(e.target.value)} className="tabular-mono" />
                <Input label="Weight" type="number" value={rWeight} onChange={(e) => setRWeight(e.target.value)} className="tabular-mono" />
                <label className="flex items-center gap-2 pt-5 text-[12px] text-secondary">
                  <input type="checkbox" checked={rAllowLossy} onChange={(e) => setRAllowLossy(e.target.checked)} />
                  <span>Audited allow_lossy_failover</span>
                </label>
                <div className="md:col-span-3 flex flex-col gap-1.5">
                  <label className="text-[12px] font-medium text-secondary">Procurement cost_spec_json</label>
                  <textarea
                    rows={3}
                    value={rCostSpec}
                    onChange={(e) => setRCostSpec(e.target.value)}
                    className="rounded-control border border-hairline bg-panel p-2 text-[12px] text-primary tabular-mono"
                    required
                  />
                </div>
                <div className="md:col-span-3 flex justify-end gap-2">
                  <Button type="button" variant="ghost" onClick={() => setShowRouteForm(false)}>Cancel</Button>
                  <Button type="submit" variant="primary">Publish Route</Button>
                </div>
              </form>
            </Panel>
          ) : null}

          {activeModel ? (
            <>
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
                <Button variant="primary" onClick={() => setShowModelForm(true)}>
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
              onClick={() => {
                if (activeModel) {
                  setMId(activeModel.id);
                  setMModality(activeModel.modality);
                  setMBilling(activeModel.billing_mode);
                  setMInPrice(String(activeModel.input_micro_per_1m / 1_000_000));
                  setMOutPrice(String(activeModel.output_micro_per_1m / 1_000_000));
                  setMFixedPrice(String(activeModel.fixed_micro / 1_000_000));
                }
                setShowModelForm(true);
              }}
            >
              {ta("editRetailPricing")}
            </Button>
          </div>
          <Button variant="primary" size="default" onClick={() => setShowRouteForm((v) => !v)}>
            <Plus className="h-3.5 w-3.5" />
            <span>{ta("attachRoute")}</span>
          </Button>
        </>
      }
    />
  );
}
