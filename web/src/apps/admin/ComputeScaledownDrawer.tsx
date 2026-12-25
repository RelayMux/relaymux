import { useState, type FormEvent } from "react";
import { Badge, Button, Drawer, Input } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { useAdminText } from "./i18n";
import type { ComputeDeployment } from "./types-compute";

const statusKeys = {
  inherited: "scaledownInherited",
  pending: "scaledownPending",
  synced: "scaledownSynced",
  mismatch: "scaledownMismatch",
  failed: "scaledownFailed",
} as const;

function activeDeployment(d: ComputeDeployment) {
  return Boolean(d.remote_app_id) && ["deployed", "healthy", "published"].includes(d.lifecycle_state);
}

function ScaledownStatus({ deployment }: { deployment: ComputeDeployment }) {
  const ta = useAdminText();
  const status = deployment.scaledown_sync_status ?? "inherited";
  return <Badge tone={status === "synced" ? "healthy" : status === "failed" || status === "mismatch" ? "warning" : "neutral"}>
    {ta(statusKeys[status])}
  </Badge>;
}

export function ComputeScaledownSummary({ deployment }: { deployment: ComputeDeployment }) {
  const ta = useAdminText();
  const observed = deployment.scaledown_window_observed;
  const applied = activeDeployment(deployment) && deployment.scaledown_sync_status === "synced";
  return (
    <div className="space-y-1 text-xs">
      <div>{ta("scaledownCurrent")} <strong className="tabular-mono">{(applied ? observed : null) ?? ta("scaledownUnknown")}</strong></div>
      <div className="text-fg-2">{ta(deployment.scaledown_source === "override" ? "scaledownFromOverride" : "scaledownFromArtifact")}</div>
      <div className="text-fg-2">{ta("scaledownObserved")} <span className="tabular-mono">{observed ?? ta("scaledownUnknown")}</span></div>
      <ScaledownStatus deployment={deployment} />
    </div>
  );
}

export function ComputeScaledownDrawer({ deployment, enabled, onClose, onChange }: {
  deployment: ComputeDeployment;
  enabled: boolean;
  onClose: () => void;
  onChange: (deployment: ComputeDeployment) => void;
}) {
  const ta = useAdminText();
  const [seconds, setSeconds] = useState(deployment.scaledown_window_override?.toString() ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const active = activeDeployment(deployment);
  const canSave = enabled && !busy && !["deploying", "draining"].includes(deployment.lifecycle_state);
  const needsSync = ["failed", "mismatch", "pending"].includes(deployment.scaledown_sync_status ?? "");
  const readAt = deployment.scaledown_synced_at;

  async function run(action: "set" | "sync" | "read", override?: number | null) {
    setBusy(true);
    setError("");
    try {
      const base = `/api/v1/admin/compute/deployments/${encodeURIComponent(deployment.id)}/scaledown`;
      const data = await apiRequest<{ deployment: ComputeDeployment }>(
        action === "set" ? base : base + "/" + action,
        action === "set" ? { method: "PUT", body: { scaledown_window_override: override } } : { method: "POST" },
      );
      onChange(data.deployment);
      if (action === "set") setSeconds(data.deployment.scaledown_window_override?.toString() ?? "");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : ta("computeActionFailed"));
    } finally {
      setBusy(false);
    }
  }

  function save(event: FormEvent) {
    event.preventDefault();
    const value = Number(seconds);
    if (!/^\d{1,4}$/.test(seconds) || value < 2 || value > 3600) {
      setError(ta("scaledownInvalid"));
      return;
    }
    void run("set", value);
  }

  return (
    <Drawer open onOpenChange={(open) => { if (!open && !busy) onClose(); }} title={ta("scaledownTitle")}>
      <div className="space-y-5">
        <div className="font-medium">{deployment.slug} <span className="text-fg-2">· {deployment.app_name}</span></div>
        <div className="rounded-md border border-border p-3">
          <dl className="mb-2 grid grid-cols-[1fr_auto] gap-1 text-sm">
            <dt>{ta("scaledownDefault")}</dt><dd>{deployment.artifact_default_scaledown_window}</dd>
            <dt>{ta("scaledownDesired")}</dt><dd>{deployment.effective_scaledown_window}</dd>
            <dt>{ta("scaledownReadbackAt")}</dt><dd>{readAt ? new Date(readAt).toLocaleString() : ta("scaledownUnknown")}</dd>
          </dl>
          <ComputeScaledownSummary deployment={deployment} />
        </div>
        {deployment.scaledown_sync_error && <p role="status" className="text-sm text-negative-fg">{deployment.scaledown_sync_error}</p>}
        {error && <p role="alert" className="text-sm text-negative-fg">{error}</p>}
        {busy && <p role="status" className="text-sm text-fg-2">{ta("scaledownWorking")}</p>}
        <form className="space-y-2" onSubmit={save}>
          <label className="text-sm" htmlFor="compute-scaledown-seconds">{ta("scaledownInput")}</label>
          <Input id="compute-scaledown-seconds" inputMode="numeric" value={seconds} disabled={!canSave}
            onChange={(event) => { setSeconds(event.target.value); setError(""); }} />
          <div className="flex flex-wrap gap-2">
            <Button type="submit" disabled={!canSave}>{ta(active ? "scaledownApply" : "scaledownSave")}</Button>
            {deployment.scaledown_window_override != null && (
              <Button type="button" variant="secondary" disabled={!canSave} onClick={() => void run("set", null)}>
                {ta("scaledownRestore")}
              </Button>
            )}
            {active && needsSync && (
              <Button type="button" variant="secondary" disabled={!enabled || busy} onClick={() => void run("sync")}>
                {ta("scaledownRetry")}
              </Button>
            )}
            {active && (
              <Button type="button" variant="secondary" disabled={!enabled || busy} onClick={() => void run("read")}>
                {ta("scaledownRead")}
              </Button>
            )}
          </div>
        </form>
      </div>
    </Drawer>
  );
}
