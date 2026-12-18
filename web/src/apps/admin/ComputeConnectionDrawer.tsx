import { type FormEvent, useEffect, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { Checkbox, Select, SelectOption } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { useAdminText } from "./i18n";
import type { AdminProxy } from "./types";
import type { ComputeConnection } from "./types-compute";

export function ComputeConnectionDrawer({
  open,
  editing,
  proxies,
  onClose,
  onSaved,
}: {
  open: boolean;
  editing: ComputeConnection | null;
  proxies: AdminProxy[];
  onClose: () => void;
  onSaved: (name: string) => Promise<void> | void;
}) {
  const ta = useAdminText();
  const [name, setName] = useState("");
  const [driver, setDriver] = useState("modal");
  const [tokenId, setTokenId] = useState("");
  const [tokenSecret, setTokenSecret] = useState("");
  const [pullRef, setPullRef] = useState("");
  const [hfToken, setHfToken] = useState("");
  const [egressMode, setEgressMode] = useState("direct");
  const [proxyId, setProxyId] = useState("");
  const [enabled, setEnabled] = useState(true);
  const [busy, setBusy] = useState(false);
  const [errMsg, setErrMsg] = useState("");

  useEffect(() => {
    if (!open) return;
    setErrMsg("");
    setPullRef("");
    if (editing) {
      setName(editing.name);
      setDriver(editing.driver);
      setTokenId("");
      setTokenSecret("");
      setHfToken("");
      setEgressMode(editing.egress_mode || "direct");
      setProxyId(editing.proxy_id ?? "");
      setEnabled(editing.enabled);
      return;
    }
    setName("");
    setDriver("modal");
    setTokenId("");
    setTokenSecret("");
    setHfToken("");
    setEgressMode("direct");
    setProxyId("");
    setEnabled(true);
  }, [open, editing]);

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
          className="mb-3 rounded-arco-medium bg-arco-danger-light-1 px-3 py-1.5 text-[12px] text-arco-danger-6"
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
          onChange={(next) => {setDriver(next); setPullRef(""); setTokenId(""); setTokenSecret(""); setHfToken("");}}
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
          <p className="text-[12px] text-arco-text-3">{ta("computeCredentialsHint")}</p>
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Select
            id="compute-conn-egress"
            label={ta("egressModeLabel")}
            value={egressMode}
            onChange={setEgressMode}
          >
            <SelectOption value="direct">{ta("egressDirectOption")}</SelectOption>
            <SelectOption value="proxy_required">{ta("egressProxyOption")}</SelectOption>
          </Select>

          <Select
            id="compute-conn-proxy"
            label={ta("boundProxyLabel")}
            value={proxyId}
            onChange={setProxyId}
          >
            <SelectOption value="">{ta("noneDirectOption")}</SelectOption>
            {proxies.map((p) => (
              <SelectOption key={p.id} value={p.id}>
                {p.name} ({p.protocol})
              </SelectOption>
            ))}
          </Select>
        </div>

        <Checkbox checked={enabled} onChange={(e) => setEnabled(e.target.checked)}>
          {ta("enabledLabel")}
        </Checkbox>
      </form>
    </Drawer>
  );
}
