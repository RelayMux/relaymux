import { Plus, Trash2 } from "lucide-react";
import { type FormEvent, useState } from "react";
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
import { useAdminText } from "./i18n";
import type { AdminProxy, ProxyTestResult } from "./types";

export function ProxiesPanel({
  proxies,
  onReload,
}: {
  proxies: AdminProxy[];
  onReload: () => Promise<void>;
}) {
  const [editingId, setEditingId] = useState<string | null>(null);
  const [name, setName] = useState("");
  const [protocol, setProtocol] = useState("socks5h");
  const [host, setHost] = useState("");
  const [port, setPort] = useState("1080");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [enabled, setEnabled] = useState(true);
  const ta = useAdminText();
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [testingId, setTestingId] = useState<string | null>(null);
  const [testResults, setTestResults] = useState<Record<string, ProxyTestResult>>({});

  function startEdit(p: AdminProxy) {
    setEditingId(p.id);
    setName(p.name);
    setProtocol(p.protocol);
    setHost(p.host);
    setPort(String(p.port));
    setUsername(p.username);
    setPassword("");
    setEnabled(p.enabled);
  }

  function resetForm() {
    setEditingId(null);
    setName("");
    setProtocol("socks5h");
    setHost("");
    setPort("1080");
    setUsername("");
    setPassword("");
    setEnabled(true);
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setErrMsg("");
    setMsg("");
    try {
      if (editingId) {
        await apiRequest(`/api/v1/admin/proxies/${editingId}`, {
          method: "PUT",
          body: {
            name: name.trim(),
            protocol,
            host: host.trim(),
            port: Number(port),
            username: username.trim(),
            ...(password ? { password } : {}),
            enabled,
          },
        });
        setMsg(ta("proxyUpdatedMsg").replace("{name}", name.trim()));
      } else {
        await apiRequest("/api/v1/admin/proxies", {
          method: "POST",
          body: {
            name: name.trim(),
            protocol,
            host: host.trim(),
            port: Number(port),
            username: username.trim(),
            password,
            enabled,
          },
        });
        setMsg(ta("proxyCreatedMsg").replace("{name}", name.trim()));
      }
      resetForm();
      await onReload();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("proxySaveFailed"));
    }
  }

  async function handleDelete(id: string) {
    setErrMsg("");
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
    { key: "name", header: ta("proxyColName"), cell: (r) => <span className="font-medium text-primary">{r.name}</span> },
    { key: "proto", header: ta("protocolLabel"), mono: true, cell: (r) => <Badge>{r.protocol}</Badge> },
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
          <Button size="sm" variant="ghost" onClick={() => startEdit(r)}>{ta("edit")}</Button>
          <Button size="sm" variant="ghost" aria-label={ta("delete")} onClick={() => void handleDelete(r.id)}>
            <Trash2 className="h-3.5 w-3.5 text-danger" />
          </Button>
        </div>
      ),
    },
  ];

  return (
    <Panel>
      <PanelHeader title={ta("proxyPoolTitle")} />
      <div className="space-y-6 p-5">
        {msg ? <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-1.5 text-[12px] text-healthy">{msg}</div> : null}
        {errMsg ? <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-1.5 text-[12px] text-danger">{errMsg}</div> : null}

        <form onSubmit={handleSubmit} className="grid grid-cols-1 gap-3 md:grid-cols-6">
          <Input label={ta("nameLabel")} value={name} onChange={(e) => setName(e.target.value)} placeholder="jp-socks5" required />
          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-medium text-secondary">{ta("protocolLabel")}</label>
            <select value={protocol} onChange={(e) => setProtocol(e.target.value)} className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary">
              <option value="socks5h">socks5h</option>
              <option value="http">http</option>
              <option value="https">https</option>
            </select>
          </div>
          <Input label={ta("hostLabel")} value={host} onChange={(e) => setHost(e.target.value)} placeholder="proxy.internal" required className="tabular-mono" />
          <Input label={ta("portLabel")} type="number" min="1" max="65535" value={port} onChange={(e) => setPort(e.target.value)} required className="tabular-mono" />
          <Input label={ta("usernameLabel")} value={username} onChange={(e) => setUsername(e.target.value)} placeholder={ta("optional")} />
          <Input
            label={editingId ? `${ta("passwordLabel")} (${ta("blankKeepsHint")})` : ta("passwordLabel")}
            type="password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            placeholder={ta("optional")}
          />
          <div className="md:col-span-6 flex items-center justify-between gap-2">
            <label className="flex items-center gap-2 text-[14px] text-secondary">
              <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
              <span>{ta("proxyEnabledFailClosed")}</span>
            </label>
            <div className="flex items-center gap-2">
              {editingId ? <Button type="button" size="sm" variant="ghost" onClick={resetForm}>{ta("cancel")}</Button> : null}
              <Button type="submit" size="sm" variant="primary" data-testid="save-proxy-btn">
                <Plus className="h-3.5 w-3.5" />
                <span>{editingId ? ta("proxyUpdateBtn") : ta("proxyAddBtn")}</span>
              </Button>
            </div>
          </div>
        </form>

        <DataTable columns={cols} rows={proxies} rowKey={(r) => r.id} emptyMessage={ta("proxiesEmpty")} framed={false} />
      </div>
    </Panel>
  );
}
