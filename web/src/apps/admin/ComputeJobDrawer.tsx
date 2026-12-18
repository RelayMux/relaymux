import { Badge, Drawer } from "@/components/ui";
import { useAdminText } from "./i18n";
import type { ComputeDeployment, ComputeJob, ComputeRevision } from "./types-compute";

export function ComputeJobDrawer({
  open,
  deployment,
  revisions,
  jobs,
  onClose,
}: {
  open: boolean;
  deployment: ComputeDeployment | null;
  revisions: ComputeRevision[];
  jobs: ComputeJob[];
  onClose: () => void;
}) {
  const ta = useAdminText();

  return (
    <Drawer
      open={open}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
      title={ta("computeJobDrawerTitle")}
    >
      <div className="space-y-5">
        {deployment ? (
          <div className="space-y-1 rounded-arco-large bg-arco-fill-1 p-3 text-[12px]">
            <div className="font-medium text-arco-text-1">
              {deployment.slug} · <span className="tabular-mono">rev {deployment.revision}</span>
            </div>
            <div className="break-all tabular-mono text-arco-text-3">
              {deployment.base_url || deployment.app_name}
            </div>
          </div>
        ) : null}

        <div className="space-y-2">
          <h4 className="text-[13px] font-medium text-arco-text-1">{ta("computeRevisionsTitle")}</h4>
          {revisions.length === 0 ? (
            <p className="text-[12px] text-arco-text-3">{ta("noneValue")}</p>
          ) : (
            <div className="space-y-2">
              {revisions.map((rev) => (
                <div
                  key={rev.id}
                  className="flex items-center justify-between rounded-arco-medium border border-arco-border-1 px-3 py-2 text-[12px]"
                >
                  <div className="space-y-0.5">
                    <div className="tabular-mono text-arco-text-1">
                      rev {rev.revision} · {rev.app_name}
                    </div>
                    <div className="tabular-mono text-arco-text-3">{rev.base_url || "—"}</div>
                  </div>
                  <Badge>{rev.state}</Badge>
                </div>
              ))}
            </div>
          )}
        </div>

        <div className="space-y-2">
          <h4 className="text-[13px] font-medium text-arco-text-1">{ta("computeJobsTitle")}</h4>
          {jobs.length === 0 ? (
            <p className="text-[12px] text-arco-text-3">{ta("computeNoJobs")}</p>
          ) : (
            <div className="space-y-3">
              {jobs.map((job) => (
                <div
                  key={job.id}
                  className="space-y-2 rounded-arco-medium border border-arco-border-1 p-3"
                >
                  <div className="flex items-center justify-between gap-2 text-[12px]">
                    <span className="tabular-mono text-arco-text-1">
                      {job.action} · {job.id}
                    </span>
                    <Badge>{job.status}</Badge>
                  </div>
                  {job.error_message ? (
                    <div className="text-[12px] text-arco-danger-6">{job.error_message}</div>
                  ) : null}
                  <pre className="max-h-48 overflow-auto whitespace-pre-wrap rounded-arco-medium bg-arco-fill-1 p-2 tabular-mono text-[12px] text-arco-text-2">
                    {job.sanitized_log || ta("computeLogEmpty")}
                  </pre>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </Drawer>
  );
}
