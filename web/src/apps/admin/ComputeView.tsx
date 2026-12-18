import {
  Activity,
  FileText,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  ShieldCheck,
  Square,
  Trash2,
  Upload,
} from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Panel,
  PanelHeader,
  StatusDot,
  type ColumnDef,
  type SignalTone,
} from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { AdminPageHeader } from "./AdminPageHeader";
import { ComputeConnectionDrawer } from "./ComputeConnectionDrawer";
import {
  ComputeCreateDeploymentDrawer,
  ComputePublishDrawer,
} from "./ComputeDeployDrawer";
import { ComputeJobDrawer } from "./ComputeJobDrawer";
import { useAdminText } from "./i18n";
import type { AdminProxy } from "./types";
import type {
  ComputeArtifact,
  ComputeConnection,
  ComputeDeployment,
  ComputeJob,
  ComputeRevision,
  ComputeStatusResponse,
} from "./types-compute";

type ComputeTab = "deployments" | "connections" | "jobs";

function lifecycleTone(state: string): SignalTone {
  switch (state) {
    case "published":
    case "healthy":
    case "succeeded":
    case "verified":
      return "healthy";
    case "deploying":
    case "deployed":
    case "draining":
    case "running":
    case "needs_reconcile":
      return "warning";
    case "failed":
    case "error":
      return "danger";
    default:
      return "neutral";
  }
}

