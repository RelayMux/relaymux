import { Activity, Pencil, Plus, RefreshCw, RotateCcw, Trash2 } from "lucide-react";
import { type FormEvent, useCallback, useEffect, useState } from "react";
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
import { ApiError, apiRequest } from "@/lib/api";
import { AdminPageHeader } from "./AdminPageHeader";
import { adminEnumLabel } from "./adminEnums";
import { useAdminText } from "./i18n";
import { ProxiesPanel } from "./ProxiesPanel";
import type { AdminProvider, AdminProxy, ProbeResult } from "./types";

function headersToText(headers?: Record<string, string> | null): string {
  return Object.entries(headers ?? {})
    .map(([key, value]) => `${key}: ${value}`)
    .join("\n");
}

function parseExtraHeaders(raw: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const rawLine of raw.split("\n")) {
    const line = rawLine.trim();
    if (!line) continue;
    const idx = line.indexOf(":");
    if (idx <= 0) throw new Error("invalid_header");
    const key = line.slice(0, idx).trim();
    if (!key) throw new Error("invalid_header");
    out[key] = line.slice(idx + 1).trim();
  }
  return out;
}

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
  const [providers, setProviders] = useState<AdminProvider[]>([]);
  const [proxies, setProxies] = useState<AdminProxy[]>([]);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [probeResults, setProbeResults] = useState<Record<string, ProbeResult>>({});
  const [name, setName] = useState("");
  const [proto, setProto] = useState("openai_chat");
  const [baseUrl, setBaseUrl] = useState("");
  const [apiKey, setApiKey] = useState("");
  const [egressMode, setEgressMode] = useState("direct");
  const [proxyId, setProxyId] = useState("");
  const [timeoutMs, setTimeoutMs] = useState("120000");
  const [maxConc, setMaxConc] = useState("20");
  const [extraHeaders, setExtraHeaders] = useState("");
  const [pricingSyncJSON, setPricingSyncJSON] = useState('{"currency":"USD"}');
  const [enabled, setEnabled] = useState(true);
  const [syncCurrency, setSyncCurrency] = useState("USD");
  const [preview, setPreview] = useState<PricingSyncPreview | null>(null);
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");

  const load = useCallback(async () => {
    const [pRes, xRes] = await Promise.all([
      apiRequest<{ data: AdminProvider[] }>("/api/v1/admin/providers"),
      apiRequest<{ data: AdminProxy[] }>("/api/v1/admin/proxies"),
    ]);
    setProviders(pRes.data ?? []);
    setProxies(xRes.data ?? []);
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  function startEdit(p: AdminProvider) {
    setEditingId(p.id);
    setName(p.name);
    setProto(p.protocol_type);
    setBaseUrl(p.base_url);
    setApiKey("");
    setEgressMode(p.egress_mode || "direct");
    setProxyId(p.proxy_id ?? "");
    setTimeoutMs(String(p.timeout_ms || 120000));
    setMaxConc(String(p.max_concurrency || 20));
    setExtraHeaders(headersToText(p.extra_headers));
    setPricingSyncJSON(p.pricing_sync_json || "{}");
    setEnabled(p.enabled);
  }

  function resetForm() {
    setEditingId(null);
    setName("");
    setProto("openai_chat");
    setBaseUrl("");
    setApiKey("");
    setEgressMode("direct");
    setProxyId("");
    setTimeoutMs("120000");
    setMaxConc("20");
    setExtraHeaders("");
    setPricingSyncJSON('{"currency":"USD"}');
    setEnabled(true);
  }

  async function handleSave(e: FormEvent) {
    e.preventDefault();
    setErrMsg("");
    setMsg("");
    let extraHeadersMap: Record<string, string>;
    try {
      extraHeadersMap = parseExtraHeaders(extraHeaders);
    } catch {
      setErrMsg(ta("extraHeadersInvalid"));
      return;
    }
    try {
      const payload = {
        name: name.trim(),
        protocol_type: proto,
        base_url: baseUrl.trim(),
        extra_headers: extraHeadersMap,
        egress_mode: egressMode,
        proxy_id: proxyId ? proxyId : null,
        timeout_ms: Number(timeoutMs || 120000),
        max_concurrency: Number(maxConc || 20),
        pricing_sync_json: pricingSyncJSON.trim() || "{}",
        enabled,
        ...(editingId ? (apiKey.trim() ? { api_key: apiKey.trim() } : {}) : { api_key: apiKey.trim() }),
      };
      const updated = ta("providerUpdatedMsg").replace("{name}", name.trim());
      const created = ta("providerCreatedMsg").replace("{name}", name.trim());
      if (editingId) {
        await apiRequest(`/api/v1/admin/providers/${editingId}`, { method: "PUT", body: payload });
        setMsg(updated);
      } else {
        await apiRequest("/api/v1/admin/providers", { method: "POST", body: payload });
        setMsg(created);
      }
      resetForm();
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("providerSaveFailed"));
    }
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

  const columns: ColumnDef<AdminProvider>[] = [
    { key: "name", header: ta("providerLabel"), cell: (r) => <span className="font-medium text-primary">{r.name}</span> },
    { key: "proto", header: ta("protocolLabel"), mono: true, cell: (r) => <Badge>{r.protocol_type}</Badge> },
    {
      key: "egress",
      header: ta("egressLabel"),
      cell: (r) => <Badge tone={r.egress_mode === "proxy_required" ? "accent" : "neutral"}>{adminEnumLabel(ta, r.egress_mode)}</Badge>,
    },
    { key: "url", header: ta("baseUrlLabel"), mono: true, cell: (r) => <span className="text-secondary">{r.base_url}</span> },
    {
      key: "health",
      header: ta("colHealth"),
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
          <Button size="sm" variant="ghost" aria-label={ta("ariaEditName").replace("{name}", r.name)} onClick={() => startEdit(r)}>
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
      <AdminPageHeader section="providers" />
      {msg ? <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[14px] text-healthy">{msg}</div> : null}
      {errMsg ? <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[14px] text-danger">{errMsg}</div> : null}

      <Panel className="p-5">
        <h2 className="text-[16px] font-semibold text-primary">
          {editingId ? ta("providerEditTitle").replace("{name}", name) : ta("providerAddTitle")}
        </h2>
        <form onSubmit={handleSave} className="mt-3 grid grid-cols-1 gap-3 md:grid-cols-4">
          <Input label={ta("nameLabel")} value={name} onChange={(e) => setName(e.target.value)} placeholder="OpenAI-Primary" required />
          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-medium text-secondary">{ta("protocolLabel")}</label>
            <select value={proto} onChange={(e) => setProto(e.target.value)} className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary">
              <option value="openai_chat">openai_chat</option>
              <option value="openai_responses">openai_responses</option>
              <option value="anthropic">anthropic</option>
              <option value="gemini">gemini</option>
            </select>
          </div>
          <Input label={ta("baseUrlLabel")} value={baseUrl} onChange={(e) => setBaseUrl(e.target.value)} placeholder="https://api.openai.com/v1" required className="tabular-mono" />
          <Input
            label={editingId ? `${ta("apiKeyLabel")} (${ta("blankKeepsHint")})` : ta("apiKeyLabel")}
            type="password"
            value={apiKey}
            onChange={(e) => setApiKey(e.target.value)}
            placeholder="sk-..."
          />
          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-medium text-secondary">{ta("egressModeLabel")}</label>
            <select value={egressMode} onChange={(e) => setEgressMode(e.target.value)} className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary">
              <option value="direct">{ta("egressDirectOption")}</option>
              <option value="proxy_required">{ta("egressProxyOption")}</option>
            </select>
          </div>
          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-medium text-secondary">{ta("boundProxyLabel")}</label>
            <select value={proxyId} onChange={(e) => setProxyId(e.target.value)} className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary">
              <option value="">{ta("noneDirectOption")}</option>
              {proxies.map((x) => (
                <option key={x.id} value={x.id}>{x.name} ({x.protocol}://{x.host}:{x.port})</option>
              ))}
            </select>
          </div>
          <Input label={ta("timeoutMsLabel")} type="number" value={timeoutMs} onChange={(e) => setTimeoutMs(e.target.value)} className="tabular-mono" />
          <Input label={ta("maxConcurrencyLabel")} type="number" value={maxConc} onChange={(e) => setMaxConc(e.target.value)} className="tabular-mono" />
          <div className="flex flex-col gap-1.5 md:col-span-2">
            <label htmlFor="provider-extra-headers" className="text-[12px] font-medium text-secondary">{ta("extraHeadersLabel")}</label>
            <textarea
              id="provider-extra-headers"
              rows={3}
              value={extraHeaders}
              onChange={(e) => setExtraHeaders(e.target.value)}
              placeholder="X-Custom-Header: value"
              className="rounded-control border border-hairline bg-panel p-2.5 text-[14px] text-primary tabular-mono"
            />
          </div>
          <div className="md:col-span-4 flex flex-col gap-1.5">
            <label className="text-[12px] font-medium text-secondary">{ta("providerPricingSyncLabel")}</label>
            <textarea
              rows={2}
              value={pricingSyncJSON}
              onChange={(e) => setPricingSyncJSON(e.target.value)}
              className="rounded-control border border-hairline bg-panel p-2.5 text-[14px] text-primary tabular-mono"
            />
          </div>
          <div className="md:col-span-4 flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-4 text-[14px] text-secondary">
              <label className="flex items-center gap-2">
                <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
                <span>{ta("enabledLabel")}</span>
              </label>
              <div className="flex items-center gap-2">
                <span>{ta("quickSyncCurrencyLabel")}</span>
                <select value={syncCurrency} onChange={(e) => setSyncCurrency(e.target.value)} className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary">
                  <option value="USD">USD</option>
                  <option value="CNY">CNY</option>
                </select>
              </div>
            </div>
            <div className="flex items-center gap-2">
              {editingId ? <Button type="button" variant="ghost" onClick={resetForm}>{ta("cancel")}</Button> : null}
              <Button type="submit" variant="primary">
                <Plus className="h-3.5 w-3.5" />
                <span>{editingId ? ta("providerUpdateBtn") : ta("providerAddBtn")}</span>
              </Button>
            </div>
          </div>
        </form>
      </Panel>

      <Panel>
        <PanelHeader title={ta("configuredProvidersTitle")} />
        <div className="overflow-x-auto p-4 md:p-5">
          <DataTable columns={columns} rows={providers} rowKey={(r) => r.id} emptyMessage={ta("providersEmpty")} framed={false} />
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
    </div>
  );
}
