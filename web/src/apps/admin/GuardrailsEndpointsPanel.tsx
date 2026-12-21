import { Pencil, Plus, Power, Trash2 } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { Badge, Button, DataTable, Modal, Panel, PanelHeader, type ColumnDef } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { GuardrailsEndpointDrawer } from "./GuardrailsEndpointDrawer";
import { adminEnumLabel } from "./adminEnums";
import { useAdminText } from "./i18n";
import type {
  AdminGuardrailEndpoint, AdminGuardrailEndpointHealth, AdminGuardrailEndpointInput,
  AdminGuardrailStats, AdminGuardrailsSettings, AdminGuardrailsSettingsPatch, AdminProxy,
} from "./types";

function endpointInput(saved: AdminGuardrailEndpoint): AdminGuardrailEndpointInput {
  const input = { ...saved };
  delete input.has_api_key;
  return input;
}

function endpointFromLegacy(settings: AdminGuardrailsSettings, name: string): AdminGuardrailEndpoint {
  return {
    id: "",
    name,
    provider: settings.external_provider || "openai_moderation",
    url: settings.external_url ?? "",
    model: settings.external_model,
    timeout_ms: Math.max(200, settings.external_timeout_ms || 2000),
    has_api_key: settings.has_external_api_key,
    priority: 10,
    weight: 100,
    block_controversial: settings.block_controversial,
    egress_mode: "direct",
    enabled: true,
  };
}

function EndpointHealth({ health, elapsed }: { health?: AdminGuardrailEndpointHealth; elapsed: number }) {
  const ta = useAdminText();
  if (!health) return <Badge>{ta("statusUnknown")}</Badge>;
  const open = health.status === "circuit_open";
  const seconds = Math.max(0, health.retry_after_sec - elapsed);
  const label = !open ? ta("guardrailsEndpointHealthy") : seconds > 0
    ? ta("guardrailsEndpointCooldown").replace("{seconds}", String(seconds))
    : ta("guardrailsEndpointProbeReady");
  return (
    <div className="space-y-1">
      <Badge tone={open ? "danger" : "healthy"}>{label}</Badge>
      {health.last_error ? <p className="max-w-56 break-words text-[12px] text-arco-text-2">{health.last_error}</p> : null}
    </div>
  );
}

