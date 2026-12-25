import { type FormEvent, useEffect, useMemo, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { Checkbox, Select, SelectOption } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { deploymentSlug } from "./computeArtifact";
import { connectionOptionLabel, deploymentAppName, groupArtifactVersions, uniqueDeploymentSlug } from "./computeOwnership";
import { useAdminText } from "./i18n";
import type { ComputeArtifact, ComputeConnection, ComputeDeployment, WorkloadInventory } from "./types-compute";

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
