import { Badge, Button, CodeBlock, Drawer, Panel, PanelHeader } from "@/components/ui";
import { adminModalityLabel } from "./adminEnums";
import { useAdminCatalogText } from "./catalogText";
import { useAdminText, type AdminMessageKey } from "./i18n";
import type { AdminAsyncTask } from "./types";

export type AdminTaskWithDuration = AdminAsyncTask & { duration_ms?: number };

const TASK_STATUS_KEY: Record<string, AdminMessageKey> = {
  queued: "taskStatusQueued",
  submitting: "taskStatusSubmitting",
  in_progress: "taskStatusInProgress",
  completed: "taskStatusCompleted",
  failed: "taskStatusFailed",
  cancelled: "taskStatusCancelled",
};

function prettyJSON(raw: string | undefined, emptyLabel: string): string {
  if (!raw) return emptyLabel;
  try {
    return JSON.stringify(JSON.parse(raw), null, 2);
  } catch {
    return raw;
  }
}

function MetaRow({ label, value, mono = true }: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="flex items-baseline justify-between gap-3 border-b border-arco-border-2 py-2 text-[14px] last:border-b-0">
      <span className="shrink-0 text-arco-text-2">{label}</span>
      <span className={mono ? "min-w-0 truncate text-right text-arco-text-1 tabular-mono" : "min-w-0 truncate text-right text-arco-text-1"}>
        {value || "--"}
      </span>
    </div>
  );
}

export function TaskDetailDrawer({
  task,
  cancelling,
  onClose,
  onCancel,
}: {
  task: AdminTaskWithDuration | null;
  cancelling: boolean;
  onClose: () => void;
  onCancel: (id: string) => Promise<void>;
}) {
  const ta = useAdminText();
  const tc = useAdminCatalogText();
  const cancellable =
    task !== null &&
    (task.status === "queued" || task.status === "submitting" || task.status === "in_progress");
  const statusKey = task ? TASK_STATUS_KEY[task.status] : undefined;

  return (
    <Drawer
      open={Boolean(task)}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={task ? `${ta("taskDetailTitle")} ${task.id}` : ta("taskDetailTitle")}
      subtitle={task ? `${task.model_id} · ${task.plugin_id}` : undefined}
      footer={
        cancellable && task ? (
          <Button variant="danger" disabled={cancelling} onClick={() => void onCancel(task.id)}>
            {cancelling ? ta("taskCancelling") : ta("taskCancelBtn")}
          </Button>
        ) : undefined
      }
    >
      {task ? (
        <div className="space-y-5">
          <Panel>
            <PanelHeader
              title={ta("taskMetadataTitle")}
              action={
                <Badge tone={task.status === "completed" ? "healthy" : task.status === "failed" ? "danger" : task.status === "cancelled" ? "neutral" : "accent"}>
                  {statusKey ? ta(statusKey) : task.status}
                </Badge>
              }
            />
            <div className="px-4 py-2 md:px-5">
              <MetaRow label={ta("taskColId")} value={task.id} />
              <MetaRow label={ta("logsColRequestId")} value={task.request_id} />
              <MetaRow label={ta("logsUserId")} value={task.user_id} />
              <MetaRow label={ta("logsModelId")} value={task.model_id} />
              <MetaRow label={ta("pluginIdLabel")} value={task.plugin_id} />
              <MetaRow label={ta("pluginModality")} value={adminModalityLabel(ta, task.modality)} mono={false} />
              <MetaRow label={ta("taskProviderRoute")} value={`${task.provider_id || "--"} / ${task.route_id || "--"}`} />
              <MetaRow label={ta("endpointLabel")} value={task.endpoint || "--"} />
              <MetaRow label={ta("taskUpstreamId")} value={task.upstream_task_id || "--"} />
              <MetaRow label={ta("taskPollAttempts")} value={String(task.poll_attempts)} />
              <MetaRow label={tc("catalogTaskDuration")} value={`${task.duration_ms ?? 0}ms`} />
              <MetaRow label={ta("createdAtLabel")} value={new Date(task.created_at).toLocaleString()} mono={false} />
              <MetaRow label={ta("updatedAtLabel")} value={new Date(task.updated_at).toLocaleString()} mono={false} />
              <MetaRow label={ta("completedAtLabel")} value={task.completed_at ? new Date(task.completed_at).toLocaleString() : "--"} mono={false} />
              <MetaRow label={ta("logsErrorCode")} value={task.error_code || "--"} />
              <MetaRow label={ta("taskErrorMessage")} value={task.error_message || "--"} mono={false} />
            </div>
          </Panel>

          <section>
            <h3 className="mb-2 text-[14px] font-semibold text-arco-text-1">{ta("taskRequestJson")}</h3>
            <CodeBlock code={prettyJSON(task.request_json, ta("taskEmptyJson"))} copyLabel={ta("copyJsonLabel")} copiedLabel={ta("copiedLabel")} />
          </section>
          <section>
            <h3 className="mb-2 text-[14px] font-semibold text-arco-text-1">{ta("taskResultJson")}</h3>
            <CodeBlock code={prettyJSON(task.result_json, ta("taskEmptyJson"))} copyLabel={ta("copyJsonLabel")} copiedLabel={ta("copiedLabel")} />
          </section>
        </div>
      ) : null}
    </Drawer>
  );
}
