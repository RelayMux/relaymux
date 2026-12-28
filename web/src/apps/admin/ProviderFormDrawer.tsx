import { type FormEvent, useEffect, useRef, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { Checkbox, Select, SelectOption, TextArea } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { useAdminCatalogText } from "./catalogText";
import { connectionOptionLabel, isManagedComputeHost } from "./computeOwnership";
import { useAdminText } from "./i18n";
import { ProviderProfileFields } from "./ProviderProfileFields";
import { ProviderShapingFields, type ProviderShapingState } from "./ProviderShapingFields";
import { ReferenceContractDraft } from "./ReferenceContractDraft";
import { PROVIDER_PRESETS, readJsonObject, resolvePresetProtocol } from "./providerProfiles";
import type { AdminProvider, AdminProxy, ProviderOutboundProfile } from "./types";
import type { ComputeConnection } from "./types-compute";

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
  const protocolTouched = useRef(false);
  const [name, setName] = useState("");
  const [proto, setProto] = useState("openai_chat");
  const [baseUrl, setBaseUrl] = useState("");
  const [apiKey, setApiKey] = useState("");
  const [presetId, setPresetId] = useState("custom");
  const [profile, setProfile] = useState<ProviderOutboundProfile>({});
  const [operationPaths, setOperationPaths] = useState("");
  const [authConfig, setAuthConfig] = useState("");
  const [egressMode, setEgressMode] = useState("direct");
  const [proxyId, setProxyId] = useState("");
  const [connections, setConnections] = useState<ComputeConnection[]>([]);
  const [connectionId, setConnectionId] = useState("");
  const [timeoutMs, setTimeoutMs] = useState("120000");
  const [maxConc, setMaxConc] = useState("20");
  const [shaping, setShaping] = useState<ProviderShapingState>({
    rpmLimit: "0",
    tpmLimit: "0",
    maxQueueWaitMs: "0",
    maxQueueDepth: "0",
  });
  const [extraHeaders, setExtraHeaders] = useState("");
  const [pricingSyncJSON, setPricingSyncJSON] = useState('{"currency":"USD"}');
  const [enabled, setEnabled] = useState(true);
  const [errMsg, setErrMsg] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    setErrMsg("");
    setApiKey("");
    setAuthConfig("");
    if (!open) return;
    protocolTouched.current = false;
    setPresetId("custom");
    setProfile(editing?.outbound_profile ?? {});
    const paths = editing?.outbound_profile?.operation_paths;
    setOperationPaths(paths && Object.keys(paths).length > 0 ? JSON.stringify(paths, null, 2) : "");
    if (editing) {
      setName(editing.name);
      setProto(editing.protocol_type);
      setBaseUrl(editing.base_url);
      setEgressMode(editing.egress_mode || "direct");
      setProxyId(editing.proxy_id ?? "");
      setTimeoutMs(String(editing.timeout_ms || 120000));
      setMaxConc(String(editing.max_concurrency || 20));
      setShaping({
        rpmLimit: String(editing.rpm_limit ?? 0),
        tpmLimit: String(editing.tpm_limit ?? 0),
        maxQueueWaitMs: String(editing.max_queue_wait_ms ?? 0),
        maxQueueDepth: String(editing.max_queue_depth ?? 0),
      });
      setExtraHeaders(headersToText(editing.extra_headers));
      setPricingSyncJSON(editing.pricing_sync_json || "{}");
      setEnabled(editing.enabled);
      return;
    }
    setName("");
    setProto("openai_chat");
    setBaseUrl("");
    setEgressMode("direct");
    setProxyId("");
    setTimeoutMs("120000");
    setMaxConc("20");
    setShaping({ rpmLimit: "0", tpmLimit: "0", maxQueueWaitMs: "0", maxQueueDepth: "0" });
    setExtraHeaders("");
    setPricingSyncJSON('{"currency":"USD"}');
    setEnabled(true);
  }, [open, editing]);

  useEffect(() => {
    if (!open) return;
    setConnectionId(editing?.compute_connection_id ?? "");
    let live = true;
    apiRequest<{ data: ComputeConnection[] }>("/api/v1/admin/compute/connections")
      .then((res) => { if (live) setConnections(res.data ?? []); })
      .catch(() => { if (live) setConnections([]); });
    return () => { live = false; };
  }, [open, editing]);

  const boundConn = connections.find((c) => c.id === connectionId);
  const locked = Boolean(connectionId);
  const effectiveEgress = boundConn ? boundConn.egress_mode || "direct" : egressMode;
  const effectiveProxy = boundConn ? boundConn.proxy_id ?? "" : proxyId;
  const connectionChanged = connectionId !== (editing?.compute_connection_id ?? "");

  function choosePreset(id: string) {
    const previousPreset = PROVIDER_PRESETS.find((item) => item.id === presetId);
    setPresetId(id);
    const preset = PROVIDER_PRESETS.find((item) => item.id === id);
    if (!preset) return;
    setProfile(preset.profile);
    setOperationPaths("");
    setAuthConfig("");
    const protectCurrent = Boolean(editing) || protocolTouched.current;
    setProto(resolvePresetProtocol(preset, proto, { editing: Boolean(editing), protocolTouched: protocolTouched.current }));
    if (!preset.allowedProtocols && protectCurrent) return;
    if (!baseUrl.trim() || previousPreset?.baseUrl === baseUrl) setBaseUrl(preset.baseUrl ?? "");
  }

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
    let paths: Record<string, string> | undefined;
    let credentials: Record<string, unknown> | undefined;
    try {
      if ((!profile.cloud_provider || profile.cloud_provider === "azure") && operationPaths.trim()) {
        const parsed = readJsonObject(operationPaths);
        if (Object.values(parsed).some((value) => typeof value !== "string" || !value.trim())) {
          throw new Error("invalid_paths");
        }
        paths = parsed as Record<string, string>;
      }
    } catch {
      setErrMsg(tc("catalogOperationPathsInvalid"));
      return;
    }
    try {
      if (profile.cloud_provider && authConfig.trim()) {
        credentials = readJsonObject(authConfig);
        if (Object.keys(credentials).length === 0) throw new Error("empty_credentials");
      }
    } catch {
      setErrMsg(tc("catalogAuthConfigInvalid"));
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
        egress_mode: effectiveEgress,
        proxy_id: effectiveProxy ? effectiveProxy : null,
        ...(connectionChanged ? { compute_connection_id: connectionId } : {}),
        timeout_ms: Number(timeoutMs || 120000),
        max_concurrency: Number(maxConc || 20),
        rpm_limit: Number(shaping.rpmLimit || 0),
        tpm_limit: Number(shaping.tpmLimit || 0),
        max_queue_wait_ms: Number(shaping.maxQueueWaitMs || 0),
        max_queue_depth: Number(shaping.maxQueueDepth || 0),
        pricing_sync_json: pricingSyncJSON.trim() || "{}",
        enabled,
        outbound_profile: {
          ...profile,
          version_prefix: profile.version_prefix?.trim() || undefined,
          operation_paths: paths,
          session_id_header: profile.session_id_mode && profile.session_id_mode !== "off"
            ? profile.session_id_header?.trim()
            : undefined,
        },
        ...(credentials ? { auth_config: credentials } : {}),
        ...(!profile.cloud_provider && (!editing || apiKey.trim()) ? { api_key: apiKey.trim() } : {}),
      };
      if (editing) {
        await apiRequest(`/api/v1/admin/providers/${editing.id}`, { method: "PUT", body: payload });
      } else {
        await apiRequest("/api/v1/admin/providers", { method: "POST", body: payload });
      }
      setAuthConfig("");
      setApiKey("");
      await onSaved({ editing: Boolean(editing), name: trimmedName });
    } catch (err) {
      setErrMsg(!credentials && err instanceof ApiError ? err.message : ta("providerSaveFailed"));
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
        <div role="alert" className="mb-3 rounded-md bg-negative-bg px-3 py-1.5 text-[12px] text-negative-fg">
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
        <Select
          id="provider-protocol"
          label={ta("protocolLabel")}
          value={proto}
          onChange={(value) => {
            protocolTouched.current = true;
            setProto(value);
          }}
        >
          <SelectOption value="openai_chat">openai_chat</SelectOption>
          <SelectOption value="openai_responses">openai_responses</SelectOption>
          <SelectOption value="anthropic">anthropic</SelectOption>
          <SelectOption value="gemini">gemini</SelectOption>
        </Select>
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
        <div className="space-y-1 sm:col-span-2">
          <Select id="provider-compute-connection" data-testid="provider-compute-connection"
            label={ta("m16ComputeConnectionOptional")} value={connectionId} onChange={setConnectionId}>
            <SelectOption value="">{ta("m16NotBound")}</SelectOption>
            {connections.map((c) => (
              <SelectOption key={c.id} value={c.id}>{connectionOptionLabel(c, ta("m16Direct"))}</SelectOption>
            ))}
            {connectionId && !boundConn ? (
              <SelectOption value={connectionId}>{editing?.compute_connection_name || connectionId}</SelectOption>
            ) : null}
          </Select>
          {locked ? <p className="text-[12px] text-fg-2">{ta("m16ConnectionLocked")}</p> : null}
          {!locked && isManagedComputeHost(baseUrl) ? (
            <p className="text-[12px] text-warning-fg" data-testid="provider-modal-host-hint">{ta("m16ModalHostHint")}</p>
          ) : null}
        </div>
        {!profile.cloud_provider ? (
          <Input
            id="provider-api-key"
            label={editing ? `${ta("apiKeyLabel")} (${ta("blankKeepsHint")})` : ta("apiKeyLabel")}
            type="password"
            value={apiKey}
            onChange={(e) => setApiKey(e.target.value)}
            placeholder="sk-..."
          />
        ) : null}
        <ProviderProfileFields
          presetId={presetId}
          profile={profile}
          operationPaths={operationPaths}
          authConfig={authConfig}
          hasAuthConfig={Boolean(editing?.has_auth_config)}
          onPreset={choosePreset}
          onProfile={(next) => {
            if (next.auth_mode !== profile.auth_mode) setAuthConfig("");
            setProfile(next);
          }}
          onOperationPaths={setOperationPaths}
          onAuthConfig={setAuthConfig}
        />
        <Select id="provider-egress-mode" label={ta("egressModeLabel")} value={effectiveEgress} onChange={setEgressMode} disabled={locked}>
          <SelectOption value="direct">{ta("egressDirectOption")}</SelectOption>
          <SelectOption value="proxy_required">{ta("egressProxyOption")}</SelectOption>
        </Select>
        <div className="sm:col-span-2">
          <Select
            id="provider-bound-proxy"
            label={ta("boundProxyLabel")}
            value={effectiveProxy}
            onChange={setProxyId}
            disabled={locked}
          >
            <SelectOption value="">{ta("noneDirectOption")}</SelectOption>
            {proxies.map((x) => (
              <SelectOption key={x.id} value={x.id}>
                {x.name} ({x.protocol}://{x.host}:{x.port})
              </SelectOption>
            ))}
          </Select>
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
        <ProviderShapingFields value={shaping} onChange={setShaping} />
        <div className="sm:col-span-2">
          <TextArea
            id="provider-extra-headers"
            label={ta("extraHeadersLabel")}
            rows={3}
            value={extraHeaders}
            onChange={(e) => setExtraHeaders(e.target.value)}
            placeholder="X-Custom-Header: value"
            className="tabular-mono"
          />
        </div>
        <div className="sm:col-span-2">
          <TextArea
            id="provider-pricing-sync"
            label={ta("providerPricingSyncLabel")}
            rows={2}
            value={pricingSyncJSON}
            onChange={(e) => setPricingSyncJSON(e.target.value)}
            className="tabular-mono"
          />
        </div>
        <div className="sm:col-span-2">
          <Checkbox checked={enabled} onChange={(e) => setEnabled(e.target.checked)}>
            {ta("enabledLabel")}
          </Checkbox>
        </div>
      </form>
      {open && editing ? <ReferenceContractDraft key={editing.id} providerID={editing.id} /> : null}
    </Drawer>
  );
}
