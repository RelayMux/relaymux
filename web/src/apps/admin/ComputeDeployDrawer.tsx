import { type FormEvent, useEffect, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { Checkbox, Select, SelectOption, TextArea } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { useAdminText } from "./i18n";
import type { ComputeArtifact, ComputeConnection, ComputeDeployment } from "./types-compute";

const DEFAULT_COST_SPEC =
  '{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":50000}]}]}';

export function ComputeCreateDeploymentDrawer({
  open,
  connections,
  artifacts,
  onClose,
  onCreated,
}: {
  open: boolean;
  connections: ComputeConnection[];
  artifacts: ComputeArtifact[];
  onClose: () => void;
  onCreated: () => Promise<void> | void;
}) {
  const ta = useAdminText();
  const [slug, setSlug] = useState("");
  const [appName, setAppName] = useState("");
  const [connectionId, setConnectionId] = useState("");
  const [artifactId, setArtifactId] = useState("");
  const [busy, setBusy] = useState(false);
  const [errMsg, setErrMsg] = useState("");

  useEffect(() => {
    if (!open) return;
    setErrMsg("");
    setSlug("");
    setAppName("");
    setConnectionId(connections[0]?.id ?? "");
    setArtifactId(artifacts[0]?.id ?? "");
  }, [open, connections, artifacts]);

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
            disabled={busy || !connectionId || !artifactId}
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
        <Input
          id="compute-dep-slug"
          label={ta("computeSlugLabel")}
          value={slug}
          onChange={(e) => setSlug(e.target.value)}
          placeholder="ace-step-1-5"
          required
        />

        <Input
          id="compute-dep-app"
          label={ta("computeAppNameLabel")}
          value={appName}
          onChange={(e) => setAppName(e.target.value)}
          placeholder="rm-ace-step-1-5"
        />

        <Select
          id="compute-dep-conn"
          label={ta("computeConnectionLabel")}
          value={connectionId}
          onChange={setConnectionId}
        >
          {connections.map((c) => (
            <SelectOption key={c.id} value={c.id}>
              {c.name} ({c.driver})
            </SelectOption>
          ))}
        </Select>

        <Select
          id="compute-dep-art"
          label={ta("computeArtifactLabel")}
          value={artifactId}
          onChange={setArtifactId}
        >
          {artifacts.map((a) => (
            <SelectOption key={a.id} value={a.id}>
              {a.name} v{a.version} ({a.driver})
            </SelectOption>
          ))}
        </Select>
      </form>
    </Drawer>
  );
}

export function ComputePublishDrawer({
  deployment,
  onClose,
  onPublished,
}: {
  deployment: ComputeDeployment | null;
  onClose: () => void;
  onPublished: (modelId: string) => Promise<void> | void;
}) {
  const ta = useAdminText();
  const [modelId, setModelId] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [fixedMicro, setFixedMicro] = useState("200000");
  const [costSpec, setCostSpec] = useState(DEFAULT_COST_SPEC);
  const [visible, setVisible] = useState(true);
  const [busy, setBusy] = useState(false);
  const [errMsg, setErrMsg] = useState("");

  useEffect(() => {
    if (!deployment) return;
    setErrMsg("");
    setModelId(deployment.published_model_id || deployment.slug);
    setDisplayName("ACE-Step 1.5 Music");
    setFixedMicro("200000");
    setCostSpec(DEFAULT_COST_SPEC);
    setVisible(true);
  }, [deployment]);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (!deployment || busy) return;
    setBusy(true);
    setErrMsg("");
    try {
      await apiRequest(`/api/v1/admin/compute/deployments/${encodeURIComponent(deployment.id)}/publish`, {
        method: "POST",
        body: {
          model_id: modelId.trim(),
          display_name: displayName.trim(),
          billing_mode: "per_call",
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
          <Button type="submit" form="compute-publish-form" variant="primary" loading={busy} disabled={busy}>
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
          onChange={(e) => setModelId(e.target.value)}
          required
        />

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
          onChange={(e) => setFixedMicro(e.target.value)}
          className="tabular-mono"
          required
        />

        <TextArea
          id="compute-pub-cost"
          label={ta("computePublishCostSpec")}
          value={costSpec}
          onChange={(e) => setCostSpec(e.target.value)}
          rows={4}
          className="tabular-mono"
        />

        <Checkbox checked={visible} onChange={(e) => setVisible(e.target.checked)}>
          {ta("visibleInStorefront")}
        </Checkbox>
      </form>
    </Drawer>
  );
}
