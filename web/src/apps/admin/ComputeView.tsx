import { Plus, RefreshCw } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import {
  Button,
  DataTable,
  EmptyState,
  Modal,
  Panel,
  PanelHeader,
  StatusDot,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  type ColumnDef,
} from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { AdminPageHeader } from "./AdminPageHeader";
import { ComputeBillingDrawer } from "./ComputeBillingDrawer";
import { billingBasis, billingTotal } from "./computeBilling";
import { ComputeArtifactsPanel } from "./ComputeArtifactsPanel";
import { ComputeConnectionDrawer } from "./ComputeConnectionDrawer";
import { ComputeConnectionsTable } from "./ComputeConnectionsTable";
import { ComputeCreateDeploymentDrawer } from "./ComputeDeployDrawer";
import { ComputePublishDrawer } from "./ComputePublishDrawer";
import { ComputeDeploymentsTable, type DeploymentJobAction } from "./ComputeDeploymentsTable";
import { ComputeWorkloads, TrialDrawer } from "./ComputeWorkloads";
import { ComputeScaledownDrawer } from "./ComputeScaledownDrawer";
import { ComputeJobDrawer } from "./ComputeJobDrawer";
import { hasActiveComputeWork, ipCollision, lifecycleTone } from "./computeOwnership";
import { useAdminText } from "./i18n";
import type { AdminProxy } from "./types";
import type {
  ComputeArtifact,
  ComputeBillingOverview,
  ComputeConnection,
  ComputeDeployment,
  ComputeJob,
  ComputeRevision,
  ComputeStatusResponse,
  WorkloadInventory,
} from "./types-compute";

