import { Activity, Plus, RefreshCw, Trash2 } from "lucide-react";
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
import type { AdminProvider } from "./types";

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
  const [providers, setProviders] = useState<AdminProvider[]>([]);
  const [name, setName] = useState("");
  const [proto, setProto] = useState("openai_chat");
  const [baseUrl, setBaseUrl] = useState("");
  const [apiKey, setApiKey] = useState("");
  const [syncCurrency, setSyncCurrency] = useState("USD");
  const [preview, setPreview] = useState<PricingSyncPreview | null>(null);
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");

  const load = useCallback(async () => {
    const res = await apiRequest<{ data: AdminProvider[] }>("/api/v1/admin/providers");
    setProviders(res.data ?? []);
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  async function handleCreate(e: FormEvent) {
    e.preventDefault();
    setErrMsg("");
    setMsg("");
    try {
      await apiRequest("/api/v1/admin/providers", {
        method: "POST",
        body: {
          name: name.trim(),
          protocol_type: proto,
          base_url: baseUrl.trim(),
          api_key: apiKey.trim(),
          egress_mode: "direct",
          enabled: true,
        },
      });
      setName("");
      setBaseUrl("");
      setApiKey("");
      setMsg("Provider created.");
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to create provider");
    }
  }

  async function handleProbe(id: string) {
    setErrMsg("");
    try {
      await apiRequest(`/api/v1/admin/providers/${id}/probe`, { method: "POST" });
      setMsg("Provider probed.");
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Probe failed");
    }
  }

  async function handlePreviewSync(id: string) {
    setErrMsg("");
    setMsg("");
    try {
      const res = await apiRequest<PricingSyncPreview>(
        `/api/v1/admin/providers/${id}/pricing-sync/preview`,
        {
          method: "POST",
          body: { currency: syncCurrency },
        },
      );
      setPreview(res);
      setMsg(`Previewed ${res.routes.length} routes (${res.ready_count} ready, ${res.blocked_count} blocked).`);
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Pricing sync preview failed");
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
      setMsg(`Applied ${ready.length} synced route price(s).`);
      setPreview(null);
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Pricing sync apply failed");
    }
  }

  async function handleDelete(id: string) {
    setErrMsg("");
    try {
      await apiRequest(`/api/v1/admin/providers/${id}`, { method: "DELETE" });
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Delete failed");
    }
  }

  const columns: ColumnDef<AdminProvider>[] = [
    { key: "name", header: "Provider", cell: (r) => <span className="font-medium text-primary">{r.name}</span> },
    { key: "proto", header: "Protocol", mono: true, cell: (r) => <Badge>{r.protocol_type}</Badge> },
    { key: "url", header: "Base URL", mono: true, cell: (r) => <span className="text-[12px] text-secondary">{r.base_url}</span> },
    {
      key: "health",
      header: "Health",
      cell: (r) => (
        <StatusDot
          tone={r.health_status === "healthy" ? "healthy" : r.health_status === "circuit_open" ? "danger" : "warning"}
          label={r.health_status}
        />
      ),
    },
    {
      key: "actions",
      header: "Actions",
      align: "right",
      cell: (r) => (
        <div className="flex items-center justify-end gap-1.5">
          <Button size="sm" variant="secondary" onClick={() => void handleProbe(r.id)}>
            <Activity className="h-3.5 w-3.5" />
            <span>Probe</span>
          </Button>
          <Button size="sm" variant="secondary" onClick={() => void handlePreviewSync(r.id)}>
            <RefreshCw className="h-3.5 w-3.5" />
            <span>Sync</span>
          </Button>
          <Button size="sm" variant="ghost" onClick={() => void handleDelete(r.id)}>
            <Trash2 className="h-3.5 w-3.5 text-danger" />
          </Button>
        </div>
      ),
    },
  ];

  return (
    <div className="mx-auto max-w-[1320px] space-y-5 p-4 md:p-6">
      {msg ? (
        <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[12px] text-healthy">
          {msg}
        </div>
      ) : null}
      {errMsg ? (
        <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[12px] text-danger">
          {errMsg}
        </div>
      ) : null}

      <Panel className="p-5">
        <h2 className="text-[14px] font-medium text-primary">Add Upstream Provider</h2>
        <form onSubmit={handleCreate} className="mt-3 grid grid-cols-1 gap-3 md:grid-cols-4">
          <Input label="Name" value={name} onChange={(e) => setName(e.target.value)} placeholder="OpenAI-Primary" required />
          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-medium text-secondary">Protocol</label>
            <select
              value={proto}
              onChange={(e) => setProto(e.target.value)}
              className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary"
            >
              <option value="openai_chat">openai_chat</option>
              <option value="openai_responses">openai_responses</option>
              <option value="anthropic">anthropic</option>
              <option value="gemini">gemini</option>
            </select>
          </div>
          <Input label="Base URL" value={baseUrl} onChange={(e) => setBaseUrl(e.target.value)} placeholder="https://api.openai.com/v1" required className="tabular-mono" />
          <Input label="API Key" type="password" value={apiKey} onChange={(e) => setApiKey(e.target.value)} placeholder="sk-..." />
          <div className="md:col-span-4 flex items-center justify-between gap-2">
            <div className="flex items-center gap-2 text-[12px] text-secondary">
              <span>Pricing Sync Contract Currency:</span>
              <select
                value={syncCurrency}
                onChange={(e) => setSyncCurrency(e.target.value)}
                className="h-7 rounded-control border border-hairline bg-panel px-2 text-[12px] text-primary"
              >
                <option value="USD">USD</option>
                <option value="CNY">CNY</option>
              </select>
            </div>
            <Button type="submit" variant="primary">
              <Plus className="h-3.5 w-3.5" />
              <span>Add Provider</span>
            </Button>
          </div>
        </form>
      </Panel>

      <Panel>
        <PanelHeader title="Configured Providers" />
        <div className="p-3">
          <DataTable columns={columns} rows={providers} rowKey={(r) => r.id} emptyMessage="No providers registered yet." className="border-0" />
        </div>
      </Panel>

      {preview ? (
        <Panel className="p-5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <h3 className="text-[14px] font-medium text-primary">
                Pricing Sync Preview · {preview.provider_name}
              </h3>
              <p className="text-[12px] text-secondary">
                Ready: {preview.ready_count} · Blocked: {preview.blocked_count}
              </p>
            </div>
            <div className="flex items-center gap-2">
              <Button size="sm" variant="ghost" onClick={() => setPreview(null)}>Dismiss</Button>
              <Button size="sm" variant="primary" disabled={preview.ready_count === 0} onClick={() => void handleApplySync()}>
                Confirm & Apply ({preview.ready_count})
              </Button>
            </div>
          </div>
          <div className="mt-3 divide-y divide-hairline border-t border-hairline">
            {preview.routes.map((d) => (
              <div key={d.route_id} className="flex flex-wrap items-center justify-between gap-2 py-2 text-[12px]">
                <span className="font-medium text-primary tabular-mono">
                  {d.model_id} -&gt; {d.upstream_model}
                </span>
                <div className="flex items-center gap-2">
                  {d.reason ? <span className="text-tertiary">{d.reason}</span> : null}
                  <Badge tone={d.status === "ready" ? "healthy" : d.status === "unchanged" ? "neutral" : "warning"}>
                    {d.status}
                  </Badge>
                </div>
              </div>
            ))}
          </div>
        </Panel>
      ) : null}
    </div>
  );
}
