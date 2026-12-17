import { type FormEvent, useEffect, useRef, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { useAdminCatalogText } from "./catalogText";
import { useAdminText } from "./i18n";
import type { AdminProvider, AdminProxy } from "./types";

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

export function ProviderFormDrawer({
  open,
  editing,
  proxies,
  onClose,
  onSaved,
}: {
  open: boolean;
  editing: AdminProvider | null;
  proxies: AdminProxy[];
  onClose: () => void;
  onSaved: (result: { editing: boolean; name: string }) => Promise<void> | void;
}) {
  const ta = useAdminText();
  const tc = useAdminCatalogText();
  const busyRef = useRef(false);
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
  const [errMsg, setErrMsg] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    setErrMsg("");
    if (!open) return;
    if (editing) {
      setName(editing.name);
      setProto(editing.protocol_type);
      setBaseUrl(editing.base_url);
      setApiKey("");
      setEgressMode(editing.egress_mode || "direct");
      setProxyId(editing.proxy_id ?? "");
      setTimeoutMs(String(editing.timeout_ms || 120000));
      setMaxConc(String(editing.max_concurrency || 20));
      setExtraHeaders(headersToText(editing.extra_headers));
      setPricingSyncJSON(editing.pricing_sync_json || "{}");
      setEnabled(editing.enabled);
      return;
    }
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
  }, [open, editing]);

  async function handleSave(e: FormEvent) {
    e.preventDefault();
    if (busyRef.current) return;
    setErrMsg("");
    let extraHeadersMap: Record<string, string>;
    try {
      extraHeadersMap = parseExtraHeaders(extraHeaders);
    } catch {
      setErrMsg(ta("extraHeadersInvalid"));
      return;
    }
    busyRef.current = true;
    setBusy(true);
    const trimmedName = name.trim();
    try {
      const payload = {
        name: trimmedName,
        protocol_type: proto,
        base_url: baseUrl.trim(),
        extra_headers: extraHeadersMap,
        egress_mode: egressMode,
        proxy_id: proxyId ? proxyId : null,
        timeout_ms: Number(timeoutMs || 120000),
        max_concurrency: Number(maxConc || 20),
        pricing_sync_json: pricingSyncJSON.trim() || "{}",
        enabled,
        ...(editing ? (apiKey.trim() ? { api_key: apiKey.trim() } : {}) : { api_key: apiKey.trim() }),
      };
      if (editing) {
        await apiRequest(`/api/v1/admin/providers/${editing.id}`, { method: "PUT", body: payload });
      } else {
        await apiRequest("/api/v1/admin/providers", { method: "POST", body: payload });
      }
      await onSaved({ editing: Boolean(editing), name: trimmedName });
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("providerSaveFailed"));
    } finally {
      busyRef.current = false;
      setBusy(false);
    }
  }

  const title = editing
    ? ta("providerEditTitle").replace("{name}", editing.name)
    : ta("providerAddTitle");

  return (
    <Drawer
      open={open}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
      title={title}
      subtitle={tc("catalogProviderFormSubtitle")}
      footer={
        <>
          <Button type="button" variant="ghost" onClick={onClose} disabled={busy}>
            {ta("cancel")}
          </Button>
          <Button type="submit" form="provider-form" variant="primary" loading={busy} disabled={busy}>
            {editing ? ta("providerUpdateBtn") : ta("providerAddBtn")}
          </Button>
        </>
      }
    >
      {errMsg ? (
        <div role="alert" className="mb-3 rounded-control border border-danger-border bg-danger-subtle px-3 py-1.5 text-[12px] text-danger">
          {errMsg}
        </div>
      ) : null}
      <form id="provider-form" onSubmit={handleSave} className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Input
          id="provider-name"
          label={ta("nameLabel")}
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder={tc("catalogProviderNamePlaceholder")}
          required
        />
        <div className="flex flex-col gap-1.5">
          <label htmlFor="provider-protocol" className="text-[12px] font-medium text-secondary">{ta("protocolLabel")}</label>
          <select
            id="provider-protocol"
            value={proto}
            onChange={(e) => setProto(e.target.value)}
            className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
          >
            <option value="openai_chat">openai_chat</option>
            <option value="openai_responses">openai_responses</option>
            <option value="anthropic">anthropic</option>
            <option value="gemini">gemini</option>
          </select>
        </div>
        <Input
          id="provider-base-url"
          label={ta("baseUrlLabel")}
          value={baseUrl}
          onChange={(e) => setBaseUrl(e.target.value)}
          placeholder="https://api.openai.com/v1"
          required
          className="tabular-mono"
          containerClassName="sm:col-span-2"
        />
        <Input
          id="provider-api-key"
          label={editing ? `${ta("apiKeyLabel")} (${ta("blankKeepsHint")})` : ta("apiKeyLabel")}
          type="password"
          value={apiKey}
          onChange={(e) => setApiKey(e.target.value)}
          placeholder="sk-..."
        />
        <div className="flex flex-col gap-1.5">
          <label htmlFor="provider-egress-mode" className="text-[12px] font-medium text-secondary">{ta("egressModeLabel")}</label>
          <select
            id="provider-egress-mode"
            value={egressMode}
            onChange={(e) => setEgressMode(e.target.value)}
            className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
          >
            <option value="direct">{ta("egressDirectOption")}</option>
            <option value="proxy_required">{ta("egressProxyOption")}</option>
          </select>
        </div>
        <div className="flex flex-col gap-1.5">
          <label htmlFor="provider-bound-proxy" className="text-[12px] font-medium text-secondary">{ta("boundProxyLabel")}</label>
          <select
            id="provider-bound-proxy"
            value={proxyId}
            onChange={(e) => setProxyId(e.target.value)}
            className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
          >
            <option value="">{ta("noneDirectOption")}</option>
            {proxies.map((x) => (
              <option key={x.id} value={x.id}>{x.name} ({x.protocol}://{x.host}:{x.port})</option>
            ))}
          </select>
        </div>
        <Input
          id="provider-timeout-ms"
          label={ta("timeoutMsLabel")}
          type="number"
          value={timeoutMs}
          onChange={(e) => setTimeoutMs(e.target.value)}
          className="tabular-mono"
        />
        <Input
          id="provider-max-concurrency"
          label={ta("maxConcurrencyLabel")}
          type="number"
          value={maxConc}
          onChange={(e) => setMaxConc(e.target.value)}
          className="tabular-mono"
        />
        <div className="flex flex-col gap-1.5 sm:col-span-2">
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
        <div className="flex flex-col gap-1.5 sm:col-span-2">
          <label htmlFor="provider-pricing-sync" className="text-[12px] font-medium text-secondary">{ta("providerPricingSyncLabel")}</label>
          <textarea
            id="provider-pricing-sync"
            rows={2}
            value={pricingSyncJSON}
            onChange={(e) => setPricingSyncJSON(e.target.value)}
            className="rounded-control border border-hairline bg-panel p-2.5 text-[14px] text-primary tabular-mono"
          />
        </div>
        <label className="flex items-center gap-2 text-[14px] text-secondary sm:col-span-2">
          <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
          <span>{ta("enabledLabel")}</span>
        </label>
      </form>
    </Drawer>
  );
}