export function ComputeView() {
  const ta = useAdminText();
  const [tab, setTab] = useState<ComputeTab>("deployments");
  const [status, setStatus] = useState<ComputeStatusResponse>({ enabled: false, capabilities: [] });
  const [connections, setConnections] = useState<ComputeConnection[]>([]);
  const [artifacts, setArtifacts] = useState<ComputeArtifact[]>([]);
  const [deployments, setDeployments] = useState<ComputeDeployment[]>([]);
  const [jobs, setJobs] = useState<ComputeJob[]>([]);
  const [proxies, setProxies] = useState<AdminProxy[]>([]);

  const [connDrawerOpen, setConnDrawerOpen] = useState(false);
  const [editingConn, setEditingConn] = useState<ComputeConnection | null>(null);
  const [createDepOpen, setCreateDepOpen] = useState(false);
  const [publishTarget, setPublishTarget] = useState<ComputeDeployment | null>(null);
  const [inspectDep, setInspectDep] = useState<ComputeDeployment | null>(null);
  const [inspectRevs, setInspectRevs] = useState<ComputeRevision[]>([]);
  const [inspectJobs, setInspectJobs] = useState<ComputeJob[]>([]);
  const [busyId, setBusyId] = useState("");
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");

  const loadAll = useCallback(async () => {
    try {
      const [stRes, cRes, aRes, dRes, jRes, pRes] = await Promise.all([
        apiRequest<ComputeStatusResponse>("/api/v1/admin/compute/status"),
        apiRequest<{ data: ComputeConnection[] }>("/api/v1/admin/compute/connections"),
        apiRequest<{ data: ComputeArtifact[] }>("/api/v1/admin/compute/artifacts"),
        apiRequest<{ data: ComputeDeployment[] }>("/api/v1/admin/compute/deployments"),
        apiRequest<{ data: ComputeJob[] }>("/api/v1/admin/compute/jobs?limit=50"),
        apiRequest<{ data: AdminProxy[] }>("/api/v1/admin/proxies"),
      ]);
      setStatus(stRes);
      setConnections(cRes.data ?? []);
      setArtifacts(aRes.data ?? []);
      setDeployments(dRes.data ?? []);
      setJobs(jRes.data ?? []);
      setProxies(pRes.data ?? []);
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("computeActionFailed"));
    }
  }, [ta]);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  async function runAction(id: string, fn: () => Promise<string>) {
    setBusyId(id);
    setErrMsg("");
    setMsg("");
    try {
      const detail = await fn();
      setMsg(ta("computeActionSucceeded").replace("{detail}", detail));
      await loadAll();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("computeActionFailed"));
      await loadAll();
    } finally {
      setBusyId("");
    }
  }

  async function openInspect(dep: ComputeDeployment) {
    setInspectDep(dep);
    try {
      const detail = await apiRequest<{
        deployment: ComputeDeployment;
        revisions: ComputeRevision[];
        jobs: ComputeJob[];
      }>(`/api/v1/admin/compute/deployments/${encodeURIComponent(dep.id)}`);
      setInspectDep(detail.deployment);
      setInspectRevs(detail.revisions ?? []);
      setInspectJobs(detail.jobs ?? []);
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("computeActionFailed"));
    }
  }

  const deploymentColumns: ColumnDef<ComputeDeployment>[] = [
    {
      key: "slug",
      header: ta("slugLabel"),
      cell: (row) => (
        <div>
          <div className="font-medium text-arco-text-1">{row.slug}</div>
          <div className="tabular-mono text-[12px] text-arco-text-3">
            {row.app_name} · r{row.revision}
          </div>
        </div>
      ),
    },
    {
      key: "lifecycle",
      header: ta("computeColLifecycle"),
      cell: (row) => <StatusDot tone={lifecycleTone(row.lifecycle_state)} label={row.lifecycle_state} />,
    },
    {
      key: "health",
      header: ta("colHealth"),
      cell: (row) => <Badge>{row.health_status}</Badge>,
    },
    {
      key: "published",
      header: ta("computeColPublished"),
      cell: (row) => (
        <span className="tabular-mono text-[12px] text-arco-text-2">
          {row.published_model_id || "—"}
        </span>
      ),
    },
    {
      key: "actions",
      header: ta("actionsCol"),
      cell: (row) => {
        const busy = busyId === row.id;
        return (
          <div className="flex flex-wrap items-center gap-1.5">
            <Button
              size="sm"
              variant="secondary"
              disabled={busy || !status.enabled}
              onClick={() =>
                runAction(row.id, async () => {
                  await apiRequest(`/api/v1/admin/compute/deployments/${encodeURIComponent(row.id)}/deploy`, {
                    method: "POST",
                    body: { idempotency_key: `deploy:${row.id}:r${row.revision}:${Date.now()}` },
                  });
                  return ta("computeDeployBtn");
                })
              }
            >
              <Play className="mr-1 h-3.5 w-3.5" />
              {ta("computeDeployBtn")}
            </Button>
            <Button
              size="sm"
              variant="secondary"
              disabled={busy || !status.enabled}
              onClick={() =>
                runAction(row.id, async () => {
                  await apiRequest(`/api/v1/admin/compute/deployments/${encodeURIComponent(row.id)}/reconcile`, {
                    method: "POST",
                    body: {},
                  });
                  return ta("computeReconcileBtn");
                })
              }
            >
              <RotateCcw className="mr-1 h-3.5 w-3.5" />
              {ta("computeReconcileBtn")}
            </Button>
            <Button
              size="sm"
              variant="secondary"
              disabled={busy || !status.enabled || !row.base_url}
              onClick={() =>
                runAction(row.id, async () => {
                  await apiRequest(`/api/v1/admin/compute/deployments/${encodeURIComponent(row.id)}/health`, {
                    method: "POST",
                    body: {},
                  });
                  return ta("computeHealthBtn");
                })
              }
            >
              <Activity className="mr-1 h-3.5 w-3.5" />
              {ta("computeHealthBtn")}
            </Button>
            <Button
              size="sm"
              variant="primary"
              disabled={busy || !status.enabled || row.health_status !== "healthy"}
              onClick={() => setPublishTarget(row)}
            >
              <Upload className="mr-1 h-3.5 w-3.5" />
              {ta("computePublishBtn")}
            </Button>
            <Button
              size="sm"
              variant="secondary"
              disabled={busy || !status.enabled}
              onClick={() =>
                runAction(row.id, async () => {
                  await apiRequest(`/api/v1/admin/compute/deployments/${encodeURIComponent(row.id)}/drain-stop`, {
                    method: "POST",
                    body: { idempotency_key: `stop:${row.id}:r${row.revision}:${Date.now()}` },
                  });
                  return ta("computeDrainStopBtn");
                })
              }
            >
              <Square className="mr-1 h-3.5 w-3.5" />
              {ta("computeDrainStopBtn")}
            </Button>
            <Button size="sm" variant="ghost" onClick={() => void openInspect(row)}>
              <FileText className="mr-1 h-3.5 w-3.5" />
              {ta("computeInspectBtn")}
            </Button>
          </div>
        );
      },
    },
  ];

  const connectionColumns: ColumnDef<ComputeConnection>[] = [
    {
      key: "name",
      header: ta("nameLabel"),
      cell: (row) => (
        <div>
          <div className="font-medium text-arco-text-1">{row.name}</div>
          <div className="tabular-mono text-[12px] text-arco-text-3">{row.id}</div>
        </div>
      ),
    },
    {
      key: "driver",
      header: ta("computeColDriver"),
      cell: (row) => <Badge>{row.driver}</Badge>,
    },
    {
      key: "egress",
      header: ta("computeColEgress"),
      cell: (row) => <span className="tabular-mono text-[12px]">{row.egress_mode}</span>,
    },
    {
      key: "status",
      header: ta("statusCol"),
      cell: (row) => <StatusDot tone={lifecycleTone(row.status)} label={row.status} />,
    },
    {
      key: "actions",
      header: ta("actionsCol"),
      cell: (row) => (
        <div className="flex items-center gap-1.5">
          <Button
            size="sm"
            variant="secondary"
            disabled={busyId === row.id || !status.enabled}
            onClick={() =>
              runAction(row.id, async () => {
                await apiRequest(`/api/v1/admin/compute/connections/${encodeURIComponent(row.id)}/verify`, {
                  method: "POST",
                  body: {},
                });
                return ta("computeConnectionVerified");
              })
            }
          >
            <ShieldCheck className="mr-1 h-3.5 w-3.5" />
            {busyId === row.id ? ta("computeVerifying") : ta("computeVerifyBtn")}
          </Button>
          <Button
            size="sm"
            variant="ghost"
            onClick={() => {
              setEditingConn(row);
              setConnDrawerOpen(true);
            }}
          >
            <Pencil className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="sm"
            variant="ghost"
            onClick={() =>
              runAction(row.id, async () => {
                await apiRequest(`/api/v1/admin/compute/connections/${encodeURIComponent(row.id)}`, {
                  method: "DELETE",
                });
                return ta("computeConnectionDeleted");
              })
            }
          >
            <Trash2 className="h-3.5 w-3.5" />
          </Button>
        </div>
      ),
    },
  ];

  const artifactColumns: ColumnDef<ComputeArtifact>[] = [
    {
      key: "name",
      header: ta("computeColArtifact"),
      cell: (row) => (
        <div>
          <div className="font-medium text-arco-text-1">{row.name}</div>
          <div className="tabular-mono text-[12px] text-arco-text-3">
            {row.id} · v{row.version}
          </div>
        </div>
      ),
    },
    { key: "driver", header: ta("computeColDriver"), cell: (row) => <Badge>{row.driver}</Badge> },
    { key: "modality", header: ta("modalityLabel"), cell: (row) => <Badge>{row.modality}</Badge> },
    {
      key: "sha",
      header: ta("computeColSha256"),
      cell: (row) => <span className="tabular-mono text-[12px] text-arco-text-3">{row.artifact_sha256.slice(0, 16)}…</span>,
    },
  ];

  const jobColumns: ColumnDef<ComputeJob>[] = [
    {
      key: "action",
      header: ta("computeColAction"),
      cell: (row) => (
        <div>
          <div className="tabular-mono text-[12px] text-arco-text-1">{row.action}</div>
          <div className="tabular-mono text-[12px] text-arco-text-3">{row.id}</div>
        </div>
      ),
    },
    {
      key: "status",
      header: ta("statusCol"),
      cell: (row) => <StatusDot tone={lifecycleTone(row.status)} label={row.status} />,
    },
    {
      key: "idem",
      header: ta("computeColIdempotency"),
      cell: (row) => <span className="tabular-mono text-[12px] text-arco-text-3">{row.idempotency_key}</span>,
    },
    {
      key: "error",
      header: ta("dashLastError"),
      cell: (row) => <span className="text-[12px] text-arco-text-2">{row.error_message || "—"}</span>,
    },
  ];

  return (
    <div className="space-y-4">
      <AdminPageHeader
        section="compute"
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <StatusDot
              tone={status.enabled ? "healthy" : "neutral"}
              label={status.enabled ? ta("computeStatusEnabled") : ta("computeStatusDisabled")}
            />
            <Button size="sm" variant="secondary" onClick={() => void loadAll()}>
              <RefreshCw className="mr-1.5 h-3.5 w-3.5" />
              {ta("refresh")}
            </Button>
            <Button
              size="sm"
              variant="secondary"
              onClick={() => {
                setEditingConn(null);
                setConnDrawerOpen(true);
              }}
            >
              <Plus className="mr-1.5 h-3.5 w-3.5" />
              {ta("computeNewConnection")}
            </Button>
            <Button size="sm" variant="primary" onClick={() => setCreateDepOpen(true)}>
              <Plus className="mr-1.5 h-3.5 w-3.5" />
              {ta("computeNewDeployment")}
            </Button>
          </div>
        }
      />

      {!status.enabled ? (
        <Panel className="bg-arco-fill-1 px-4 py-3 text-[13px] text-arco-text-2">
          {ta("computeDisabledBanner")}
        </Panel>
      ) : null}

      {msg ? (
        <div className="rounded-arco-medium border border-arco-border-1 bg-arco-fill-1 px-3 py-2 text-[13px] text-arco-text-1">
          {msg}
        </div>
      ) : null}
      {errMsg ? (
        <div className="rounded-arco-medium bg-arco-danger-light-1 px-3 py-2 text-[13px] text-arco-danger-6">
          {errMsg}
        </div>
      ) : null}

      <div className="flex w-fit items-center gap-1 rounded-arco-medium bg-arco-fill-2 p-1">
        {(
          [
            ["deployments", ta("computeTabDeployments")],
            ["connections", ta("computeTabConnections")],
            ["jobs", ta("computeTabJobsArtifacts")],
          ] as const
        ).map(([id, label]) => (
          <Button
            key={id}
            size="sm"
            variant={tab === id ? "secondary" : "ghost"}
            onClick={() => setTab(id)}
          >
            {label}
          </Button>
        ))}
      </div>

      {tab === "deployments" ? (
        <Panel>
          <PanelHeader title={ta("computeTabDeployments")} />
          <DataTable
            columns={deploymentColumns}
            rows={deployments}
            rowKey={(r) => r.id}
            emptyMessage={ta("computeNoDeployments")}
            framed={false}
          />
        </Panel>
      ) : tab === "connections" ? (
        <Panel>
          <PanelHeader title={ta("computeTabConnections")} />
          <DataTable
            columns={connectionColumns}
            rows={connections}
            rowKey={(r) => r.id}
            emptyMessage={ta("computeNoConnections")}
            framed={false}
          />
        </Panel>
      ) : (
        <div className="space-y-4">
          <Panel>
            <PanelHeader title={ta("computeArtifactsTitle")} />
            <DataTable
              columns={artifactColumns}
              rows={artifacts}
              rowKey={(r) => r.id}
              emptyMessage={ta("computeNoArtifacts")}
              framed={false}
            />
          </Panel>
          <Panel>
            <PanelHeader title={ta("computeJobsTitle")} />
            <DataTable
              columns={jobColumns}
              rows={jobs}
              rowKey={(r) => r.id}
              emptyMessage={ta("computeNoJobs")}
              framed={false}
            />
          </Panel>
        </div>
      )}

      <ComputeConnectionDrawer
        open={connDrawerOpen}
        editing={editingConn}
        proxies={proxies}
        onClose={() => {
          setConnDrawerOpen(false);
          setEditingConn(null);
        }}
        onSaved={async (name) => {
          setConnDrawerOpen(false);
          setEditingConn(null);
          setMsg(ta("computeConnectionSaved").replace("{name}", name));
          await loadAll();
        }}
      />

      <ComputeCreateDeploymentDrawer
        open={createDepOpen}
        connections={connections}
        artifacts={artifacts}
        onClose={() => setCreateDepOpen(false)}
        onCreated={async () => {
          setCreateDepOpen(false);
          await loadAll();
        }}
      />

      <ComputePublishDrawer
        deployment={publishTarget}
        onClose={() => setPublishTarget(null)}
        onPublished={async (modelId) => {
          setPublishTarget(null);
          setMsg(ta("computeActionSucceeded").replace("{detail}", modelId));
          await loadAll();
        }}
      />

      <ComputeJobDrawer
        open={Boolean(inspectDep)}
        deployment={inspectDep}
        revisions={inspectRevs}
        jobs={inspectJobs}
        onClose={() => setInspectDep(null)}
      />
    </div>
  );
}