export function GuardrailsEndpointsPanel({
  settings, stats, saving, onSave,
}: {
  settings: AdminGuardrailsSettings;
  stats: { data: AdminGuardrailStats; receivedAt: number } | null;
  saving: boolean;
  onSave: (patch: AdminGuardrailsSettingsPatch) => Promise<void>;
}) {
  const ta = useAdminText();
  const [proxies, setProxies] = useState<AdminProxy[]>([]);
  const [proxyLoadFailed, setProxyLoadFailed] = useState(false);
  const [drawer, setDrawer] = useState<{ initial: AdminGuardrailEndpoint | null; importing: boolean } | null>(null);
  const [pendingDelete, setPendingDelete] = useState<AdminGuardrailEndpoint | null>(null);
  const [error, setError] = useState("");
  const [now, setNow] = useState(() => Date.now());
  const endpoints = settings.external_endpoints ?? [];
  const hasLegacy = endpoints.length === 0 && Boolean(settings.external_url);
  const health = new Map(stats?.data.endpoints?.map((item) => [item.id, item]));
  const ticking = stats?.data.endpoints?.some((item) => item.status === "circuit_open" && item.retry_after_sec > 0);
  const elapsed = stats ? Math.max(0, Math.floor((now - stats.receivedAt) / 1000)) : 0;

  const loadProxies = useCallback(async () => {
    try {
      const response = await apiRequest<{ data: AdminProxy[] }>("/api/v1/admin/proxies");
      setProxies(response.data ?? []);
      setProxyLoadFailed(false);
    } catch {
      setProxyLoadFailed(true);
    }
  }, []);

  useEffect(() => { void loadProxies(); }, [loadProxies]);

  useEffect(() => {
    if (!ticking) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [ticking]);

  function openDrawer(initial: AdminGuardrailEndpoint | null, importing = false) {
    setError("");
    setDrawer({ initial, importing });
    if (proxyLoadFailed) void loadProxies();
  }

  async function updatePool(external_endpoints: AdminGuardrailEndpointInput[], importing = false) {
    await onSave({
      external_endpoints,
      ...(importing ? { external_url: "", external_api_key: "" } : {}),
    });
  }

  async function saveDrawer(endpoint: AdminGuardrailEndpointInput) {
    if (drawer?.importing) {
      await updatePool([endpoint], true);
      return;
    }
    const next = endpoint.id
      ? endpoints.map((item) => item.id === endpoint.id ? endpoint : endpointInput(item))
      : [...endpoints.map(endpointInput), endpoint];
    await updatePool(next);
  }

  async function handlePoolAction(action: () => Promise<void>) {
    setError("");
    try {
      await action();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : ta("guardrailsSaveFailed"));
    }
  }

  function importLegacy() {
    const legacy = endpointFromLegacy(settings, ta("guardrailsLegacyEndpointName"));
    if (legacy.has_api_key || (legacy.provider === "openai_chat_guard" && !legacy.model)) {
      openDrawer(legacy, true);
      return;
    }
    void handlePoolAction(() => updatePool([endpointInput(legacy)], true));
  }

  const columns: ColumnDef<AdminGuardrailEndpoint>[] = [
    {
      key: "name", header: ta("nameLabel"),
      cell: (ep) => (
        <div className="space-y-1">
          <div className="font-medium text-arco-text-1">{ep.name}</div>
          <div className="text-[12px] text-arco-text-2">{adminEnumLabel(ta, ep.provider)}</div>
        </div>
      ),
    },
    { key: "priority", header: ta("guardrailsPriority"), sortable: true, sortValue: (ep) => ep.priority, cell: (ep) => ep.priority },
    { key: "weight", header: ta("guardrailsWeight"), sortable: true, sortValue: (ep) => ep.weight, cell: (ep) => ep.weight },
    {
      key: "url", header: ta("guardrailsExtUrlLabel"), mono: true,
      cell: (ep) => (
        <div className="max-w-64 space-y-1">
          <div className="break-all">{ep.url}</div>
          {ep.model ? <div className="break-all text-[12px] text-arco-text-2">{ep.model}</div> : null}
        </div>
      ),
    },
    {
      key: "egress", header: ta("egressModeLabel"),
      cell: (ep) => {
        const mode = ep.egress_mode ?? "direct";
        const proxy = proxies.find((item) => item.id === ep.proxy_id);
        return (
          <div className="space-y-1">
            <Badge>{adminEnumLabel(ta, mode)}</Badge>
            {mode === "proxy_required" ? (
              <div className="text-[12px] text-arco-text-2">
                {proxy ? proxy.name : ta("guardrailsEndpointProxyMissing")}
                {proxy?.enabled === false ? ` (${ta("disabledLabel")})` : null}
              </div>
            ) : null}
          </div>
        );
      },
    },
    {
      key: "enabled", header: ta("statusCol"),
      cell: (ep) => <Badge tone={ep.enabled ? "accent" : "neutral"}>{ta(ep.enabled ? "enabledLabel" : "disabledLabel")}</Badge>,
    },
    {
      key: "health", header: ta("guardrailsEndpointHealth"),
      cell: (ep) => <EndpointHealth health={health.get(ep.id)} elapsed={elapsed} />,
    },
    {
      key: "actions", header: ta("actionsCol"), align: "right", hideable: false,
      cell: (ep) => (
        <div className="flex items-center justify-end gap-1">
          <Button size="sm" variant="ghost" disabled={saving} aria-label={`${ta("edit")} ${ep.name}`}
            onClick={() => openDrawer(ep)}>
            <Pencil className="h-3.5 w-3.5" />
          </Button>
          <Button size="sm" variant="ghost" disabled={saving}
            aria-label={`${ta(ep.enabled ? "guardrailsEndpointDisabled" : "guardrailsEndpointEnabled")} ${ep.name}`}
            onClick={() => void handlePoolAction(() => updatePool(endpoints.map((item) => ({
              ...endpointInput(item),
              enabled: item.id === ep.id ? !item.enabled : item.enabled,
            }))))}>
            <Power className="h-3.5 w-3.5" />
          </Button>
          <Button size="sm" variant="ghost" disabled={saving} aria-label={ta("ariaDeleteName").replace("{name}", ep.name)}
            onClick={() => { setError(""); setPendingDelete(ep); }}>
            <Trash2 className="h-3.5 w-3.5 text-arco-danger-6" />
          </Button>
        </div>
      ),
    },
  ];

  return (
    <Panel>
      <PanelHeader
        title={ta("guardrailsEndpointsTitle")}
        action={<Button size="sm" variant="primary" disabled={saving || endpoints.length >= 16}
          data-testid="create-guardrails-endpoint" onClick={() => openDrawer(null)}>
          <Plus className="h-3.5 w-3.5" />
          {ta("guardrailsAddEndpoint")}
        </Button>}
      />
      <div className="space-y-3 p-4 md:p-5">
        {error && !pendingDelete ? <p role="alert" className="text-[13px] text-arco-danger-6">{error}</p> : null}
        {hasLegacy ? (
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="space-y-1">
              <p className="text-[13px] text-arco-text-2">{ta("guardrailsLegacyEndpointHint")}</p>
              <p className="break-all tabular-mono text-[13px]">{settings.external_url}</p>
              <EndpointHealth health={health.get("legacy-default")} elapsed={elapsed} />
            </div>
            <Button type="button" variant="secondary" disabled={saving} onClick={importLegacy}>{ta("guardrailsImportEndpoint")}</Button>
          </div>
        ) : (
          <DataTable columns={columns} rows={[...endpoints].sort((a, b) => a.priority - b.priority)} rowKey={(ep) => ep.id}
            emptyMessage={ta("guardrailsEndpointsEmpty")} framed={false} />
        )}
      </div>
      {drawer ? (
        <GuardrailsEndpointDrawer
          initial={drawer.initial} importing={drawer.importing} proxies={proxies} proxyLoadFailed={proxyLoadFailed}
          saving={saving} onClose={() => setDrawer(null)} onSave={saveDrawer}
        />
      ) : null}
      {pendingDelete ? (
        <Modal open onOpenChange={(open) => { if (!open && !saving) setPendingDelete(null); }}
          title={ta("guardrailsEndpointDeleteConfirm").replace("{name}", pendingDelete.name)}
          footer={<>
            <Button variant="ghost" disabled={saving} onClick={() => setPendingDelete(null)}>{ta("cancel")}</Button>
            <Button variant="danger" loading={saving} onClick={() => void handlePoolAction(async () => {
              await updatePool(endpoints.filter((ep) => ep.id !== pendingDelete.id).map(endpointInput));
              setPendingDelete(null);
            })}>{ta("delete")}</Button>
          </>}>
          {endpoints.length === 1 && settings.external_url ? (
            <p className="text-[13px] text-arco-text-2">{ta("guardrailsEndpointDeleteLegacyFallback")}</p>
          ) : null}
          {error ? <p role="alert" className="text-[13px] text-arco-danger-6">{error}</p> : null}
        </Modal>
      ) : null}
    </Panel>
  );
}
