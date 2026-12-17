import { type FormEvent, useEffect, useRef, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { useAdminCatalogText } from "./catalogText";
import { useAdminText } from "./i18n";
import type { AdminProxy } from "./types";

export function ProxyFormDrawer({
  open,
  editing,
  onClose,
  onSaved,
}: {
  open: boolean;
  editing: AdminProxy | null;
  onClose: () => void;
  onSaved: (result: { editing: boolean; name: string }) => Promise<void> | void;
}) {
  const ta = useAdminText();
  const tc = useAdminCatalogText();
  const busyRef = useRef(false);
  const [name, setName] = useState("");
  const [protocol, setProtocol] = useState("socks5h");
  const [host, setHost] = useState("");
  const [port, setPort] = useState("1080");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [enabled, setEnabled] = useState(true);
  const [errMsg, setErrMsg] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    setErrMsg("");
    if (!open) return;
    if (editing) {
      setName(editing.name);
      setProtocol(editing.protocol);
      setHost(editing.host);
      setPort(String(editing.port));
      setUsername(editing.username);
      setPassword("");
      setEnabled(editing.enabled);
      return;
    }
    setName("");
    setProtocol("socks5h");
    setHost("");
    setPort("1080");
    setUsername("");
    setPassword("");
    setEnabled(true);
  }, [open, editing]);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (busyRef.current) return;
    setErrMsg("");
    busyRef.current = true;
    setBusy(true);
    const trimmedName = name.trim();
    try {
      if (editing) {
        await apiRequest(`/api/v1/admin/proxies/${editing.id}`, {
          method: "PUT",
          body: {
            name: trimmedName,
            protocol,
            host: host.trim(),
            port: Number(port),
            username: username.trim(),
            ...(password ? { password } : {}),
            enabled,
          },
        });
      } else {
        await apiRequest("/api/v1/admin/proxies", {
          method: "POST",
          body: {
            name: trimmedName,
            protocol,
            host: host.trim(),
            port: Number(port),
            username: username.trim(),
            password,
            enabled,
          },
        });
      }
      await onSaved({ editing: Boolean(editing), name: trimmedName });
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("proxySaveFailed"));
    } finally {
      busyRef.current = false;
      setBusy(false);
    }
  }

  const title = editing
    ? tc("catalogProxyEditTitle").replace("{name}", editing.name)
    : tc("catalogProxyAddTitle");

  return (
    <Drawer
      open={open}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
      title={title}
      footer={
        <>
          <Button type="button" variant="ghost" onClick={onClose} disabled={busy}>
            {ta("cancel")}
          </Button>
          <Button
            type="submit"
            form="proxy-form"
            variant="primary"
            data-testid="save-proxy-btn"
            loading={busy}
            disabled={busy}
          >
            {editing ? ta("proxyUpdateBtn") : ta("proxyAddBtn")}
          </Button>
        </>
      }
    >
      {errMsg ? (
        <div role="alert" className="mb-3 rounded-control border border-danger-border bg-danger-subtle px-3 py-1.5 text-[12px] text-danger">
          {errMsg}
        </div>
      ) : null}
      <form id="proxy-form" onSubmit={handleSubmit} className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Input
          id="proxy-name"
          label={ta("nameLabel")}
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder="jp-socks5"
          required
        />
        <div className="flex flex-col gap-1.5">
          <label htmlFor="proxy-protocol" className="text-[12px] font-medium text-secondary">{ta("protocolLabel")}</label>
          <select
            id="proxy-protocol"
            value={protocol}
            onChange={(e) => setProtocol(e.target.value)}
            className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
          >
            <option value="socks5h">socks5h</option>
            <option value="http">http</option>
            <option value="https">https</option>
          </select>
        </div>
        <Input
          id="proxy-host"
          label={ta("hostLabel")}
          value={host}
          onChange={(e) => setHost(e.target.value)}
          placeholder="proxy.internal"
          required
          className="tabular-mono"
        />
        <Input
          id="proxy-port"
          label={ta("portLabel")}
          type="number"
          min="1"
          max="65535"
          value={port}
          onChange={(e) => setPort(e.target.value)}
          required
          className="tabular-mono"
        />
        <Input
          id="proxy-username"
          label={ta("usernameLabel")}
          value={username}
          onChange={(e) => setUsername(e.target.value)}
          placeholder={ta("optional")}
        />
        <Input
          id="proxy-password"
          label={editing ? `${ta("passwordLabel")} (${ta("blankKeepsHint")})` : ta("passwordLabel")}
          type="password"
          value={password}
          onChange={(e) => setPassword(e.target.value)}
          placeholder={ta("optional")}
        />
        <label className="flex items-center gap-2 text-[14px] text-secondary sm:col-span-2">
          <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
          <span>{ta("proxyEnabledFailClosed")}</span>
        </label>
      </form>
    </Drawer>
  );
}
