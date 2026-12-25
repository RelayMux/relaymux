import { type FormEvent, useCallback, useEffect, useRef, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { Select, SelectOption } from "@/components/ui/form-controls";
import { ApiError, apiRequest, getCsrfToken } from "@/lib/api";
import { type AdminMessageKey, useAdminText } from "./i18n";
import type { AdminProxy } from "./types";
import type { ComputeConnection, ModalTargetDiscovery } from "./types-compute";

const computePath = "/api/v1/admin/compute";
const errorLabels: Record<string, AdminMessageKey> = {
  launcher: "modalLauncherUnavailable",
  proxy: "modalProxyFailure",
  auth: "modalAuthFailure",
  environment: "modalEnvironmentFailure",
  target_environment: "modalEnvironmentFailure",
};

// These Admin requests need cancellation or the compute API's error_category.
async function modalRequest<T>(path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  const response = await fetch(computePath + path, {
    credentials: "include",
    signal,
    ...(body === undefined ? {} : {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-CSRF-Token": getCsrfToken() },
      body: JSON.stringify(body),
    }),
  });
  const data = await response.json();
  if (!response.ok) {
    throw new ApiError(response.status, data.error_category ?? data.error?.code ?? "request_failed",
      typeof data.error === "string" ? data.error : data.error?.message ?? "");
  }
  return data as T;
}

export function ModalConnectionForm({ proxies, onClose, onDriverChange, onSaved, onPersisted }: {
  proxies: AdminProxy[];
  onClose: () => void;
  onDriverChange: (driver: string) => void;
  onSaved: (name: string, verified: boolean) => Promise<void> | void;
  onPersisted: () => Promise<void> | void;
}) {
  const ta = useAdminText();
  const [readiness, setReadiness] = useState<"checking" | "ready" | "unavailable">("checking");
  const [launcherReason, setLauncherReason] = useState("");
  const [tokenID, setTokenID] = useState("");
  const [tokenSecret, setTokenSecret] = useState("");
  const [proxyID, setProxyID] = useState("");
  const [target, setTarget] = useState<ModalTargetDiscovery | null>(null);
  const [environment, setEnvironment] = useState("");
  const [name, setName] = useState("");
  const nameDirty = useRef(false);
  const [namespace, setNamespace] = useState("");
  const [optionalOpen, setOptionalOpen] = useState(false);
  const [secretNames, setSecretNames] = useState<string[]>([]);
  const [registrySecret, setRegistrySecret] = useState("");
  const [hfToken, setHFToken] = useState("");
  const [secretState, setSecretState] = useState<"idle" | "loading" | "ready" | "error">("idle");
  const [discovering, setDiscovering] = useState(false);
  const [busy, setBusy] = useState(false);
  const [savedID, setSavedID] = useState("");
  const [error, setError] = useState("");
  const request = useRef({ sequence: 0, controller: null as AbortController | null });

  const cancelRead = useCallback(() => {
    request.current.controller?.abort();
    request.current = { sequence: request.current.sequence + 1, controller: null };
  }, []);

  const startRead = useCallback(() => {
    cancelRead();
    const { sequence } = request.current;
    const controller = new AbortController();
    request.current.controller = controller;
    return { signal: controller.signal, current: () => sequence === request.current.sequence };
  }, [cancelRead]);

  const checkLauncher = useCallback(async () => {
    const read = startRead();
    setReadiness("checking");
    setLauncherReason("");
    try {
      const reply = await modalRequest<{ ok: boolean }>("/modal/readiness", undefined, read.signal);
      if (read.current()) setReadiness(reply.ok ? "ready" : "unavailable");
    } catch (err) {
      if (read.current()) {
        setReadiness("unavailable");
        setLauncherReason(err instanceof ApiError ? err.message : "");
      }
    }
  }, [startRead]);

  useEffect(() => {
    void checkLauncher();
    return cancelRead;
  }, [cancelRead, checkLauncher]);

  const input = {
    token_id: tokenID.trim(), token_secret: tokenSecret.trim(),
    egress_mode: proxyID ? "proxy_required" : "direct", proxy_id: proxyID || null,
  };
  const selected = target?.environments.find((option) => option.name === environment);
  const validTarget = Boolean(selected && !selected.bound_connection_id);

  function proxyBlockReason(proxy: AdminProxy) {
    if (proxy.bound_connection_id) {
      return ta("m16ProxyUsedBy").replace("{name}", proxy.bound_connection_name || proxy.bound_connection_id);
    }
    if (proxy.protocol === "https") return ta("m16ProxyHttpsUnsupported");
    return proxy.enabled ? "" : ta("modalProxyDisabled");
  }

  const proxy = proxies.find((p) => p.id === proxyID);
  const validEgress = !proxyID || Boolean(proxy && !proxyBlockReason(proxy));

  function errorText(err: unknown) {
    if (err instanceof ApiError) {
      const label = errorLabels[err.code];
      if (label) return ta(label);
      if (err.message) return err.message;
    }
    return ta("computeActionFailed");
  }

  function resetSecrets() {
    setSecretNames([]);
    setRegistrySecret("");
    setSecretState("idle");
  }

  function invalidateTarget() {
    cancelRead();
    setDiscovering(false);
    setError("");
    setTarget(null);
    setEnvironment("");
    if (!nameDirty.current) setName("");
    resetSecrets();
  }

  async function fetchSecrets(workspace: string, env: string) {
    const read = startRead();
    setSecretState("loading");
    try {
      const data = await modalRequest<{ secret_names: string[] }>("/modal/secrets", {
        ...input, workspace_id: workspace, environment_name: env,
      }, read.signal);
      if (read.current()) {
        setSecretNames(data.secret_names);
        setSecretState("ready");
      }
    } catch {
      if (read.current()) setSecretState("error");
    }
  }

  function chooseEnvironment(discovered: ModalTargetDiscovery, env: string) {
    cancelRead();
    resetSecrets();
    setEnvironment(env);
    if (!nameDirty.current) setName(env ? discovered.workspace_name + " / " + env : "");
    if (optionalOpen && env && !discovered.environments.find((item) => item.name === env)?.bound_connection_id) {
      void fetchSecrets(discovered.workspace_id, env);
    }
  }

  async function discover() {
    invalidateTarget();
    const read = startRead();
    setDiscovering(true);
    try {
      const data = await modalRequest<ModalTargetDiscovery>("/modal/discover", input, read.signal);
      if (!read.current()) return;
      setDiscovering(false);
      setTarget(data);
      chooseEnvironment(data, data.environments.length === 1 ? data.environments[0].name : "");
    } catch (err) {
      if (read.current()) {
        setDiscovering(false);
        setError(errorText(err));
      }
    }
  }

  function toggleOptional() {
    setOptionalOpen(!optionalOpen);
    if (!optionalOpen && target && validTarget && secretState !== "ready") {
      void fetchSecrets(target.workspace_id, environment);
    } else if (optionalOpen && secretState === "loading") {
      cancelRead();
      setSecretState("idle");
    }
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || (!savedID && (!target || !validTarget || !validEgress || !name.trim()))) return;
    setBusy(true);
    setError("");
    cancelRead();
    if (secretState === "loading") setSecretState("idle");
    let id = savedID;
    try {
      if (!id && target) {
        const created = await apiRequest<ComputeConnection>(computePath + "/connections", {
          method: "POST",
          body: {
            name: name.trim(), driver: "modal", egress_mode: input.egress_mode, proxy_id: input.proxy_id,
            workspace_id: target.workspace_id, environment_name: environment, namespace_prefix: namespace.trim(),
            credential_json: JSON.stringify({
              token_id: input.token_id, token_secret: input.token_secret,
              ...(registrySecret ? { registry_secret: registrySecret } : {}),
              ...(hfToken.trim() ? { hf_token: hfToken.trim() } : {}),
            }),
          },
        });
        id = created.id;
        setSavedID(id);
        setTokenID("");
        setTokenSecret("");
        setHFToken("");
        resetSecrets();
      }
      const result = await modalRequest<{ job: { status: string } }>(
        "/connections/" + encodeURIComponent(id) + "/verify", {},
      );
      if (result.job.status !== "succeeded") throw new Error("verification did not succeed");
      await onSaved(name.trim(), true);
    } catch (err) {
      setError(errorText(err));
      if (id) await onPersisted();
    } finally {
      setBusy(false);
    }
  }

  const locked = busy || Boolean(savedID);
  return (
    <Drawer open onOpenChange={(open) => { if (!open && !busy) onClose(); }}
      title={ta("computeCreateConnectionTitle")}
      footer={<>
        <Button type="button" variant="ghost" onClick={onClose} disabled={busy}>{ta("cancel")}</Button>
        <Button type="submit" form="compute-conn-form" variant="primary" loading={busy}
          disabled={busy || (!savedID && (readiness !== "ready" || !validTarget || !validEgress || !name.trim()))}>
          {ta(savedID ? "modalRetryVerify" : "modalSaveVerify")}
        </Button>
      </>}
    >
      <form id="compute-conn-form" className="space-y-4" onSubmit={submit}>
        <Select id="compute-conn-driver" label={ta("computeDriverLabel")} value="modal" onChange={onDriverChange} disabled={locked}>
          <SelectOption value="modal">Modal</SelectOption>
          <SelectOption value="runpod">Runpod</SelectOption>
        </Select>
        {readiness === "checking" && <p role="status">{ta("modalLauncherChecking")}</p>}
        {readiness === "unavailable" && <div role="alert" className="space-y-2">
          <p>{ta("modalLauncherUnavailable")}</p>
          {launcherReason && <p className="break-words text-sm text-fg-2">{launcherReason}</p>}
          <Button type="button" variant="secondary" onClick={() => void checkLauncher()}>{ta("modalRetryReadiness")}</Button>
        </div>}
        {error && <div role="alert" className="rounded-md bg-negative-bg px-3 py-2 text-sm text-negative-fg">
          <p>{error}</p>
          {savedID && <p>{ta("modalSavedVerifyFailed")}</p>}
        </div>}
        {readiness === "ready" && <>
          {!savedID && <>
            <Input id="compute-conn-token-id" label={ta("computeModalTokenId")} type="password" autoComplete="off"
              value={tokenID} disabled={busy} onChange={(e) => { setTokenID(e.target.value); invalidateTarget(); }} />
            <Input id="compute-conn-token-secret" label={ta("computeModalTokenSecret")} type="password" autoComplete="off"
              value={tokenSecret} disabled={busy} onChange={(e) => { setTokenSecret(e.target.value); invalidateTarget(); }} />
            <Select id="compute-conn-proxy" label={ta("egressModeLabel")} value={proxyID} disabled={busy}
              onChange={(value) => { setProxyID(value); invalidateTarget(); }}>
              <SelectOption value="">{ta("egressDirectOption")}</SelectOption>
              {proxies.map((item) => {
                const reason = proxyBlockReason(item);
                return <SelectOption key={item.id} value={item.id} disabled={Boolean(reason)}>
                  {item.name} ({item.protocol}){reason ? " · " + reason : ""}
                </SelectOption>;
              })}
            </Select>
            <Button type="button" variant="secondary" loading={discovering} onClick={() => void discover()}
              disabled={busy || discovering || !input.token_id || !input.token_secret || !validEgress}>
              {ta("modalDiscoverTarget")}
            </Button>
          </>}
          {target && <>
            <Input id="compute-conn-workspace-name" label={ta("modalWorkspaceName")} value={target.workspace_name} readOnly />
            <Input id="compute-conn-workspace" label={ta("modalWorkspaceID")} value={target.workspace_id} readOnly />
            {target.environments.length === 0 ? <p role="status">{ta("modalNoEnvironments")}</p> :
              <Select id="compute-conn-environment" label={ta("modalEnvironment")} value={environment || undefined}
                placeholder={ta("modalSelectEnvironment")} disabled={locked}
                onChange={(env) => chooseEnvironment(target, env)}>
                {target.environments.map((env) => <SelectOption value={env.name} key={env.name} disabled={Boolean(env.bound_connection_id)}>
                  {env.name}{env.bound_connection_id ? " · " + ta("modalEnvironmentBound").replace("{name}", env.bound_connection_name || env.bound_connection_id) : ""}
                </SelectOption>)}
              </Select>}
          </>}
          <Input id="compute-conn-name" label={ta("nameLabel")} value={name} disabled={locked} required
            onChange={(e) => { nameDirty.current = true; setName(e.target.value); }} />
          {!savedID && <>
            <Button type="button" variant="ghost" onClick={toggleOptional} disabled={busy || discovering}
              aria-expanded={optionalOpen}>{ta("modalOptionalCredentials")}</Button>
            {optionalOpen && <div className="space-y-3">
              {secretState === "loading" && <p role="status">{ta("modalSecretsLoading")}</p>}
              {secretState === "error" && <p role="status">{ta("modalSecretsUnavailable")}</p>}
              <Select id="compute-conn-pull-ref" label={ta("modalPullRef")} value={registrySecret}
                disabled={busy || secretState !== "ready"} onChange={setRegistrySecret}>
                <SelectOption value="">{ta("optional")}</SelectOption>
                {secretNames.map((secret) => <SelectOption key={secret} value={secret}>{secret}</SelectOption>)}
              </Select>
              <Input id="compute-conn-hf-token" label={ta("computeHfTokenOptional")} value={hfToken}
                disabled={busy} onChange={(e) => setHFToken(e.target.value)} type="password" autoComplete="off" />
            </div>}
            <details>
              <summary className="cursor-pointer text-sm">{ta("modalAdvancedSettings")}</summary>
              <div className="mt-2">
                <Input id="compute-conn-namespace" label={ta("m16NamespacePrefix")} value={namespace} disabled={busy}
                  onChange={(e) => setNamespace(e.target.value.toLowerCase())}
                  placeholder={ta("m16AutoGenerate")} pattern="[a-z0-9][a-z0-9\-]{2,19}" />
              </div>
            </details>
          </>}
        </>}
      </form>
    </Drawer>
  );
}
