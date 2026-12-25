import { type FormEvent, useEffect, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { Checkbox, Select, SelectOption } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { ModalConnectionForm } from "./ModalConnectionForm";
import { useAdminText } from "./i18n";
import type { AdminProxy } from "./types";
import type { ComputeConnection } from "./types-compute";

type DrawerProps = {
  open: boolean;
  editing: ComputeConnection | null;
  proxies: AdminProxy[];
  onClose: () => void;
  onSaved: (name: string, verified?: boolean) => Promise<void> | void;
  onPersisted: () => Promise<void> | void;
};

export function ComputeConnectionDrawer(props: DrawerProps) {
  const [newDriver, setNewDriver] = useState("modal");
  useEffect(() => {
    if (!props.open) setNewDriver("modal");
  }, [props.open]);

  if (!props.open) return null;
  if (!props.editing && newDriver === "modal") {
    return <ModalConnectionForm {...props} onDriverChange={setNewDriver} />;
  }
  return <BasicConnectionDrawer {...props} onDriverChange={setNewDriver} />;
}

function BasicConnectionDrawer({
  open, editing, proxies, onClose, onSaved, onDriverChange,
}: DrawerProps & { onDriverChange: (driver: string) => void }) {
  const ta = useAdminText();
  const [name, setName] = useState("");
  const driver = editing?.driver ?? "runpod";
  const [tokenId, setTokenId] = useState("");
  const [tokenSecret, setTokenSecret] = useState("");
  const [pullRef, setPullRef] = useState("");
  const [hfToken, setHfToken] = useState("");
  const [egressMode, setEgressMode] = useState("direct");
  const [proxyId, setProxyId] = useState("");
  const [namespacePrefix, setNamespacePrefix] = useState("");
  const [workspace, setWorkspace] = useState("");
  const [environment, setEnvironment] = useState("");
  const [enabled, setEnabled] = useState(true);
  const [busy, setBusy] = useState(false);
  const [errMsg, setErrMsg] = useState("");

  useEffect(() => {
    if (!open) return;
    setErrMsg("");
    setPullRef("");
    if (editing) {
      setName(editing.name);
      setTokenId("");
      setTokenSecret("");
      setHfToken("");
      setEgressMode(editing.egress_mode || "direct");
      setProxyId(editing.proxy_id ?? "");
      setNamespacePrefix(editing.namespace_prefix ?? "");
      setWorkspace(editing.workspace_id ?? "");
      setEnvironment(editing.environment_name ?? "");
      setEnabled(editing.enabled);
      return;
    }
    setName("");
    setTokenId("");
    setTokenSecret("");
    setHfToken("");
    setEgressMode("direct");
    setProxyId("");
    setNamespacePrefix("");
    setWorkspace("");
    setEnvironment("");
    setEnabled(true);
  }, [open, editing]);

  function proxyBlockReason(p: AdminProxy): string {
    if (driver !== "modal") return "";
    if (p.bound_connection_id && p.bound_connection_id !== editing?.id) {
      return ta("m16ProxyUsedBy").replace("{name}", p.bound_connection_name || p.bound_connection_id);
    }
    return p.protocol === "https" ? ta("m16ProxyHttpsUnsupported") : "";
  }
  const conflicts = proxyId === (editing?.proxy_id ?? "") ? editing?.proxy_conflict_with ?? [] : [];

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setErrMsg("");
    try {
      let credentialJSON = "";
      if (tokenId.trim() || tokenSecret.trim() || hfToken.trim() || pullRef.trim()) {
        const creds: Record<string, string> = driver === "runpod" ? { api_key: tokenId.trim(), inference_key: tokenSecret.trim() } : {
          token_id: tokenId.trim(),
          token_secret: tokenSecret.trim(),
        };
        if (driver === "modal" && hfToken.trim()) creds.hf_token = hfToken.trim();
        if (pullRef.trim()) creds[driver === "modal" ? "registry_secret" : "registry_id"] = pullRef.trim();
        credentialJSON = JSON.stringify(creds);
      }
      const payload = {
        name: name.trim(),
        driver,
        credential_json: credentialJSON,
        egress_mode: egressMode,
        proxy_id: proxyId ? proxyId : null,
        enabled,
        ...(driver === "modal"
          ? { namespace_prefix: namespacePrefix.trim(), workspace_id: workspace.trim(), environment_name: environment.trim() }
          : {}),
      };
      if (editing) {
        await apiRequest(`/api/v1/admin/compute/connections/${encodeURIComponent(editing.id)}`, {
          method: "PUT",
          body: payload,
        });
      } else {
        await apiRequest("/api/v1/admin/compute/connections", {
          method: "POST",
          body: payload,
        });
      }
      await onSaved(name.trim());
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("computeActionFailed"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Drawer
      open={open}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
      title={
        editing
          ? ta("computeEditConnectionTitle").replace("{name}", editing.name)
          : ta("computeCreateConnectionTitle")
      }
      footer={
        <>
          <Button type="button" variant="ghost" onClick={onClose} disabled={busy}>
            {ta("cancel")}
          </Button>
          <Button type="submit" form="compute-conn-form" variant="primary" loading={busy} disabled={busy}>
            {ta("save")}
          </Button>
        </>
      }
    >
      {errMsg ? (
        <div
          role="alert"
          className="mb-3 rounded-md bg-negative-bg px-3 py-1.5 text-[12px] text-negative-fg"
        >
          {errMsg}
        </div>
      ) : null}

      <form id="compute-conn-form" className="space-y-4" onSubmit={handleSubmit}>
        <Input
          id="compute-conn-name"
          label={ta("nameLabel")}
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder="gpu-prod"
          required
        />

        <Select
          id="compute-conn-driver"
          label={ta("computeDriverLabel")}
          value={driver}
          onChange={onDriverChange}
          disabled={Boolean(editing)}
        >
          <SelectOption value="modal">Modal</SelectOption>
          <SelectOption value="runpod">Runpod</SelectOption>
        </Select>

        <Input
          id="compute-conn-token-id"
          label={ta(driver === "runpod" ? "rpControl" : "computeModalTokenId")}
          type="password"
          value={tokenId}
          onChange={(e) => setTokenId(e.target.value)}
          placeholder={editing ? ta("blankKeepsHint") : ""}
          required={!editing || Boolean(pullRef.trim() || tokenSecret.trim() || hfToken.trim())}
        />

        <Input
          id="compute-conn-token-secret"
          label={ta(driver === "runpod" ? "rpInference" : "computeModalTokenSecret")}
          type="password"
          value={tokenSecret}
          onChange={(e) => setTokenSecret(e.target.value)}
          placeholder={editing ? ta("blankKeepsHint") : ""}
          required={driver === "modal" && (!editing || Boolean(pullRef.trim() || tokenId.trim() || hfToken.trim()))}
        />

        <Input
          id="compute-conn-pull-ref"
          label={ta(driver === "modal" ? "modalPullRef" : "rpPullRef")}
          value={pullRef}
          onChange={(e) => setPullRef(e.target.value)}
          placeholder={ta("optional")}
        />

        <div className="space-y-1">
          {driver === "modal" && <Input
            id="compute-conn-hf-token"
            label={ta("computeHfTokenOptional")}
            type="password"
            value={hfToken}
            onChange={(e) => setHfToken(e.target.value)}
            placeholder={ta("optional")}
          />}
          <p className="text-[12px] text-fg-2">{ta("computeCredentialsHint")}</p>
        </div>

        <div className={driver === "modal" ? undefined : "grid grid-cols-1 gap-3 sm:grid-cols-2"}>
          {driver !== "modal" && <Select
            id="compute-conn-egress"
            label={ta("egressModeLabel")}
            value={egressMode}
            onChange={(mode) => {
              setEgressMode(mode);
              if (mode === "direct") setProxyId("");
            }}
          >
            <SelectOption value="direct">{ta("egressDirectOption")}</SelectOption>
            <SelectOption value="proxy_required">{ta("egressProxyOption")}</SelectOption>
          </Select>}

          <Select
            id="compute-conn-proxy"
            label={ta(driver === "modal" ? "egressModeLabel" : "boundProxyLabel")}
            value={proxyId}
            onChange={(next) => {
              setProxyId(next);
              setEgressMode(next ? "proxy_required" : "direct");
            }}
          >
            <SelectOption value="">{ta("noneDirectOption")}</SelectOption>
            {proxies.map((p) => {
              const reason = proxyBlockReason(p);
              return (
                <SelectOption key={p.id} value={p.id} disabled={Boolean(reason) && p.id !== proxyId}>
                  {p.name} ({p.protocol}){reason ? ` · ${reason}` : ""}
                </SelectOption>
              );
            })}
          </Select>
        </div>

        {conflicts.length ? (
          <div role="alert" className="rounded-md bg-warning-bg px-3 py-2 text-[12px] text-warning-fg">
            {ta("m16ProxyConflict").replace("{accounts}", conflicts.map((a) => a.name).join(", "))}
          </div>
        ) : null}

        {driver === "modal" ? (
          <div className="space-y-2">
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Input
                id="compute-conn-namespace"
                label={ta("m16NamespacePrefix")}
                value={namespacePrefix}
                onChange={(e) => setNamespacePrefix(e.target.value.toLowerCase())}
                placeholder={ta("m16AutoGenerate")}
                pattern="[a-z0-9][a-z0-9\-]{2,62}"
                className="tabular-mono"
              />
              <Input id="compute-conn-workspace" label={ta("modalWorkspaceID")} value={workspace}
                onChange={(e) => setWorkspace(e.target.value)} required disabled={Boolean(editing?.workspace_id)} />
              <Input id="compute-conn-environment" label={ta("modalEnvironment")} value={environment}
                onChange={(e) => setEnvironment(e.target.value)} required disabled={Boolean(editing?.workspace_id)} />
            </div>
            <p className="text-[12px] text-fg-2">{ta("m16IsolationHint")}</p>
          </div>
        ) : null}

        <Checkbox checked={enabled} onChange={(e) => setEnabled(e.target.checked)}>
          {ta("enabledLabel")}
        </Checkbox>
      </form>
    </Drawer>
  );
}
