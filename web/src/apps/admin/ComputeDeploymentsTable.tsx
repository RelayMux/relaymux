import { Activity, FileText, Loader2, Play, RotateCcw, Square, Trash2, Upload } from "lucide-react";
import { Badge, Button, DataTable, StatusDot, type ColumnDef } from "@/components/ui";
import { ComputeScaledownSummary } from "./ComputeScaledownDrawer";
import { billingAllocation } from "./computeBilling";
import { deploymentJobPhase, isJobLeaseActive, latestMutatingJob, lifecycleTone } from "./computeOwnership";
import { useAdminText } from "./i18n";
import type { ComputeConnection, ComputeDeployment, ComputeJob, WorkloadInventory } from "./types-compute";

export type DeploymentJobAction = "deploy" | "drain-stop" | "reconcile";

export function ComputeDeploymentsTable({
  deployments,
  connections,
  jobs = [],
  inventory,
  busyId,
  enabled,
  onRunJob,
  onHealth,
  onTrial,
  onPublish,
  onInspect,
  onScaledown,
  onDelete,
}: {
  deployments: ComputeDeployment[];
  connections: ComputeConnection[];
  jobs?: ComputeJob[];
  inventory?: WorkloadInventory;
  busyId: string;
  enabled: boolean;
  onRunJob: (row: ComputeDeployment, action: DeploymentJobAction, label: string) => void;
  onHealth: (row: ComputeDeployment) => void;
  onTrial: (row: ComputeDeployment) => void;
  onPublish: (row: ComputeDeployment) => void;
  onInspect: (row: ComputeDeployment) => void;
  onScaledown: (row: ComputeDeployment) => void;
  onDelete?: (row: ComputeDeployment) => void;
}) {
  const ta = useAdminText();

  const columns: ColumnDef<ComputeDeployment>[] = [
    {
      key: "slug",
      header: ta("slugLabel"),
      cell: (row) => (
        <div>
          <div className="font-medium text-fg">{row.slug}</div>
          <div className="tabular-mono text-[12px] text-fg-2">
            {row.app_name} · r{row.revision}
          </div>
        </div>
      ),
    },
    {
      key: "account",
      header: ta("m16Account"),
      cell: (row) => {
        const conn = connections.find((c) => c.id === row.connection_id);
        const ns = row.connection_namespace ?? conn?.namespace_prefix;
        const egress = row.connection_egress_mode ?? conn?.egress_mode;
        return (
          <div className="flex flex-col items-start gap-0.5" data-testid={`compute-dep-account-${row.id}`}>
            <span className="font-medium text-fg">{row.connection_name || conn?.name || row.connection_id}</span>
            <div className="flex flex-wrap items-center gap-1">
              {ns ? <Badge className="tabular-mono">{ns}</Badge> : null}
              {egress ? <Badge tone={egress === "proxy_required" ? "accent" : "neutral"}>{egress}</Badge> : null}
              {row.driver === "modal" && row.resource_namespace === "" ? <Badge tone="warning">{ta("m16LegacyNaming")}</Badge> : null}
            </div>
            {row.proxy_name ? <span className="tabular-mono text-[12px] text-fg-2">{row.proxy_name}</span> : null}
          </div>
        );
      },
    },
    {
      key: "lifecycle",
      header: ta("computeColLifecycle"),
      cell: (row) => {
        const phase = deploymentJobPhase(row, jobs);
        return (
          <div className="flex flex-col items-start gap-1">
            <StatusDot
              tone={phase === "needs_reconcile" ? "danger" : lifecycleTone(row.lifecycle_state)}
              label={row.lifecycle_state}
            />
            {phase === "running" ? (
              <span className="inline-flex items-center gap-1 text-[11px] text-fg-2">
                <Loader2 className="h-3 w-3 shrink-0 animate-spin" />
                <span>{ta("computeJobRunningHint")}</span>
              </span>
            ) : null}
            {phase === "needs_reconcile" ? (
              <>
                <Badge tone="warning">{ta("computeNeedsReconcileBadge")}</Badge>
                <span
                  className="max-w-[220px] truncate text-[11px] text-negative-fg"
                  title={row.last_error || ta("computeNeedsReconcileHint")}
                >
                  {row.last_error || ta("computeNeedsReconcileHint")}
                </span>
              </>
            ) : null}
            {row.lifecycle_state === "failed" && row.last_error ? (
              <span className="max-w-[220px] truncate text-[11px] text-negative-fg" title={row.last_error}>
                {row.last_error}
              </span>
            ) : null}
          </div>
        );
      },
    },
    {
      key: "billing",
      header: ta("billingDeploymentSpend"),
      cell: (row) => <span className="text-xs">{billingAllocation(ta, row.billing)}</span>,
    },
    {
      key: "scaledown",
      header: ta("scaledownTitle"),
      cell: (row) => row.scaledown_supports_hot_update ? (
        <div className="space-y-1">
          <ComputeScaledownSummary deployment={row} />
          <Button size="sm" variant="ghost" disabled={!enabled} onClick={() => onScaledown(row)}>
            {ta("scaledownEdit")}
          </Button>
        </div>
      ) : "—",
    },
    { key: "health", header: ta("colHealth"), cell: (row) => <Badge>{row.health_status}</Badge> },
    {
      key: "published",
      header: ta("computeColPublished"),
      cell: (row) => (
        <span className="tabular-mono text-[12px] text-fg-2">
          {row.published_model_id || "—"}
        </span>
      ),
    },
    {
      key: "actions",
      header: ta("actionsCol"),
      cell: (row) => {
        const busy = busyId === row.id || !enabled;
        const phase = deploymentJobPhase(row, jobs);
        const activeLease = phase === "running" && isJobLeaseActive(latestMutatingJob(row.id, jobs));
        return (
          <div className="flex flex-wrap items-center gap-1.5">
            <Button
              size="sm"
              variant="secondary"
              disabled={busy || !["draft", "failed"].includes(row.lifecycle_state)}
              onClick={() => onRunJob(row, "deploy", ta("computeDeployBtn"))}
            >
              <Play className="mr-1 h-3.5 w-3.5" />
              {ta("computeDeployBtn")}
            </Button>
            <Button
              size="sm"
              variant={phase === "needs_reconcile" ? "primary" : "secondary"}
              disabled={busy || activeLease}
              onClick={() => onRunJob(row, "reconcile", ta("computeReconcileBtn"))}
            >
              <RotateCcw className="mr-1 h-3.5 w-3.5" />
              {ta("computeReconcileBtn")}
            </Button>
            <Button size="sm" variant="secondary" disabled={busy || !row.base_url} onClick={() => onHealth(row)}>
              <Activity className="mr-1 h-3.5 w-3.5" />
              {ta("computeHealthBtn")}
            </Button>
            {inventory?.builds[row.artifact_id] && (
              <Button
                size="sm"
                disabled={busy || (row.lifecycle_state !== "healthy" && row.health_status !== "control_ready")}
                onClick={() => onTrial(row)}
              >
                {ta("wlTrial")}
              </Button>
            )}
            <Button
              size="sm"
              variant="primary"
              disabled={busy || row.health_status !== "healthy" || !["healthy", "published"].includes(row.lifecycle_state)}
              onClick={() => onPublish(row)}
            >
              <Upload className="mr-1 h-3.5 w-3.5" />
              {ta("computePublishBtn")}
            </Button>
            <Button
              size="sm"
              variant="secondary"
              disabled={
                busy ||
                activeLease ||
                (!row.remote_app_id && !row.lease_id) ||
                row.lifecycle_state === "stopped"
              }
              onClick={() => onRunJob(row, "drain-stop", ta("computeDrainStopBtn"))}
            >
              <Square className="mr-1 h-3.5 w-3.5" />
              {ta("computeDrainStopBtn")}
            </Button>
            <Button size="sm" variant="ghost" onClick={() => onInspect(row)}>
              <FileText className="mr-1 h-3.5 w-3.5" />
              {ta("computeInspectBtn")}
            </Button>
            {onDelete && row.lifecycle_state === "stopped" ? (
              <Button
                size="sm"
                variant="danger"
                data-testid={`compute-delete-dep-${row.id}`}
                disabled={busyId === row.id || phase !== "idle"}
                onClick={() => onDelete(row)}
              >
                <Trash2 className="mr-1 h-3.5 w-3.5" />
                {ta("computeDeleteBtn")}
              </Button>
            ) : null}
          </div>
        );
      },
    },
  ];

  return <DataTable columns={columns} rows={deployments} rowKey={(r) => r.id} />;
}
