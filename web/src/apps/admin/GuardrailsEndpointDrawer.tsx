import { type FormEvent, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { Checkbox, Select, SelectOption } from "@/components/ui/form-controls";
import { ApiError } from "@/lib/api";
import { adminEnumLabel } from "./adminEnums";
import { useAdminText } from "./i18n";
import type { AdminGuardrailEndpoint, AdminGuardrailEndpointInput, AdminProxy } from "./types";

export function GuardrailsEndpointDrawer({
  initial, importing, proxies, proxyLoadFailed, saving, onClose, onSave,
}: {
  initial: AdminGuardrailEndpoint | null;
  importing: boolean;
  proxies: AdminProxy[];
  proxyLoadFailed: boolean;
  saving: boolean;
  onClose: () => void;
  onSave: (endpoint: AdminGuardrailEndpointInput) => Promise<void>;
}) {
  const ta = useAdminText();
  const [name, setName] = useState(initial?.name ?? "");
  const [provider, setProvider] = useState(initial?.provider ?? "openai_moderation");
  const [url, setURL] = useState(initial?.url ?? "");
  const [model, setModel] = useState(initial?.model ?? "");
  const [apiKey, setAPIKey] = useState("");
  const [clearKey, setClearKey] = useState(false);
  const [timeout, setTimeoutValue] = useState(String(initial?.timeout_ms ?? 2000));
  const [egressMode, setEgressMode] = useState(initial?.egress_mode ?? "direct");
  const [proxyID, setProxyID] = useState(initial?.proxy_id ?? "");
  const [priority, setPriority] = useState(String(initial?.priority ?? 10));
  const [weight, setWeight] = useState(String(initial?.weight ?? 100));
  const [blockControversial, setBlockControversial] = useState(initial?.block_controversial ?? false);
  const [enabled, setEnabled] = useState(initial?.enabled ?? true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const chatGuard = provider === "openai_chat_guard";
  const usesProxy = egressMode === "proxy_required";
  const needsLegacyKey = importing && Boolean(initial?.has_api_key);
  const keepableKey = !importing && Boolean(initial?.has_api_key);
  const currentProxy = proxies.find((proxy) => proxy.id === proxyID);
  const availableProxies = proxies.filter((proxy) => proxy.enabled || proxy.id === proxyID);

  async function saveEndpoint(event: FormEvent) {
    event.preventDefault();
    if (busy || saving) return;
    setError("");
    if (usesProxy && !proxyID) {
      setError(ta("guardrailsEndpointProxyRequired"));
      return;
    }
    if (needsLegacyKey && !apiKey.trim()) {
      setError(ta("guardrailsImportEndpointKey"));
      return;
    }
    setBusy(true);
    try {
      await onSave({
        id: initial?.id ?? "",
        name: name.trim(),
        provider,
        url: url.trim(),
        model: model.trim(),
        timeout_ms: Number(timeout),
        egress_mode: egressMode,
        proxy_id: usesProxy ? proxyID : undefined,
        priority: Number(priority),
        weight: Number(weight),
        block_controversial: chatGuard && blockControversial,
        enabled,
        ...(clearKey ? { clear_api_key: true } : apiKey.trim() ? { api_key: apiKey.trim() } : {}),
      });
      onClose();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : ta("guardrailsSaveFailed"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Drawer
      open
      onOpenChange={(open) => { if (!open && !saving && !busy) onClose(); }}
      title={ta(importing ? "guardrailsImportEndpoint" : initial ? "guardrailsEditEndpoint" : "guardrailsAddEndpoint")}
      footer={<>
        <Button variant="ghost" disabled={busy || saving} onClick={onClose}>{ta("cancel")}</Button>
        <Button type="submit" form="guardrails-endpoint-form" variant="primary" loading={busy} disabled={saving}
          data-testid="save-guardrails-endpoint">
          {ta("save")}
        </Button>
      </>}
    >
      {error ? <p role="alert" className="mb-3 text-[13px] text-negative-fg">{error}</p> : null}
      <form id="guardrails-endpoint-form" onSubmit={saveEndpoint} className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Input id="guardrails-endpoint-name" label={ta("nameLabel")} value={name} required onChange={(event) => setName(event.target.value)} />
        <Select id="guardrails-endpoint-provider" label={ta("guardrailsExternalProvider")} value={provider} onChange={setProvider}>
          {["openai_moderation", "openai_chat_guard", "custom_classifier"].map((backend) => (
            <SelectOption key={backend} value={backend}>{adminEnumLabel(ta, backend)}</SelectOption>
          ))}
        </Select>
        <p id="guardrails-provider-hint" className="rounded-md border border-border bg-surface px-3 py-2 text-[12px] leading-[1.6] text-fg-2 sm:col-span-2">
          {ta(
            provider === "openai_chat_guard"
              ? "guardrailsProviderHintChatGuard"
              : provider === "custom_classifier"
                ? "guardrailsProviderHintClassifier"
                : "guardrailsProviderHintModeration",
          )}
        </p>
        <Input id="guardrails-endpoint-url" label={ta("guardrailsExtUrlLabel")} type="url" required value={url}
          aria-describedby="guardrails-provider-hint"
          placeholder={
            provider === "openai_moderation"
              ? "https://api.openai.com/v1/moderations"
              : provider === "openai_chat_guard"
                ? "https://guard.example.net/v1/chat/completions"
                : "https://guard.example.net/classify"
          }
          onChange={(event) => setURL(event.target.value)} containerClassName="sm:col-span-2" />
        <Input id="guardrails-endpoint-model" label={ta("guardrailsExtModelLabel")} required={chatGuard} value={model}
          aria-describedby="guardrails-provider-hint"
          placeholder={
            provider === "openai_moderation"
              ? "omni-moderation-latest"
              : provider === "openai_chat_guard"
                ? "Qwen3Guard-Gen-0.6B"
                : undefined
          }
          onChange={(event) => setModel(event.target.value)} />
        <Input id="guardrails-endpoint-timeout" label={ta("externalTimeout")} type="number" min="200" max="15000" step="1"
          required value={timeout} onChange={(event) => setTimeoutValue(event.target.value)} />
        <div className="space-y-2 sm:col-span-2">
          <Input id="guardrails-endpoint-key" type="password" autoComplete="new-password" value={apiKey}
            label={keepableKey ? `${ta("guardrailsExtKeyLabel")} (${ta("savedWord")})` : ta("guardrailsExtKeyLabel")}
            required={needsLegacyKey} disabled={clearKey} onChange={(event) => setAPIKey(event.target.value)} />
          {needsLegacyKey ? <p className="text-[13px] text-fg-2">{ta("guardrailsImportEndpointKey")}</p> : null}
          {keepableKey ? (
            <>
              <p className="text-[13px] text-fg-2">{ta("guardrailsEndpointKeepKey")}</p>
              <Checkbox checked={clearKey} onChange={(event) => {
                setClearKey(event.target.checked);
                if (event.target.checked) setAPIKey("");
              }}>{ta("guardrailsEndpointClearKey")}</Checkbox>
            </>
          ) : null}
        </div>
        <Select id="guardrails-endpoint-egress" label={ta("egressModeLabel")} value={egressMode}
          onChange={(value) => setEgressMode(value === "proxy_required" ? value : "direct")}>
          <SelectOption value="direct">{ta("egressDirectOption")}</SelectOption>
          <SelectOption value="proxy_required">{ta("egressProxyOption")}</SelectOption>
        </Select>
        {usesProxy ? (
          <div className="space-y-2">
            <Select id="guardrails-endpoint-proxy" label={ta("proxyColName")} value={proxyID} onChange={setProxyID} required>
              <SelectOption value="">{ta("guardrailsEndpointProxyRequired")}</SelectOption>
              {proxyID && !currentProxy ? (
                <SelectOption value={proxyID} disabled>{ta("guardrailsEndpointProxyMissing")}</SelectOption>
              ) : null}
              {availableProxies.map((proxy) => (
                <SelectOption key={proxy.id} value={proxy.id} disabled={!proxy.enabled}>
                  {proxy.enabled ? proxy.name : `${proxy.name} (${ta("disabledLabel")})`}
                </SelectOption>
              ))}
            </Select>
            {proxyLoadFailed ? <p role="alert" className="text-[13px] text-negative-fg">{ta("guardrailsEndpointProxiesFailed")}</p> : null}
          </div>
        ) : null}
        <div className="space-y-1.5 sm:col-span-2">
          <div className="grid grid-cols-2 gap-3">
            <Input id="guardrails-endpoint-priority" label={ta("guardrailsPriority")} type="number" min="0" max="1000" step="1"
              aria-describedby="guardrails-priority-weight-hint"
              required value={priority} onChange={(event) => setPriority(event.target.value)} />
            <Input id="guardrails-endpoint-weight" label={ta("guardrailsWeight")} type="number" min="1" max="1000" step="1"
              aria-describedby="guardrails-priority-weight-hint"
              required value={weight} onChange={(event) => setWeight(event.target.value)} />
          </div>
          <p id="guardrails-priority-weight-hint" className="text-[12px] text-fg-2">{ta("guardrailsPriorityWeightHint")}</p>
        </div>
        <Checkbox checked={enabled} onChange={(event) => setEnabled(event.target.checked)}>
          {ta("guardrailsEndpointEnabled")}
        </Checkbox>
        {chatGuard ? (
          <Checkbox checked={blockControversial} onChange={(event) => setBlockControversial(event.target.checked)}>
            {ta("guardrailsBlockControversial")}
          </Checkbox>
        ) : null}
      </form>
    </Drawer>
  );
}
