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
  Empty,
  Panel,
  PanelHeader,
  StatusDot,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  type ColumnDef,
  type SignalTone,
} from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { AdminPageHeader } from "./AdminPageHeader";
import { ComputeArtifactsPanel } from "./ComputeArtifactsPanel";
import { ComputeConnectionDrawer } from "./ComputeConnectionDrawer";
import {
  ComputeCreateDeploymentDrawer,
  ComputePublishDrawer,
} from "./ComputeDeployDrawer";
import { ComputeWorkloads, TrialDrawer } from "./ComputeWorkloads";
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
  WorkloadInventory,
} from "./types-compute";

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
  const [status, setStatus] = useState<ComputeStatusResponse>({ enabled: false, capabilities: [] });
  const [connections, setConnections] = useState<ComputeConnection[]>([]);
  const [inventory,setInventory]=useState<WorkloadInventory>();
  const [trial,setTrial]=useState<ComputeDeployment>();
  const [artifacts, setArtifacts] = useState<ComputeArtifact[]>([]);
  const [deployments, setDeployments] = useState<ComputeDeployment[]>([]);
  const [jobs, setJobs] = useState<ComputeJob[]>([]);
  const [proxies, setProxies] = useState<AdminProxy[]>([]);

  const [connDrawerOpen, setConnDrawerOpen] = useState(false);
  const [editingConn, setEditingConn] = useState<ComputeConnection | null>(null);
  const [createArtifactId, setCreateArtifactId] = useState<string | null>(null);
  const [publishTarget, setPublishTarget] = useState<ComputeDeployment | null>(null);
  const [inspectDep, setInspectDep] = useState<ComputeDeployment | null>(null);
  const [inspectRevs, setInspectRevs] = useState<ComputeRevision[]>([]);
  const [inspectJobs, setInspectJobs] = useState<ComputeJob[]>([]);
  const [busyId, setBusyId] = useState("");
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");

  const loadAll = useCallback(async () => {
    try {
      const [stRes, cRes, aRes, dRes, jRes, pRes, inv] = await Promise.all([
        apiRequest<ComputeStatusResponse>("/api/v1/admin/compute/status"),
        apiRequest<{ data: ComputeConnection[] }>("/api/v1/admin/compute/connections"),
        apiRequest<{ data: ComputeArtifact[] }>("/api/v1/admin/compute/artifacts"),
        apiRequest<{ data: ComputeDeployment[] }>("/api/v1/admin/compute/deployments"),
        apiRequest<{ data: ComputeJob[] }>("/api/v1/admin/compute/jobs?limit=50"),
        apiRequest<{ data: AdminProxy[] }>("/api/v1/admin/proxies"),
        apiRequest<WorkloadInventory>("/api/v1/admin/compute/workloads"),
      ]);
      setStatus(stRes);
      setConnections(cRes.data ?? []);
      setInventory(inv);
      setArtifacts((aRes.data ?? []).map(a=>({...a,build:inv.builds[a.id]})));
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

  function runJob(row: ComputeDeployment, action: "deploy" | "drain-stop" | "reconcile", label: string) {
    return runAction(row.id, async () => {
      const path = `/api/v1/admin/compute/deployments/${encodeURIComponent(row.id)}/${action}`;
      const { job } = await apiRequest<{ job: ComputeJob }>(path, {
        method: "POST",
        body: { idempotency_key: `${action}:${row.id}:r${row.revision}:${Date.now()}` },
      });
      if (job.status !== "succeeded") {
        throw new ApiError(409, "unconfirmed", ta("computeUnconfirmed"));
      }
      return label;
    });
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
              disabled={busy || !status.enabled || !["draft", "failed"].includes(row.lifecycle_state)}
              onClick={() => runJob(row, "deploy", ta("computeDeployBtn"))}
            >
              <Play className="mr-1 h-3.5 w-3.5" />
              {ta("computeDeployBtn")}
            </Button>
            <Button
              size="sm"
              variant="secondary"
              disabled={busy || !status.enabled}
              onClick={() => runJob(row, "reconcile", ta("computeReconcileBtn"))}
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
            {inventory?.builds[row.artifact_id] && (
              <Button size="sm" disabled={busy || !status.enabled || (row.lifecycle_state!=="healthy" && row.health_status!=="control_ready")} onClick={()=>setTrial(row)}>{ta("wlTrial")}</Button>
            )}
            <Button
              size="sm"
              variant="primary"
              disabled={busy || !status.enabled || row.health_status !== "healthy" || !["healthy", "published"].includes(row.lifecycle_state)}
              onClick={() => setPublishTarget(row)}
            >
              <Upload className="mr-1 h-3.5 w-3.5" />
              {ta("computePublishBtn")}
            </Button>
            <Button
              size="sm"
              variant="secondary"
              disabled={busy || !status.enabled || (!row.remote_app_id && !row.lease_id) || row.lifecycle_state === "stopped"}
              onClick={() => runJob(row, "drain-stop", ta("computeDrainStopBtn"))}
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
    <div className="w-full min-w-0 space-y-4 px-6 pt-3 pb-6">
      <div className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-2 sm:flex sm:flex-wrap">
        <div className="mr-auto flex flex-wrap items-center gap-3">
          <AdminPageHeader section="compute" />
          <StatusDot
            tone={status.enabled ? "healthy" : "neutral"}
            label={status.enabled ? ta("computeStatusEnabled") : ta("computeStatusDisabled")}
          />
        </div>
        <Button size="icon" aria-label={ta("refresh")} title={ta("refresh")} onClick={() => void loadAll()}>
          <RefreshCw className="h-4 w-4" />
        </Button>
        <div className="col-span-2 flex flex-wrap items-center gap-2">
          <Button
            onClick={() => {
              setEditingConn(null);
              setConnDrawerOpen(true);
            }}
          >
            {ta("computeNewConnection")}
          </Button>
          <Button variant="primary" onClick={() => setCreateArtifactId(artifacts[0]?.id ?? "")}>
            <Plus className="h-3.5 w-3.5" />
            <span>{ta("computeNewDeployment")}</span>
          </Button>
        </div>
      </div>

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

      <Tabs defaultValue="deployments">
        <TabsList aria-label={ta("managedCompute")}>
          <TabsTrigger value="deployments">{ta("computeTabDeployments")}</TabsTrigger>
          <TabsTrigger value="connections">{ta("computeTabConnections")}</TabsTrigger>
          <TabsTrigger value="workloads">{ta("wlTitle")}</TabsTrigger>
          <TabsTrigger value="jobs">{ta("computeTabJobsArtifacts")}</TabsTrigger>
        </TabsList>
        <TabsContent value="workloads">
          {inventory && <ComputeWorkloads inventory={inventory} enabled={status.enabled} connections={connections}
            deployments={deployments} reload={loadAll} create={setCreateArtifactId}/>}
        </TabsContent>
        <TabsContent value="deployments">
          {deployments.length ? (
            <DataTable columns={deploymentColumns} rows={deployments} rowKey={(r) => r.id} />
          ) : (
            <Empty className="py-10" description={ta("computeNoDeployments")} />
          )}
        </TabsContent>
        <TabsContent value="connections">
          {connections.length ? (
            <DataTable columns={connectionColumns} rows={connections} rowKey={(r) => r.id} />
          ) : (
            <Empty className="py-10" description={ta("computeNoConnections")} />
          )}
        </TabsContent>
        <TabsContent
          value="jobs"
          className="grid grid-cols-1 gap-4 xl:grid-cols-[min(38%,36rem)_minmax(0,1fr)]"
        >
          <ComputeArtifactsPanel artifacts={artifacts} onCreate={setCreateArtifactId} />
          <Panel className="min-w-0">
            <PanelHeader title={ta("computeJobsTitle")} />
            {jobs.length ? (
              <div className="p-4 md:p-5">
                <DataTable columns={jobColumns} rows={jobs} rowKey={(r) => r.id} framed={false} />
              </div>
            ) : (
              <Empty className="py-10" description={ta("computeNoJobs")} />
            )}
          </Panel>
        </TabsContent>
      </Tabs>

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

      {trial && <TrialDrawer deployment={trial}
        pendingJob={jobs.find((j) => j.deployment_id === trial.id && j.idempotency_key.startsWith("trial-") &&
          ["running","needs_reconcile"].includes(j.status))?.id}
        onClose={()=>{setTrial(undefined);void loadAll();}}/>}
      <ComputeCreateDeploymentDrawer
        deployments={deployments}
        inventory={inventory}
        open={createArtifactId !== null}
        initialArtifactId={createArtifactId}
        connections={connections}
        artifacts={artifacts}
        onClose={() => setCreateArtifactId(null)}
        onCreated={async () => {
          setCreateArtifactId(null);
          await loadAll();
        }}
      />

      <ComputePublishDrawer
        deployments={deployments}
        deployment={publishTarget}
        artifact={artifacts.find((a) => a.id === publishTarget?.artifact_id)}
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
