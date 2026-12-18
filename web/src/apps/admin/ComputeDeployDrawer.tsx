import { type FormEvent, useEffect, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { Checkbox, Select, SelectOption, TextArea } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { artifactSpec, deploymentSlug } from "./computeArtifact";
import { useAdminText } from "./i18n";
import type { ComputeArtifact, ComputeConnection, ComputeDeployment, WorkloadInventory } from "./types-compute";

const DEFAULT_COST_SPEC =
  '{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":50000}]}]}';

export function ComputeCreateDeploymentDrawer({
  open,
  connections,
  artifacts,
  deployments, inventory,
  initialArtifactId,
  onClose,
  onCreated,
}: {
  open: boolean;
  connections: ComputeConnection[];
  artifacts: ComputeArtifact[];
  deployments: ComputeDeployment[];
  inventory?: WorkloadInventory;
  initialArtifactId: string | null;
  onClose: () => void;
  onCreated: () => Promise<void> | void;
}) {
  const ta = useAdminText();
  const [slug, setSlug] = useState("");
  const [appName, setAppName] = useState("");
  const [connectionId, setConnectionId] = useState("");
  const [artifactId, setArtifactId] = useState("");
  const [previous, setPrevious] = useState("");
  const [lease, setLease] = useState("");
  const target = artifacts.find((a) => a.id === artifactId)?.build?.Target;
  const dedicated = target?.Mode === "dedicated";
  const [busy, setBusy] = useState(false);
  const [errMsg, setErrMsg] = useState("");

  useEffect(() => {
    if (!open) return;
    setErrMsg("");
    const artifact = artifacts.find((a) => a.id === initialArtifactId) ?? artifacts[0];
    const initialSlug = deploymentSlug(artifact);
    setSlug(initialSlug);
    setAppName(initialSlug ? "rm-" + initialSlug : "");
    setLease("");
    setPrevious("");
    setConnectionId(artifact?.build?.Target.ConnectionID ?? connections.find(c => c.driver === artifact?.driver)?.id ?? "");
    setArtifactId(artifact?.id ?? "");
  }, [open, connections, artifacts, initialArtifactId]);

  function changeArtifact(id: string) {
    const previous = deploymentSlug(artifacts.find((a) => a.id === artifactId));
    const next = deploymentSlug(artifacts.find((a) => a.id === id));
    if (!slug || slug === previous) setSlug(next);
    if (!appName || appName === "rm-" + previous) setAppName("rm-" + next);
    const a = artifacts.find((item) => item.id === id);
    setConnectionId(a?.build?.Target.ConnectionID ?? connections.find(c => c.driver === a?.driver)?.id ?? "");
    setLease("");
    setArtifactId(id);
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setErrMsg("");
    try {
      await apiRequest("/api/v1/admin/compute/deployments", {
        method: "POST",
        body: {
          slug: slug.trim(),
          app_name: appName.trim(),
          connection_id: connectionId,
          artifact_id: artifactId,
          previous_deployment_id: previous,
          lease_id: dedicated ? lease : "",
        },
      });
      await onCreated();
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
      title={ta("computeCreateDeploymentTitle")}
      footer={
        <>
          <Button type="button" variant="ghost" onClick={onClose} disabled={busy}>
            {ta("cancel")}
          </Button>
          <Button
            type="submit"
            form="compute-create-dep-form"
            variant="primary"
            loading={busy}
            disabled={busy || !connectionId || !artifactId || (dedicated && !lease)}
          >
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

      <form id="compute-create-dep-form" className="space-y-4" onSubmit={handleSubmit}>
        <Select
          id="compute-dep-art"
          label={ta("computeArtifactLabel")}
          value={artifactId}
          onChange={changeArtifact}
        >
          {artifacts.map((a) => (
            <SelectOption key={a.id} value={a.id}>
              {a.name} v{a.version} ({a.driver})
            </SelectOption>
          ))}
        </Select>

        <Input
          id="compute-dep-slug"
          label={ta("computeSlugLabel")}
          value={slug}
          onChange={(e) => setSlug(e.target.value)}
          required
        />

        <Input
          id="compute-dep-app"
          label={ta("computeAppNameLabel")}
          value={appName}
          onChange={(e) => setAppName(e.target.value)}
          required
        />

        <Select
          id="compute-dep-conn"
          label={ta("computeConnectionLabel")}
          value={connectionId}
          disabled={Boolean(target)}
          onChange={setConnectionId}
        >
          {connections.filter(c => c.driver === artifacts.find(a => a.id === artifactId)?.driver).map((c) => (
            <SelectOption key={c.id} value={c.id}>
              {c.name} ({c.driver})
            </SelectOption>
          ))}
        </Select>

        {dedicated && (
          <Select id="compute-dep-lease" label={ta("wlLease")} value={lease} onChange={setLease}>
            {inventory?.leases.filter(l => l.State === "active" && l.Target.ConnectionID === connectionId &&
              l.Target.image === target?.image && l.Target.Region === target.Region).map(l => (
              <SelectOption key={l.ID} value={l.ID}>{l.RemoteID}</SelectOption>
            ))}
          </Select>
        )}
        <Select id="compute-dep-prev" label={ta("wlPrevious")} value={previous} onChange={setPrevious}>
          <SelectOption value="">{ta("wlIndependent")}</SelectOption>
          {deployments.map(d => <SelectOption key={d.id} value={d.id}>{d.slug} · r{d.revision}</SelectOption>)}
        </Select>
      </form>
    </Drawer>
  );
}

export function ComputePublishDrawer({
  deployment,
  deployments,
  artifact,
  onClose,
  onPublished,
}: {
  deployments: ComputeDeployment[];
  deployment: ComputeDeployment | null;
  artifact?: ComputeArtifact;
  onClose: () => void;
  onPublished: (modelId: string) => Promise<void> | void;
}) {
  const ta = useAdminText();
  const profile = artifactSpec(artifact);
  const restricted = profile.access_mode === "whitelist_only";
  const evaluation = profile.commercial_use_allowed === false;
  const [replace, setReplace] = useState("");
  const [acceptCost, setAcceptCost] = useState(false);
  const [modelId, setModelId] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [fixedMicro, setFixedMicro] = useState("");
  const [costSpec, setCostSpec] = useState("");
  const [visible, setVisible] = useState(true);
  const [busy, setBusy] = useState(false);
  const [errMsg, setErrMsg] = useState("");

  useEffect(() => {
    if (!deployment) return;
    setErrMsg("");
    setModelId(deployment.published_model_id || profile.model_id || deployment.slug);
    setDisplayName(artifact?.name ?? deployment.slug);
    setFixedMicro(evaluation ? "0" : "");
    setCostSpec("");
    setVisible(!restricted);
    setAcceptCost(false);
    setReplace("");
  }, [deployment, artifact, profile.model_id, restricted, evaluation]);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (!deployment || busy) return;
    setBusy(true);
    setErrMsg("");
    try {
      await apiRequest(`/api/v1/admin/compute/deployments/${encodeURIComponent(deployment.id)}/publish`, {
        method: "POST",
        body: {
          replace_deployment_id: replace,
          model_id: modelId.trim(),
          display_name: displayName.trim(),
          upstream_model: profile.model_id,
          access_mode: restricted ? "whitelist_only" : "public",
          billing_mode: evaluation ? "items" : "per_call",
          retail_spec_json: evaluation
            ? JSON.stringify({ v: 1, items: [{ meter: "calls", basis: 1, tiers: [{ price_micro: 0 }] }] })
            : undefined,
          allow_lossy_failover: evaluation && acceptCost,
          fixed_micro: Number(fixedMicro),
          cost_spec_json: costSpec.trim(),
          visible_in_storefront: visible,
        },
      });
      await onPublished(modelId.trim());
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("computeActionFailed"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Drawer
      open={Boolean(deployment)}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
      title={deployment ? ta("computePublishTitle").replace("{slug}", deployment.slug) : ""}
      footer={
        <>
          <Button type="button" variant="ghost" onClick={onClose} disabled={busy}>
            {ta("cancel")}
          </Button>
          <Button type="submit" form="compute-publish-form" variant="primary" loading={busy} disabled={busy || !artifact || (evaluation && !acceptCost)}>
            {ta("computePublishSubmit")}
          </Button>
        </>
      }
    >
      <p className="mb-3 text-[12px] text-arco-text-3">{ta("computePublishHint")}</p>
      {errMsg ? (
        <div
          role="alert"
          className="mb-3 rounded-arco-medium bg-arco-danger-light-1 px-3 py-1.5 text-[12px] text-arco-danger-6"
        >
          {errMsg}
        </div>
      ) : null}

      <form id="compute-publish-form" className="space-y-4" onSubmit={handleSubmit}>
        <Input
          id="compute-pub-model-id"
          label={ta("computePublishModelId")}
          value={modelId}
          onChange={(e) => {setModelId(e.target.value); setReplace("");}}
          required
        />

        <Select id="compute-replace" label={ta("wlReplace")} value={replace} onChange={setReplace}>
          <SelectOption value="">{ta("wlNoReplace")}</SelectOption>
          {deployments.filter(d => d.id !== deployment?.id && d.lifecycle_state === "published" &&
            d.published_model_id === modelId.trim()).map(d =>
              <SelectOption key={d.id} value={d.id}>{d.slug} · r{d.revision}</SelectOption>)}
        </Select>
        <Input
          id="compute-pub-display"
          label={ta("computePublishDisplayName")}
          value={displayName}
          onChange={(e) => setDisplayName(e.target.value)}
        />

        <Input
          id="compute-pub-fixed"
          label={ta("computePublishRetailMicro")}
          type="number"
          value={fixedMicro}
          min={evaluation ? 0 : 1}
          disabled={evaluation}
          onChange={(e) => setFixedMicro(e.target.value)}
          className="tabular-mono"
          required
        />

        <TextArea
          id="compute-pub-cost"
          label={ta("computePublishCostSpec")}
          value={costSpec}
          required
          placeholder={DEFAULT_COST_SPEC}
          onChange={(e) => setCostSpec(e.target.value)}
          rows={4}
          className="tabular-mono"
        />

        {restricted && <p className="text-[13px] text-arco-text-2">{ta(evaluation ? "computeEvaluation" : "computeWhitelist")}</p>}
        {evaluation && (
          <Checkbox checked={acceptCost} onChange={(e) => setAcceptCost(e.target.checked)}>
            {ta("computeAcceptCost")}
          </Checkbox>
        )}
        <Checkbox disabled={restricted} checked={visible} onChange={(e) => setVisible(e.target.checked)}>
          {ta("visibleInStorefront")}
        </Checkbox>
      </form>
    </Drawer>
  );
}
