import { type FormEvent, useEffect, useMemo, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { Checkbox, Select, SelectOption, TextArea } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { artifactSpec, deploymentSlug } from "./computeArtifact";
import { connectionOptionLabel, deploymentAppName, groupArtifactVersions, uniqueDeploymentSlug } from "./computeOwnership";
import { useAdminText } from "./i18n";
import type { ComputeArtifact, ComputeConnection, ComputeDeployment, WorkloadInventory } from "./types-compute";

const DEFAULT_COST_SPEC =
  '{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":50000}]}]}';
const DEFAULT_AUDIO_SEC_COST_SPEC =
  '{"v":1,"currency":"USD","items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":500}]}]}';
const DEFAULT_MUSIC_TRANSCRIPTION_CAPABILITIES_JSON = JSON.stringify({
  music_transcription: {
    input_types: ["upload", "asset"],
    audio_formats: ["wav", "flac", "mp3"],
    max_upload_bytes: 134217728,
    min_duration_ms: 2000,
    max_duration_ms: 300000,
    output_formats: ["beats", "melody", "chords", "key", "structure", "abc", "midi", "events"],
    default_output_formats: ["beats", "melody", "chords", "key", "structure", "abc", "midi", "events"],
  },
});

function defaultConnectionId(artifact: ComputeArtifact | undefined, connections: ComputeConnection[]) {
  return artifact?.build?.Target.ConnectionID ?? connections.find((c) => c.driver === artifact?.driver)?.id ?? "";
}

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
  const [showLegacy, setShowLegacy] = useState(false);
  const [previous, setPrevious] = useState("");
  const [lease, setLease] = useState("");
  const groups = useMemo(() => groupArtifactVersions(artifacts), [artifacts]);
  const artifact = artifacts.find((a) => a.id === artifactId);
  const target = artifact?.build?.Target;
  const dedicated = target?.Mode === "dedicated";
  const matching = connections.filter((c) => c.driver === artifact?.driver);
  const conn = connections.find((c) => c.id === connectionId);
  const [busy, setBusy] = useState(false);
  const [errMsg, setErrMsg] = useState("");

  function applySelection(nextArtifact: ComputeArtifact | undefined, nextConnectionId: string) {
    const nextConn = connections.find((c) => c.id === nextConnectionId);
    const nextSlug = uniqueDeploymentSlug(deploymentSlug(nextArtifact), nextConn, deployments);
    setArtifactId(nextArtifact?.id ?? "");
    setConnectionId(nextConnectionId);
    setSlug(nextSlug);
    setAppName(nextSlug ? deploymentAppName(nextConn, nextSlug) : "");
  }

  useEffect(() => {
    if (!open) return;
    setErrMsg("");
    const initial = artifacts.find((a) => a.id === initialArtifactId) ?? groups.latest[0] ?? artifacts[0];
    const initialConn = defaultConnectionId(initial, connections);
    const nextSlug = uniqueDeploymentSlug(deploymentSlug(initial), connections.find((c) => c.id === initialConn), deployments);
    setShowLegacy(Boolean(initial && groups.supersededBy.has(initial.id)));
    setSlug(nextSlug);
    setAppName(nextSlug ? deploymentAppName(connections.find((c) => c.id === initialConn), nextSlug) : "");
    setLease("");
    setPrevious("");
    setConnectionId(initialConn);
    setArtifactId(initial?.id ?? "");
  }, [open, connections, artifacts, deployments, groups, initialArtifactId]);

  function changeArtifact(id: string) {
    const next = artifacts.find((item) => item.id === id);
    setLease("");
    applySelection(next, defaultConnectionId(next, connections));
  }

  function toggleLegacy(next: boolean) {
    setShowLegacy(next);
    if (next || !artifact || !groups.supersededBy.has(artifact.id)) return;
    const latest = groups.latest.find((a) => a.name === artifact.name);
    if (latest) changeArtifact(latest.id);
  }

  function changeSlug(next: string) {
    if (appName === deploymentAppName(conn, slug)) setAppName(deploymentAppName(conn, next));
    setSlug(next);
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

  const visibleArtifacts = showLegacy ? artifacts : groups.latest;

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
          className="mb-3 rounded-md bg-negative-bg px-3 py-1.5 text-[12px] text-negative-fg"
        >
          {errMsg}
        </div>
      ) : null}

      <form id="compute-create-dep-form" className="space-y-4" onSubmit={handleSubmit}>
        <section className="space-y-2 rounded-md border border-border bg-surface p-3">
          {matching.length || target ? (
            <Select
              id="compute-dep-conn"
              data-testid="compute-deploy-connection"
              label={ta("m16TargetAccount")}
              value={connectionId}
              disabled={Boolean(target)}
              onChange={(id) => { setLease(""); applySelection(artifact, id); }}
            >
              {(target ? connections.filter((c) => c.id === connectionId) : matching).map((c) => (
                <SelectOption key={c.id} value={c.id}>
                  {connectionOptionLabel(c, ta("m16Direct"))}
                </SelectOption>
              ))}
            </Select>
          ) : (
            <>
              <div className="text-sm font-medium text-fg-2">{ta("m16TargetAccount")}</div>
              <div role="status" data-testid="compute-deploy-no-connection"
                className="rounded-md bg-warning-bg px-3 py-2 text-[12px] text-warning-fg">
                {ta("m16NoMatchingConnection").replace("{driver}", artifact?.driver ?? "")}
              </div>
            </>
          )}
          <p className="text-[12px] text-fg-2">{ta("m16TargetAccountHint")}</p>
        </section>

        <div className="space-y-2">
          <Select
            id="compute-dep-art"
            label={ta("computeArtifactLabel")}
            value={artifactId}
            onChange={changeArtifact}
          >
            {visibleArtifacts.map((a) => {
              const newer = groups.supersededBy.get(a.id);
              return (
                <SelectOption key={a.id} value={a.id}>
                  {a.name} v{a.version} ({a.driver}){newer ? ` · ${ta("m16SupersededBy").replace("{version}", newer)}` : ""}
                </SelectOption>
              );
            })}
          </Select>
          {groups.supersededBy.size ? (
            <Checkbox checked={showLegacy} data-testid="compute-deploy-show-legacy" onChange={(e) => toggleLegacy(e.target.checked)}>
              {ta("m16ShowLegacy")}
            </Checkbox>
          ) : null}
        </div>

        <Input
          id="compute-dep-slug"
          label={ta("computeSlugLabel")}
          value={slug}
          onChange={(e) => changeSlug(e.target.value)}
          required
        />

        <Input
          id="compute-dep-app"
          label={ta("computeAppNameLabel")}
          value={appName}
          onChange={(e) => setAppName(e.target.value)}
          pattern="[a-z0-9][a-z0-9\-]{1,62}"
          className="tabular-mono"
          required
        />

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
  const isAudio = artifact?.modality === "audio";
  const isMusicTranscription = profile.endpoint_protocol === "/v1/audio/music/transcriptions";
  const defaultAudioPerSec = !evaluation && isAudio && (profile.model_id === "yue2" || isMusicTranscription);
  const [replace, setReplace] = useState("");
  const [acceptCost, setAcceptCost] = useState(false);
  const [modelId, setModelId] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [accessMode, setAccessMode] = useState<"public" | "whitelist_only">("public");
  const [billingMode, setBillingMode] = useState<"per_call" | "items">("per_call");
  const [fixedMicro, setFixedMicro] = useState("");
  const [audioSecMicro, setAudioSecMicro] = useState("");
  const [minHoldMicro, setMinHoldMicro] = useState("");
  const [costSpec, setCostSpec] = useState("");
  const [visible, setVisible] = useState(true);
  const [busy, setBusy] = useState(false);
  const [errMsg, setErrMsg] = useState("");

  useEffect(() => {
    if (!deployment) return;
    setErrMsg("");
    setModelId(deployment.published_model_id || profile.model_id || deployment.slug);
    setDisplayName(artifact?.name ?? deployment.slug);
    setAccessMode(restricted ? "whitelist_only" : "public");
    setBillingMode(evaluation || defaultAudioPerSec ? "items" : "per_call");
    setFixedMicro(evaluation ? "0" : "");
    setAudioSecMicro("");
    setMinHoldMicro("");
    setCostSpec("");
    setVisible(!restricted);
    setAcceptCost(false);
    setReplace("");
  }, [deployment, artifact, profile.model_id, restricted, evaluation, defaultAudioPerSec]);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (!deployment || busy) return;
    setBusy(true);
    setErrMsg("");
    const effectiveAccess = restricted ? "whitelist_only" : accessMode;
    const effectiveBilling = evaluation ? "items" : billingMode;
    const retailSpecJson = evaluation
      ? JSON.stringify({ v: 1, items: [{ meter: "calls", basis: 1, tiers: [{ price_micro: 0 }] }] })
      : effectiveBilling === "items"
        ? JSON.stringify({ v: 1, items: [{ meter: "audio_ms", basis: 1000, tiers: [{ price_micro: Number(audioSecMicro) }] }] })
        : undefined;
    try {
      await apiRequest(`/api/v1/admin/compute/deployments/${encodeURIComponent(deployment.id)}/publish`, {
        method: "POST",
        body: {
          replace_deployment_id: replace,
          model_id: modelId.trim(),
          display_name: displayName.trim(),
          upstream_model: profile.model_id,
          access_mode: effectiveAccess,
          billing_mode: effectiveBilling,
          retail_spec_json: retailSpecJson,
          capabilities_json: isMusicTranscription ? DEFAULT_MUSIC_TRANSCRIPTION_CAPABILITIES_JSON : undefined,
          allow_lossy_failover: evaluation && acceptCost,
          fixed_micro: evaluation || effectiveBilling === "items" ? 0 : Number(fixedMicro),
          min_hold_micro: !evaluation && effectiveBilling === "items" && minHoldMicro.trim() !== "" ? Number(minHoldMicro) : 0,
          cost_spec_json: costSpec.trim(),
          visible_in_storefront: effectiveAccess === "whitelist_only" ? false : visible,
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
      <p className="mb-3 text-[12px] text-fg-2">{ta("computePublishHint")}</p>
      {errMsg ? (
        <div
          role="alert"
          className="mb-3 rounded-md bg-negative-bg px-3 py-1.5 text-[12px] text-negative-fg"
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

        {!restricted && (
          <Select
            id="compute-pub-access"
            label={ta("computePublishAccessMode")}
            value={accessMode}
            onChange={(val) => {
              const next = val === "whitelist_only" ? "whitelist_only" : "public";
              setAccessMode(next);
              if (next === "whitelist_only") setVisible(false);
            }}
          >
            <SelectOption value="public">{ta("computeAccessPublic")}</SelectOption>
            <SelectOption value="whitelist_only">{ta("computeWhitelist")}</SelectOption>
          </Select>
        )}

        {!evaluation && isAudio && (
          <Select
            id="compute-pub-billing"
            label={ta("computePublishBillingMode")}
            value={billingMode}
            onChange={(val) => setBillingMode(val === "items" ? "items" : "per_call")}
          >
            <SelectOption value="items">{ta("computePublishBillingAudioSec")}</SelectOption>
            <SelectOption value="per_call">{ta("computePublishBillingPerCall")}</SelectOption>
          </Select>
        )}

        {!evaluation && billingMode === "items" ? (
          <>
            <Input
              id="compute-pub-audio-sec"
              label={ta("computePublishAudioSecMicro")}
              type="number"
              value={audioSecMicro}
              min={1}
              onChange={(e) => setAudioSecMicro(e.target.value)}
              className="tabular-mono"
              required
            />
            <Input
              id="compute-pub-min-hold"
              label={ta("computePublishMinHoldMicro")}
              type="number"
              value={minHoldMicro}
              min={0}
              placeholder="0"
              onChange={(e) => setMinHoldMicro(e.target.value)}
              className="tabular-mono"
            />
          </>
        ) : (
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
        )}

        <TextArea
          id="compute-pub-cost"
          label={ta("computePublishCostSpec")}
          value={costSpec}
          required
          placeholder={!evaluation && billingMode === "items" ? DEFAULT_AUDIO_SEC_COST_SPEC : DEFAULT_COST_SPEC}
          onChange={(e) => setCostSpec(e.target.value)}
          rows={4}
          className="tabular-mono"
        />

        {isMusicTranscription && (
          <p className="rounded-md bg-bg-subtle px-3 py-2 text-[12px] text-fg-2">
            {ta("computePublishTranscriptionCapabilitiesHint")}
          </p>
        )}

        {restricted && <p className="text-[13px] text-fg-2">{ta(evaluation ? "computeEvaluation" : "computeWhitelist")}</p>}
        {evaluation && (
          <Checkbox checked={acceptCost} onChange={(e) => setAcceptCost(e.target.checked)}>
            {ta("computeAcceptCost")}
          </Checkbox>
        )}
        <Checkbox
          disabled={restricted || accessMode === "whitelist_only"}
          checked={accessMode === "whitelist_only" ? false : visible}
          onChange={(e) => setVisible(e.target.checked)}
        >
          {ta("visibleInStorefront")}
        </Checkbox>
      </form>
    </Drawer>
  );
}