export function ComputeView() {
  const ta = useAdminText();
  const [status, setStatus] = useState<ComputeStatusResponse>({ enabled: false, capabilities: [] });
  const [billing, setBilling] = useState<ComputeBillingOverview>();
  const [billingConnection, setBillingConnection] = useState<ComputeConnection>();
  const [billingLoadFailed, setBillingLoadFailed] = useState(false);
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
  const [deleteTarget, setDeleteTarget] = useState<ComputeDeployment | null>(null);
  const [scaledownTarget, setScaledownTarget] = useState<ComputeDeployment>();
  const [inspectDep, setInspectDep] = useState<ComputeDeployment | null>(null);
  const [inspectRevs, setInspectRevs] = useState<ComputeRevision[]>([]);
  const [inspectJobs, setInspectJobs] = useState<ComputeJob[]>([]);
  const [busyId, setBusyId] = useState("");
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [warnMsg, setWarnMsg] = useState("");
  const inspectDepIdRef = useRef<string | null>(null);
  const pollInFlightRef = useRef(false);

  useEffect(() => {
    inspectDepIdRef.current = inspectDep?.id ?? null;
  }, [inspectDep?.id]);

  const loadAll = useCallback(async () => {
    try {
      const [stRes, cRes, aRes, dRes, jRes, pRes, inv, bill] = await Promise.all([
        apiRequest<ComputeStatusResponse>("/api/v1/admin/compute/status"),
        apiRequest<{ data: ComputeConnection[] }>("/api/v1/admin/compute/connections"),
        apiRequest<{ data: ComputeArtifact[] }>("/api/v1/admin/compute/artifacts"),
        apiRequest<{ data: ComputeDeployment[] }>("/api/v1/admin/compute/deployments"),
        apiRequest<{ data: ComputeJob[] }>("/api/v1/admin/compute/jobs?limit=50"),
        apiRequest<{ data: AdminProxy[] }>("/api/v1/admin/proxies"),
        apiRequest<WorkloadInventory>("/api/v1/admin/compute/workloads"),
        apiRequest<ComputeBillingOverview>("/api/v1/admin/compute/billing").catch(() => undefined),
      ]);
      setStatus(stRes);
      setConnections(cRes.data ?? []);
      setInventory(inv);
      setBilling(bill);
      setBillingLoadFailed(!bill);
      setArtifacts((aRes.data ?? []).map(a=>({...a,build:inv.builds[a.id]})));
      setDeployments(dRes.data ?? []);
      setJobs(jRes.data ?? []);
      setProxies(pRes.data ?? []);
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("computeActionFailed"));
    }
  }, [ta]);

  const refreshProgress = useCallback(async () => {
    if (pollInFlightRef.current) return;
    pollInFlightRef.current = true;
    try {
      const openDepId = inspectDepIdRef.current;
      const [dRes, jRes, detail] = await Promise.all([
        apiRequest<{ data: ComputeDeployment[] }>("/api/v1/admin/compute/deployments"),
        apiRequest<{ data: ComputeJob[] }>("/api/v1/admin/compute/jobs?limit=50"),
        openDepId
          ? apiRequest<{
              deployment: ComputeDeployment;
              revisions: ComputeRevision[];
              jobs: ComputeJob[];
            }>(`/api/v1/admin/compute/deployments/${encodeURIComponent(openDepId)}`).catch(() => null)
          : Promise.resolve(null),
      ]);
      setDeployments(dRes.data ?? []);
      setJobs(jRes.data ?? []);
      if (detail && inspectDepIdRef.current === openDepId) {
        setInspectDep(detail.deployment);
        setInspectRevs(detail.revisions ?? []);
        setInspectJobs(detail.jobs ?? []);
      }
    } catch {
      // Transient polling errors should not disrupt active view state; next tick retries.
    } finally {
      pollInFlightRef.current = false;
    }
  }, []);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  const activeWork = hasActiveComputeWork(deployments, jobs);
  useEffect(() => {
    if (!activeWork) return;
    const timer = window.setInterval(() => {
      if (!document.hidden) {
        void refreshProgress();
      }
    }, 3000);
    const onVisible = () => {
      if (!document.hidden) {
        void refreshProgress();
      }
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [activeWork, refreshProgress]);

  async function runAction(id: string, fn: () => Promise<string>, rawMessage = false) {
    setBusyId(id);
    setErrMsg("");
    setMsg("");
    setWarnMsg("");
    try {
      const detail = await fn();
      setMsg(rawMessage ? detail : ta("computeActionSucceeded").replace("{detail}", detail));
      await loadAll();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("computeActionFailed"));
      await loadAll();
    } finally {
      setBusyId("");
    }
  }

  function runJob(row: ComputeDeployment, action: DeploymentJobAction, label: string) {
    return runAction(
      row.id,
      async () => {
        const path = `/api/v1/admin/compute/deployments/${encodeURIComponent(row.id)}/${action}`;
        const { job } = await apiRequest<{ job: ComputeJob }>(path, {
          method: "POST",
          body: { idempotency_key: `${action}:${row.id}:r${row.revision}:${Date.now()}` },
        });
        if (job.status === "running" || job.status === "queued") {
          return action === "deploy"
            ? ta("computeDeployStarted")
            : action === "drain-stop"
              ? ta("computeDrainStopStarted")
              : ta("computeActionSucceeded").replace("{detail}", label);
        }
        if (job.status !== "succeeded") {
          throw new ApiError(409, "unconfirmed", ta("computeUnconfirmed"));
        }
        return ta("computeActionSucceeded").replace("{detail}", label);
      },
      true,
    );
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

  function verifyConnection(row: ComputeConnection) {
    return runAction(row.id, async () => {
      const { job } = await apiRequest<{ job: ComputeJob }>(
        `/api/v1/admin/compute/connections/${encodeURIComponent(row.id)}/verify`,
        { method: "POST", body: {} },
      );
      const hit = ipCollision(job);
      if (hit) {
        setWarnMsg(ta("m16IpCollision").replace("{ip}", hit.egress_ip).replace("{accounts}", hit.accounts.map((a) => a.name).join(", ")));
      }
      return ta("computeConnectionVerified");
    });
  }

  const jobColumns: ColumnDef<ComputeJob>[] = [
    {
      key: "action",
      header: ta("computeColAction"),
      cell: (row) => (
        <div>
          <div className="tabular-mono text-[12px] text-fg">{row.action}</div>
          <div className="tabular-mono text-[12px] text-fg-2">{row.id}</div>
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
      cell: (row) => <span className="tabular-mono text-[12px] text-fg-2">{row.idempotency_key}</span>,
    },
    {
      key: "error",
      header: ta("dashLastError"),
      cell: (row) => <span className="text-[12px] text-fg-2">{row.error_message || "—"}</span>,
    },
  ];

  return (
    <div className="w-full min-w-0 space-y-6 px-6 pt-3 pb-6">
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
          <Button variant="primary" onClick={() => setCreateArtifactId("")}>
            <Plus className="h-3.5 w-3.5" />
            <span>{ta("computeNewDeployment")}</span>
          </Button>
        </div>
      </div>

      {!status.enabled ? (
        <Panel className="bg-surface px-4 py-3 text-[13px] text-fg-2">
          {ta("computeDisabledBanner")}
        </Panel>
      ) : null}

      {msg ? (
        <div className="rounded-md border border-border bg-surface px-3 py-2 text-[13px] text-fg">
          {msg}
        </div>
      ) : null}
      {errMsg ? (
        <div className="rounded-md bg-negative-bg px-3 py-2 text-[13px] text-negative-fg">
          {errMsg}
        </div>
      ) : null}

      {warnMsg ? (
        <div role="alert" data-testid="compute-ip-collision" className="rounded-md bg-warning-bg px-3 py-2 text-[13px] text-warning-fg">
          {warnMsg}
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
            deployments={deployments} leaseBilling={billing?.leases ?? {}} reload={loadAll} create={setCreateArtifactId}/>}
        </TabsContent>
        <TabsContent value="deployments">
          {deployments.length ? (
            <ComputeDeploymentsTable
              deployments={deployments}
              connections={connections}
              jobs={jobs}
              inventory={inventory}
              busyId={busyId}
              enabled={status.enabled}
              onRunJob={(row, action, label) => void runJob(row, action, label)}
              onHealth={(row) =>
                void runAction(row.id, async () => {
                  await apiRequest(`/api/v1/admin/compute/deployments/${encodeURIComponent(row.id)}/health`, {
                    method: "POST",
                    body: {},
                  });
                  return ta("computeHealthBtn");
                })
              }
              onTrial={setTrial}
              onPublish={setPublishTarget}
              onScaledown={setScaledownTarget}
              onInspect={(row) => void openInspect(row)}
              onDelete={setDeleteTarget}
            />
          ) : (
            <EmptyState className="py-10" title={ta("computeNoDeployments")} />
          )}
        </TabsContent>
        <TabsContent value="connections">
          {billingLoadFailed && <p role="status">{ta("billingReadFailed")}</p>}
          {billing && billing.accounts.length > 0 && <section className="mb-4 rounded-md border border-border p-3 text-sm">
            <h3 className="mb-1 font-medium">{ta("billingAccounts")}</h3>
            <p className="text-fg-2">{ta("billingSeparate")}</p>
            <ul className="mt-2 space-y-1" data-testid="compute-billing-accounts">
              {billing.accounts.map((bill) => bill.summary && <li key={bill.driver + ":" + bill.billing_account_id} className="break-all">
                {bill.driver} · {bill.billing_account_id} · {billingTotal(bill.summary)} {bill.summary.currency} · {ta(billingBasis(bill.summary))}
              </li>)}
            </ul>
          </section>}
          {connections.length ? (
            <ComputeConnectionsTable
              connections={connections}
              busyId={busyId}
              enabled={status.enabled}
              onBilling={setBillingConnection}
              onVerify={(row) => void verifyConnection(row)}
              onEdit={(row) => {
                setEditingConn(row);
                setConnDrawerOpen(true);
              }}
              onDelete={(row) =>
                void runAction(row.id, async () => {
                  await apiRequest(`/api/v1/admin/compute/connections/${encodeURIComponent(row.id)}`, {
                    method: "DELETE",
                  });
                  return ta("computeConnectionDeleted");
                })
              }
            />
          ) : (
            <EmptyState className="py-10" title={ta("computeNoConnections")} />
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
              <EmptyState className="py-10" title={ta("computeNoJobs")} />
            )}
          </Panel>
        </TabsContent>
      </Tabs>

      {billingConnection && <ComputeBillingDrawer key={billingConnection.id} connection={billingConnection}
        enabled={status.enabled} onClose={() => setBillingConnection(undefined)} onSynced={loadAll} />}
      <ComputeConnectionDrawer
        open={connDrawerOpen}
        editing={editingConn}
        proxies={proxies}
        onClose={() => {
          setConnDrawerOpen(false);
          setEditingConn(null);
        }}
        onPersisted={loadAll}
        onSaved={async (name, verified) => {
          setConnDrawerOpen(false);
          setEditingConn(null);
          setMsg(ta(verified ? "modalSavedVerified" : "computeConnectionSaved").replace("{name}", name));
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

      {publishTarget && <ComputePublishDrawer
        key={publishTarget.id}
        deployments={deployments}
        deployment={publishTarget}
        artifact={artifacts.find((a) => a.id === publishTarget?.artifact_id)}
        onClose={() => setPublishTarget(null)}
        onPublished={async (modelId) => {
          setPublishTarget(null);
          setMsg(ta("computeActionSucceeded").replace("{detail}", modelId));
          await loadAll();
        }}
      />}

      {scaledownTarget && <ComputeScaledownDrawer
        key={scaledownTarget.id}
        deployment={scaledownTarget}
        enabled={status.enabled}
        onClose={() => setScaledownTarget(undefined)}
        onChange={(updated) => {
          setDeployments((rows) => rows.map((row) => row.id === updated.id ? { ...row, ...updated } : row));
          setScaledownTarget((row) => row?.id === updated.id ? { ...row, ...updated } : row);
        }}
      />}
      <ComputeJobDrawer
        open={Boolean(inspectDep)}
        deployment={inspectDep}
        revisions={inspectRevs}
        jobs={inspectJobs}
        onClose={() => setInspectDep(null)}
        onScaledown={(dep) => {
          setInspectDep(null);
          setScaledownTarget(dep);
        }}
      />
      <Modal
        open={Boolean(deleteTarget)}
        onOpenChange={(open) => {
          if (!open) setDeleteTarget(null);
        }}
        title={ta("computeDeleteTitle")}
        footer={
          deleteTarget ? (
            <>
              <Button variant="secondary" onClick={() => setDeleteTarget(null)}>
                {ta("cancel")}
              </Button>
              <Button
                variant="danger"
                data-testid="compute-delete-dep-confirm"
                loading={busyId === deleteTarget.id}
                onClick={() => {
                  const target = deleteTarget;
                  setDeleteTarget(null);
                  void runAction(
                    target.id,
                    async () => {
                      await apiRequest(`/api/v1/admin/compute/deployments/${encodeURIComponent(target.id)}`, {
                        method: "DELETE",
                      });
                      if (inspectDepIdRef.current === target.id) {
                        setInspectDep(null);
                      }
                      return ta("computeDeploymentDeleted");
                    },
                    true,
                  );
                }}
              >
                {ta("computeDeleteBtn")}
              </Button>
            </>
          ) : null
        }
      >
        {deleteTarget ? (
          <div className="space-y-2 text-[13px]">
            <p className="font-medium text-fg">
              {ta("computeDeleteConfirm")
                .replace("{slug}", deleteTarget.slug)
                .replace("{app}", deleteTarget.app_name)}
            </p>
            <p className="text-fg-2">{ta("computeDeleteHint")}</p>
          </div>
        ) : null}
      </Modal>
    </div>
  );
}
