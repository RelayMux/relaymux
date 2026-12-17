import { Plus, Trash2 } from "lucide-react";
import { useState } from "react";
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
import { useAdminText } from "./i18n";
import { ProxyFormDrawer } from "./ProxyFormDrawer";
import type { AdminProxy, ProxyTestResult } from "./types";

export function ProxiesPanel({
  proxies,
  onReload,
}: {
  proxies: AdminProxy[];
  onReload: () => Promise<void>;
}) {
  const ta = useAdminText();
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [editingProxy, setEditingProxy] = useState<AdminProxy | null>(null);
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [testingId, setTestingId] = useState<string | null>(null);
  const [testResults, setTestResults] = useState<Record<string, ProxyTestResult>>({});

  function openCreate() {
    setEditingProxy(null);
    setDrawerOpen(true);
    setErrMsg("");
    setMsg("");
  }

  function openEdit(p: AdminProxy) {
    setEditingProxy(p);
    setDrawerOpen(true);
    setErrMsg("");
    setMsg("");
  }

  function closeDrawer() {
    setDrawerOpen(false);
    setEditingProxy(null);
  }

  async function handleSaved({ editing, name }: { editing: boolean; name: string }) {
    closeDrawer();
    setMsg(ta(editing ? "proxyUpdatedMsg" : "proxyCreatedMsg").replace("{name}", name));
    await onReload();
  }

  async function handleDelete(id: string) {
    setErrMsg("");
    setMsg("");
    try {
      await apiRequest(`/api/v1/admin/proxies/${id}`, { method: "DELETE" });
      await onReload();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("proxyDeleteFailed"));
    }
  }

  async function handleTest(id: string) {
    setErrMsg("");
    setMsg("");
    setTestingId(id);
    try {
      // Server-controlled HEAD probe endpoint; never sends a user-supplied URL.
      const res = await apiRequest<ProxyTestResult>(`/api/v1/admin/proxies/${id}/test`, {
        method: "POST",
        body: {},
      });
      setTestResults((prev) => ({ ...prev, [id]: res }));
    } catch (err) {
      setTestResults((prev) => ({
        ...prev,
        [id]: {
          ok: false,
          status_code: 0,
          latency_ms: 0,
          error: err instanceof ApiError ? err.message : ta("proxyTestFailed"),
        },
      }));
    } finally {
      setTestingId(null);
    }
  }

  const cols: ColumnDef<AdminProxy>[] = [
    {
      key: "name",
      header: ta("proxyColName"),
      sortable: true,
      sortValue: (r) => r.name,
      cell: (r) => <span className="font-medium text-primary">{r.name}</span>,
    },
    {
      key: "proto",
      header: ta("protocolLabel"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.protocol,
      cell: (r) => <Badge>{r.protocol}</Badge>,
    },
    { key: "endpoint", header: ta("proxyColHostPort"), mono: true, cell: (r) => `${r.host}:${r.port}` },
    { key: "auth", header: ta("proxyColAuth"), cell: (r) => <span className="text-secondary">{r.username || (r.has_password ? ta("authSet") : ta("noneValue"))}</span> },
    { key: "status", header: ta("statusCol"), cell: (r) => <StatusDot tone={r.enabled ? "healthy" : "neutral"} label={r.enabled ? ta("enabledLabel") : ta("disabledLabel")} /> },
    {
      key: "probe",
      header: ta("proxyColConnectivity"),
      cell: (r) => {
        const res = testResults[r.id];
        if (!res) return <span className="text-[12px] text-tertiary">--</span>;
        const text = res.ok
          ? `${ta("probeOk")} · ${res.status_code} · ${res.latency_ms}ms`
          : res.error || `${ta("probeFailed")} · ${res.status_code}`;
        return (
          <span className="block max-w-[220px] truncate" title={text} data-testid={`proxy-test-result-${r.id}`}>
            <Badge tone={res.ok ? "healthy" : "danger"}>{text}</Badge>
          </span>
        );
      },
    },
    {
      key: "actions",
      header: "",
      align: "right",
      cell: (r) => (
        <div className="flex items-center justify-end gap-1">
          <Button
            size="sm"
            variant="secondary"
            data-testid={`test-proxy-${r.id}`}
            disabled={testingId === r.id}
            onClick={() => void handleTest(r.id)}
          >
            {testingId === r.id ? ta("proxyTesting") : ta("proxyTest")}
          </Button>
          <Button size="sm" variant="ghost" onClick={() => openEdit(r)}>{ta("edit")}</Button>
          <Button size="sm" variant="ghost" aria-label={ta("delete")} onClick={() => void handleDelete(r.id)}>
            <Trash2 className="h-3.5 w-3.5 text-danger" />
          </Button>
        </div>
      ),
    },
  ];

  return (
    <Panel>
      <PanelHeader
        title={ta("proxyPoolTitle")}
        action={
          <Button size="sm" variant="primary" data-testid="create-proxy" onClick={openCreate}>
            <Plus className="h-3.5 w-3.5" />
            <span>{ta("proxyAddBtn")}</span>
          </Button>
        }
      />
      <div className="space-y-4 p-4 md:p-5">
        {msg ? <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-1.5 text-[12px] text-healthy">{msg}</div> : null}
        {errMsg ? <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-1.5 text-[12px] text-danger">{errMsg}</div> : null}
        <DataTable columns={cols} rows={proxies} rowKey={(r) => r.id} emptyMessage={ta("proxiesEmpty")} framed={false} />
      </div>

      <ProxyFormDrawer
        open={drawerOpen}
        editing={editingProxy}
        onClose={closeDrawer}
        onSaved={handleSaved}
      />
    </Panel>
  );
}
