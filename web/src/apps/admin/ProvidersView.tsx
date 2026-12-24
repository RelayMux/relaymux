import { Activity, Pencil, Plus, RefreshCw, RotateCcw, Search, Trash2 } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Input,
  Panel,
  PanelHeader,
  StatusDot,
  type ColumnDef,
} from "@/components/ui";
import { Checkbox, Select, SelectOption } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { AdminPageHeader } from "./AdminPageHeader";
import { adminEnumLabel } from "./adminEnums";
import { useAdminCatalogText } from "./catalogText";
import { useAdminText } from "./i18n";
import { ProviderFormDrawer } from "./ProviderFormDrawer";
import { ProviderOwnershipBadge } from "./ProviderOwnershipBadge";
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
  const [query, setQuery] = useState("");
  const [protocolFilter, setProtocolFilter] = useState("all");
  const [healthFilter, setHealthFilter] = useState("all");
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

  function resetFilters() {
    setQuery("");
    setProtocolFilter("all");
    setHealthFilter("all");
  }

  const protocolOptions = Array.from(new Set(providers.map((p) => p.protocol_type))).sort();
  const healthOptions = Array.from(
    new Set(["healthy", "circuit_open", "degraded", ...providers.map((p) => p.health_status)]),
  ).filter(Boolean);
  const trimmedQuery = query.trim().toLowerCase();
  const filteredProviders = providers.filter((p) => {
    const qMatch =
      !trimmedQuery ||
      p.name.toLowerCase().includes(trimmedQuery) ||
      p.base_url.toLowerCase().includes(trimmedQuery) ||
      p.protocol_type.toLowerCase().includes(trimmedQuery);
    const protoMatch = protocolFilter === "all" || p.protocol_type === protocolFilter;
    const healthMatch = healthFilter === "all" || p.health_status === healthFilter;
    return qMatch && protoMatch && healthMatch;
  });
  const hasActiveFilters =
    query.trim() !== "" || protocolFilter !== "all" || healthFilter !== "all";

  const columns: ColumnDef<AdminProvider>[] = [
    {
      key: "select",
      header: "",
      hideable: false,
      cell: (r) => (
        <Checkbox
          checked={selectedIds.includes(r.id)}
          onChange={() => toggleSelection(r.id)}
          aria-label={tc("catalogSelectProvider").replace("{name}", r.name)}
        />
      ),
    },
    {
      key: "name",
      header: ta("providerLabel"),
      sortable: true,
      sortValue: (r) => r.name,
      cell: (r) => <span className="font-medium text-fg">{r.name}</span>,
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
      key: "ownership",
      header: ta("m16AccountProxy"),
      sortable: true,
      sortValue: (r) => r.compute_connection_name || (r.is_orphan_modal ? "~orphan" : ""),
      cell: (r) => <ProviderOwnershipBadge owner={r} testId={`provider-ownership-${r.id}`} />,
    },
    {
      key: "url",
      header: ta("baseUrlLabel"),
      mono: true,
      cell: (r) => <span className="text-fg-2">{r.base_url}</span>,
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
        if (!result) return <span className="text-[12px] text-fg-2">--</span>;
        return (
          <div className="flex flex-col items-start gap-0.5" data-testid={`provider-probe-result-${r.id}`}>
            <Badge tone={result.ok ? "healthy" : "danger"}>
              {result.ok ? ta("probeOk") : ta("probeFailed")}
              {typeof result.status_code === "number" && result.status_code > 0 ? ` · HTTP ${result.status_code}` : ""}
            </Badge>
            <span className="max-w-[200px] truncate text-[12px] text-fg-2" title={result.error ?? undefined}>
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
      hideable: false,
      cell: (r) => (
        <div className="flex flex-wrap items-center justify-end gap-1">
          <Button size="sm" variant="ghost" aria-label={ta("ariaEditName").replace("{name}", r.name)} onClick={() => openEdit(r)}>
            <Pencil className="h-3.5 w-3.5 text-fg-2" />
          </Button>
          <Button size="sm" variant="secondary" onClick={() => void handleProbe(r.id)}>
            <Activity className="h-3.5 w-3.5" />
            <span>{ta("probeBtn")}</span>
          </Button>
          <Button size="sm" variant="ghost" aria-label={ta("ariaResetCircuit").replace("{name}", r.name)} onClick={() => void handleResetCircuit(r.id)}>
            <RotateCcw className="h-3.5 w-3.5 text-fg-2" />
          </Button>
          <Button size="sm" variant="secondary" onClick={() => void handlePreviewSync(r.id)}>
            <RefreshCw className="h-3.5 w-3.5" />
            <span>{ta("syncBtn")}</span>
          </Button>
          <Button size="sm" variant="ghost" aria-label={ta("delete")} onClick={() => void handleDelete(r.id)}>
            <Trash2 className="h-3.5 w-3.5 text-negative-fg" />
          </Button>
        </div>
      ),
    },
  ];

  return (
    <div className="w-full min-w-0 space-y-6 px-6 pt-3 pb-6">
      <AdminPageHeader
        section="providers"
        actions={
          <Button variant="primary" data-testid="create-provider" onClick={openCreate}>
            <Plus className="h-3.5 w-3.5" />
            <span>{ta("providerAddBtn")}</span>
          </Button>
        }
      />
      {msg ? <div className="rounded-md bg-positive-bg px-3 py-2 text-[14px] text-positive-fg">{msg}</div> : null}
      {errMsg ? <div role="alert" className="rounded-md bg-negative-bg px-3 py-2 text-[14px] text-negative-fg">{errMsg}</div> : null}

      <Panel>
        <PanelHeader
          title={ta("configuredProvidersTitle")}
          action={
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
          }
        />
        <div className="space-y-4 p-4 md:p-5">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-5">
            <Input
              id="provider-filter-query"
              label={ta("providerLabel")}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={ta("searchPlaceholder")}
              leadingIcon={<Search className="h-3.5 w-3.5" />}
              containerClassName="xl:col-span-2"
            />
            <Select
              id="provider-filter-protocol"
              label={ta("protocolLabel")}
              value={protocolFilter}
              onChange={setProtocolFilter}
            >
              <SelectOption value="all">{ta("logsAll")}</SelectOption>
              {protocolOptions.map((protocol) => (
                <SelectOption key={protocol} value={protocol}>
                  {protocol}
                </SelectOption>
              ))}
            </Select>
            <Select
              id="provider-filter-health"
              label={ta("colHealth")}
              value={healthFilter}
              onChange={setHealthFilter}
            >
              <SelectOption value="all">{ta("logsAll")}</SelectOption>
              {healthOptions.map((health) => (
                <SelectOption key={health} value={health}>
                  {adminEnumLabel(ta, health)}
                </SelectOption>
              ))}
            </Select>
            <Select
              id="provider-sync-currency"
              label={ta("currencyLabel")}
              value={syncCurrency}
              onChange={setSyncCurrency}
            >
              <SelectOption value="USD">USD</SelectOption>
              <SelectOption value="CNY">CNY</SelectOption>
            </Select>
          </div>
          <DataTable
            columns={columns}
            rows={filteredProviders}
            rowKey={(r) => r.id}
            emptyMessage={ta("providersEmpty")}
            framed={false}
            onResetFilters={resetFilters}
            hasActiveFilters={hasActiveFilters}
          />
        </div>
      </Panel>

      {preview ? (
        <Panel>
          <PanelHeader
            title={ta("providerSyncPreviewTitle").replace("{name}", preview.provider_name)}
            subtitle={ta("providerSyncCounts")
              .replace("{ready}", String(preview.ready_count))
              .replace("{blocked}", String(preview.blocked_count))}
            action={
              <div className="flex flex-wrap items-center gap-2">
                <Button size="sm" variant="ghost" onClick={() => setPreview(null)}>{ta("pluginDismiss")}</Button>
                <Button size="sm" variant="primary" disabled={preview.ready_count === 0} onClick={() => void handleApplySync()}>
                  {ta("providerSyncConfirm").replace("{count}", String(preview.ready_count))}
                </Button>
              </div>
            }
          />
          <div className="divide-y divide-border px-4 py-2 md:px-5">
            {preview.routes.map((d) => (
              <div key={d.route_id} className="flex flex-wrap items-center justify-between gap-2 py-2.5 text-[12px]">
                <span className="font-medium text-fg tabular-mono">{d.model_id} -&gt; {d.upstream_model}</span>
                <div className="flex flex-wrap items-center gap-2">
                  {d.reason ? <span className="text-fg-2">{d.reason}</span> : null}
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
