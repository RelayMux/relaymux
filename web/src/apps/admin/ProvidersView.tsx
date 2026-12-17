import { Activity, Pencil, Plus, RefreshCw, RotateCcw, Trash2 } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Panel,
  PanelHeader,
  StatusDot,
  type ColumnDef,
} from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { AdminPageHeader } from "./AdminPageHeader";
import { adminEnumLabel } from "./adminEnums";
import { useAdminCatalogText } from "./catalogText";
import { useAdminText } from "./i18n";
import { ProviderFormDrawer } from "./ProviderFormDrawer";
import { ProxiesPanel } from "./ProxiesPanel";
import type { AdminProvider, AdminProxy, ProbeResult } from "./types";

interface PricingSyncDiff {
  route_id: string;
  model_id: string;
  upstream_model: string;
  cost_revision: number;
  status: string;
  reason?: string;
  proposed_cost_spec?: string;
}

interface PricingSyncPreview {
  provider_id: string;
  provider_name: string;
  ready_count: number;
  blocked_count: number;
  routes: PricingSyncDiff[];
}

export function ProvidersView() {
  const ta = useAdminText();
  const tc = useAdminCatalogText();
  const [providers, setProviders] = useState<AdminProvider[]>([]);
  const [proxies, setProxies] = useState<AdminProxy[]>([]);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [editingProvider, setEditingProvider] = useState<AdminProvider | null>(null);
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [probingBatch, setProbingBatch] = useState(false);
  const [probeResults, setProbeResults] = useState<Record<string, ProbeResult>>({});
  const [syncCurrency, setSyncCurrency] = useState("USD");
  const [preview, setPreview] = useState<PricingSyncPreview | null>(null);
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");

  const load = useCallback(async () => {
    const [pRes, xRes] = await Promise.all([
      apiRequest<{ data: AdminProvider[] }>("/api/v1/admin/providers"),
      apiRequest<{ data: AdminProxy[] }>("/api/v1/admin/proxies"),
    ]);
    const providerList = pRes.data ?? [];
    setProviders(providerList);
    setProxies(xRes.data ?? []);
    setSelectedIds((prev) => prev.filter((id) => providerList.some((p) => p.id === id)));
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  function openCreate() {
    setEditingProvider(null);
    setDrawerOpen(true);
    setErrMsg("");
    setMsg("");
  }

  function openEdit(p: AdminProvider) {
    setEditingProvider(p);
    setDrawerOpen(true);
    setErrMsg("");
    setMsg("");
  }

  function closeDrawer() {
    setDrawerOpen(false);
    setEditingProvider(null);
  }

  async function handleSaved({ editing, name }: { editing: boolean; name: string }) {
    closeDrawer();
    setMsg(
      ta(editing ? "providerUpdatedMsg" : "providerCreatedMsg").replace("{name}", name),
    );
    await load();
  }

  async function handleProbe(id: string) {
    setErrMsg("");
    setMsg("");
    try {
      const res = await apiRequest<ProbeResult>(`/api/v1/admin/providers/${id}/probe`, { method: "POST" });
      setProbeResults((prev) => ({ ...prev, [id]: res }));
      setMsg(
        res.ok
          ? `${ta("probeSucceededMsg")} HTTP ${res.status_code ?? 200} · ${res.latency_ms ?? 0}ms`
          : `${ta("probeFailedMsg")} ${res.error ?? `HTTP ${res.status_code ?? 0}`}`,
      );
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("probeActionFailed"));
    }
  }

  async function handleProbeBatch() {
    if (probingBatch) return;
    setErrMsg("");
    setMsg("");
    setProbingBatch(true);
    try {
      const body = selectedIds.length > 0 ? { provider_ids: selectedIds } : {};
      const res = await apiRequest<{ results: Record<string, ProbeResult> }>(
        "/api/v1/admin/providers/probe-batch",
        { method: "POST", body },
      );
      const results = res.results ?? {};
      setProbeResults((prev) => ({ ...prev, ...results }));
      const values = Object.values(results);
      if (values.length === 0) {
        setMsg(tc("catalogProbeBatchEmpty"));
      } else {
        const ok = values.filter((r) => r.ok).length;
        setMsg(
          tc("catalogProbeBatchDone")
            .replace("{ok}", String(ok))
            .replace("{failed}", String(values.length - ok)),
        );
      }
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : tc("catalogProbeBatchFailed"));
    } finally {
      setProbingBatch(false);
    }
  }

  async function handleResetCircuit(id: string) {
    setErrMsg("");
    try {
      await apiRequest(`/api/v1/admin/providers/${id}/reset-circuit`, { method: "POST" });
      setMsg(ta("providerCircuitReset"));
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("providerCircuitResetFailed"));
    }
  }

  async function handlePreviewSync(id: string) {
    setErrMsg("");
    setMsg("");
    try {
      const res = await apiRequest<PricingSyncPreview>(`/api/v1/admin/providers/${id}/pricing-sync/preview`, {
        method: "POST",
        body: { currency: syncCurrency },
      });
      setPreview(res);
      setMsg(
        ta("providerSyncPreviewMsg")
          .replace("{count}", String(res.routes.length))
          .replace("{ready}", String(res.ready_count))
          .replace("{blocked}", String(res.blocked_count)),
      );
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("providerSyncPreviewFailed"));
    }
  }

  async function handleApplySync() {
    if (!preview) return;
    const ready = preview.routes.filter((r) => r.status === "ready" && r.proposed_cost_spec);
    if (ready.length === 0) return;
    setErrMsg("");
    try {
      await apiRequest(`/api/v1/admin/providers/${preview.provider_id}/pricing-sync/apply`, {
        method: "POST",
        body: {
          confirm: true,
          updates: ready.map((r) => ({
            route_id: r.route_id,
            cost_revision: r.cost_revision,
            cost_spec_json: r.proposed_cost_spec,
          })),
        },
      });
      setMsg(ta("providerSyncAppliedMsg").replace("{count}", String(ready.length)));
      setPreview(null);
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("providerSyncApplyFailed"));
    }
  }

  async function handleDelete(id: string) {
    setErrMsg("");
    try {
      await apiRequest(`/api/v1/admin/providers/${id}`, { method: "DELETE" });
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("deleteFailed"));
    }
  }

  function toggleSelection(id: string) {
    setSelectedIds((prev) => (prev.includes(id) ? prev.filter((item) => item !== id) : [...prev, id]));
  }

  const columns: ColumnDef<AdminProvider>[] = [
    {
      key: "select",
      header: "",
      cell: (r) => (
        <input
          type="checkbox"
          checked={selectedIds.includes(r.id)}
          onChange={() => toggleSelection(r.id)}
          aria-label={tc("catalogSelectProvider").replace("{name}", r.name)}
          className="h-4 w-4 cursor-pointer"
        />
      ),
    },
    {
      key: "name",
      header: ta("providerLabel"),
      sortable: true,
      sortValue: (r) => r.name,
      cell: (r) => <span className="font-medium text-primary">{r.name}</span>,
    },
    {
      key: "proto",
      header: ta("protocolLabel"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.protocol_type,
      cell: (r) => <Badge>{r.protocol_type}</Badge>,
    },
    {
      key: "egress",
      header: ta("egressLabel"),
      sortable: true,
      sortValue: (r) => r.egress_mode,
      cell: (r) => <Badge tone={r.egress_mode === "proxy_required" ? "accent" : "neutral"}>{adminEnumLabel(ta, r.egress_mode)}</Badge>,
    },
    {
      key: "url",
      header: ta("baseUrlLabel"),
      mono: true,
      cell: (r) => <span className="text-secondary">{r.base_url}</span>,
    },
    {
      key: "health",
      header: ta("colHealth"),
      sortable: true,
      sortValue: (r) => r.health_status,
      cell: (r) => (
        <StatusDot
          tone={r.health_status === "healthy" ? "healthy" : r.health_status === "circuit_open" ? "danger" : "warning"}
          label={adminEnumLabel(ta, r.health_status)}
        />
      ),
    },
    {
      key: "probe",
      header: ta("probeResult"),
      cell: (r) => {
        const result = probeResults[r.id];
        if (!result) return <span className="text-[12px] text-tertiary">--</span>;
        return (
          <div className="flex flex-col items-start gap-0.5" data-testid={`provider-probe-result-${r.id}`}>
            <Badge tone={result.ok ? "healthy" : "danger"}>
              {result.ok ? ta("probeOk") : ta("probeFailed")}
              {typeof result.status_code === "number" && result.status_code > 0 ? ` · HTTP ${result.status_code}` : ""}
            </Badge>
            <span className="max-w-[200px] truncate text-[12px] text-tertiary" title={result.error ?? undefined}>
              {typeof result.latency_ms === "number" ? `${result.latency_ms}ms` : ""}
              {!result.ok && result.error ? `${typeof result.latency_ms === "number" ? " · " : ""}${result.error}` : ""}
            </span>
          </div>
        );
      },
    },
    {
      key: "actions",
      header: ta("actionsCol"),
      align: "right",
      cell: (r) => (
        <div className="flex items-center justify-end gap-1">
          <Button size="sm" variant="ghost" aria-label={ta("ariaEditName").replace("{name}", r.name)} onClick={() => openEdit(r)}>
            <Pencil className="h-3.5 w-3.5 text-secondary" />
          </Button>
          <Button size="sm" variant="secondary" onClick={() => void handleProbe(r.id)}>
            <Activity className="h-3.5 w-3.5" />
            <span>{ta("probeBtn")}</span>
          </Button>
          <Button size="sm" variant="ghost" aria-label={ta("ariaResetCircuit").replace("{name}", r.name)} onClick={() => void handleResetCircuit(r.id)}>
            <RotateCcw className="h-3.5 w-3.5 text-secondary" />
          </Button>
          <Button size="sm" variant="secondary" onClick={() => void handlePreviewSync(r.id)}>
            <RefreshCw className="h-3.5 w-3.5" />
            <span>{ta("syncBtn")}</span>
          </Button>
          <Button size="sm" variant="ghost" aria-label={ta("delete")} onClick={() => void handleDelete(r.id)}>
            <Trash2 className="h-3.5 w-3.5 text-danger" />
          </Button>
        </div>
      ),
    },
  ];

  return (
    <div className="mx-auto max-w-[1320px] space-y-6 p-4 md:p-6">
      <AdminPageHeader
        section="providers"
        actions={
          <Button variant="primary" data-testid="create-provider" onClick={openCreate}>
            <Plus className="h-3.5 w-3.5" />
            <span>{ta("providerAddBtn")}</span>
          </Button>
        }
      />
      {msg ? <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[14px] text-healthy">{msg}</div> : null}
      {errMsg ? <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[14px] text-danger">{errMsg}</div> : null}

      <Panel>
        <PanelHeader
          title={ta("configuredProvidersTitle")}
          action={
            <div className="flex flex-wrap items-center gap-2">
              <label htmlFor="provider-sync-currency" className="inline-flex items-center gap-1.5 text-[12px] text-secondary">
                <span>{ta("quickSyncCurrencyLabel")}</span>
                <select
                  id="provider-sync-currency"
                  value={syncCurrency}
                  onChange={(e) => setSyncCurrency(e.target.value)}
                  className="h-9 rounded-control border border-hairline bg-panel px-2 text-[14px] text-primary"
                >
                  <option value="USD">USD</option>
                  <option value="CNY">CNY</option>
                </select>
              </label>
              <Button
                size="sm"
                variant="secondary"
                data-testid="probe-batch"
                title={tc("catalogProbeBatchHint")}
                loading={probingBatch}
                disabled={probingBatch}
                onClick={() => void handleProbeBatch()}
              >
                <Activity className="h-3.5 w-3.5" />
                <span>{tc("catalogProbeBatch")}</span>
              </Button>
            </div>
          }
        />
        <div className="overflow-x-auto p-4 md:p-5">
          <DataTable
            columns={columns}
            rows={providers}
            rowKey={(r) => r.id}
            emptyMessage={ta("providersEmpty")}
            framed={false}
            toolbarRight={<span className="text-[12px] text-tertiary">{tc("catalogProbeBatchHint")}</span>}
          />
        </div>
      </Panel>

      {preview ? (
        <Panel className="p-5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <h3 className="text-[16px] font-semibold text-primary">{ta("providerSyncPreviewTitle").replace("{name}", preview.provider_name)}</h3>
              <p className="text-[14px] text-secondary">
                {ta("providerSyncCounts")
                  .replace("{ready}", String(preview.ready_count))
                  .replace("{blocked}", String(preview.blocked_count))}
              </p>
            </div>
            <div className="flex items-center gap-2">
              <Button size="sm" variant="ghost" onClick={() => setPreview(null)}>{ta("pluginDismiss")}</Button>
              <Button size="sm" variant="primary" disabled={preview.ready_count === 0} onClick={() => void handleApplySync()}>
                {ta("providerSyncConfirm").replace("{count}", String(preview.ready_count))}
              </Button>
            </div>
          </div>
          <div className="mt-3 divide-y divide-hairline border-t border-hairline">
            {preview.routes.map((d) => (
              <div key={d.route_id} className="flex flex-wrap items-center justify-between gap-2 py-2 text-[12px]">
                <span className="font-medium text-primary tabular-mono">{d.model_id} -&gt; {d.upstream_model}</span>
                <div className="flex items-center gap-2">
                  {d.reason ? <span className="text-tertiary">{d.reason}</span> : null}
                  <Badge tone={d.status === "ready" ? "healthy" : d.status === "unchanged" ? "neutral" : "warning"}>{adminEnumLabel(ta, d.status)}</Badge>
                </div>
              </div>
            ))}
          </div>
        </Panel>
      ) : null}

      <ProxiesPanel proxies={proxies} onReload={load} />

      <ProviderFormDrawer
        open={drawerOpen}
        editing={editingProvider}
        proxies={proxies}
        onClose={closeDrawer}
        onSaved={handleSaved}
      />
    </div>
  );
}
