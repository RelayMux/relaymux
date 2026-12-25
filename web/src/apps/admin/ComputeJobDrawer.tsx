import { Badge, Button, Drawer } from "@/components/ui";
import { ComputeScaledownSummary } from "./ComputeScaledownDrawer";
import { useAdminText } from "./i18n";
import type { ComputeDeployment, ComputeJob, ComputeRevision } from "./types-compute";

export function ComputeJobDrawer({
  open,
  deployment,
  revisions,
  jobs,
  onClose,
  onScaledown,
}: {
  open: boolean;
  deployment: ComputeDeployment | null;
  revisions: ComputeRevision[];
  jobs: ComputeJob[];
  onClose: () => void;
  onScaledown: (deployment: ComputeDeployment) => void;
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
          <div className="space-y-1 rounded-xl bg-surface p-3 text-[12px]">
            <div className="font-medium text-fg">
              {deployment.slug} · <span className="tabular-mono">rev {deployment.revision}</span>
            </div>
            <div className="break-all tabular-mono text-fg-2">
              {deployment.base_url || deployment.app_name}
            </div>
            {deployment.scaledown_supports_hot_update && (
              <div className="pt-2">
                <div className="mb-1 font-medium">{ta("scaledownTitle")}</div>
                <ComputeScaledownSummary deployment={deployment} />
                <Button size="sm" variant="ghost" onClick={() => onScaledown(deployment)}>
                  {ta("scaledownEdit")}
                </Button>
              </div>
            )}
          </div>
        ) : null}

        <div className="space-y-2">
          <h4 className="text-[13px] font-medium text-fg">{ta("computeRevisionsTitle")}</h4>
          {revisions.length === 0 ? (
            <p className="text-[12px] text-fg-2">{ta("noneValue")}</p>
          ) : (
            <div className="space-y-2">
              {revisions.map((rev) => (
                <div
                  key={rev.id}
                  className="flex items-center justify-between rounded-md border border-border px-3 py-2 text-[12px]"
                >
                  <div className="space-y-0.5">
                    <div className="tabular-mono text-fg">
                      rev {rev.revision} · {rev.app_name}
                    </div>
                    <div className="tabular-mono text-fg-2">{rev.base_url || "—"}</div>
                  </div>
                  <Badge>{rev.state}</Badge>
                </div>
              ))}
            </div>
          )}
        </div>

        <div className="space-y-2">
          <h4 className="text-[13px] font-medium text-fg">{ta("computeJobsTitle")}</h4>
          {jobs.length === 0 ? (
            <p className="text-[12px] text-fg-2">{ta("computeNoJobs")}</p>
          ) : (
            <div className="space-y-3">
              {jobs.map((job) => (
                <div
                  key={job.id}
                  className="space-y-2 rounded-md border border-border p-3"
                >
                  <div className="flex items-center justify-between gap-2 text-[12px]">
                    <span className="tabular-mono text-fg">
                      {job.action} · {job.id}
                    </span>
                    <Badge>{job.status}</Badge>
                  </div>
                  {job.error_message ? (
                    <div className="text-[12px] text-negative-fg">{job.error_message}</div>
                  ) : null}
                  <pre className="max-h-48 overflow-auto whitespace-pre-wrap rounded-md bg-surface p-2 tabular-mono text-[12px] text-fg-2">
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
