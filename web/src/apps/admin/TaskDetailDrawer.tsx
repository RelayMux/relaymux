import { Badge, Button, CodeBlock, Drawer, Panel } from "@/components/ui";
import type { AdminAsyncTask } from "./types";

function prettyJSON(raw?: string): string {
  if (!raw) return "(empty)";
  try {
    return JSON.stringify(JSON.parse(raw), null, 2);
  } catch {
    return raw;
  }
}

function MetaRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex items-baseline justify-between gap-3 border-b border-hairline py-1.5 text-[12px] last:border-b-0">
      <span className="shrink-0 text-secondary">{label}</span>
      <span className="min-w-0 truncate text-right text-primary tabular-mono">{value || "--"}</span>
    </div>
  );
}

export function TaskDetailDrawer({
  task,
  cancelling,
  onClose,
  onCancel,
}: {
  task: AdminAsyncTask | null;
  cancelling: boolean;
  onClose: () => void;
  onCancel: (id: string) => Promise<void>;
}) {
  const cancellable =
    task !== null &&
    (task.status === "queued" || task.status === "submitting" || task.status === "in_progress");

  return (
    <Drawer
      open={Boolean(task)}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={task ? `Async Task ${task.id}` : "Async Task"}
      subtitle={task ? `${task.model_id} · ${task.plugin_id}` : undefined}
      footer={
        cancellable && task ? (
          <Button variant="danger" disabled={cancelling} onClick={() => void onCancel(task.id)}>
            {cancelling ? "Cancelling..." : "Cancel Task"}
          </Button>
        ) : undefined
      }
    >
      {task ? (
        <div className="space-y-4">
          <Panel className="p-3">
            <div className="mb-1 flex items-center justify-between gap-2">
              <span className="text-[12px] font-medium text-primary">Task Metadata</span>
              <Badge tone={task.status === "completed" ? "healthy" : task.status === "failed" ? "danger" : task.status === "cancelled" ? "neutral" : "accent"}>
                {task.status}
              </Badge>
            </div>
            <MetaRow label="Task ID" value={task.id} />
            <MetaRow label="Request ID" value={task.request_id} />
            <MetaRow label="User ID" value={task.user_id} />
            <MetaRow label="Model ID" value={task.model_id} />
            <MetaRow label="Plugin ID" value={task.plugin_id} />
            <MetaRow label="Modality" value={task.modality} />
            <MetaRow label="Provider / Route" value={`${task.provider_id || "--"} / ${task.route_id || "--"}`} />
            <MetaRow label="Endpoint" value={task.endpoint || "--"} />
            <MetaRow label="Upstream Task ID" value={task.upstream_task_id || "--"} />
            <MetaRow label="Poll Attempts" value={String(task.poll_attempts)} />
            <MetaRow label="Created At" value={new Date(task.created_at).toLocaleString()} />
            <MetaRow label="Updated At" value={new Date(task.updated_at).toLocaleString()} />
            <MetaRow label="Completed At" value={task.completed_at ? new Date(task.completed_at).toLocaleString() : "--"} />
            <MetaRow label="Error Code" value={task.error_code || "--"} />
            <MetaRow label="Error Message" value={task.error_message || "--"} />
          </Panel>

          <div>
            <h3 className="mb-1.5 text-[12px] font-medium text-primary">Request JSON</h3>
            <CodeBlock code={prettyJSON(task.request_json)} copyLabel="Copy JSON" copiedLabel="Copied" />
          </div>
          <div>
            <h3 className="mb-1.5 text-[12px] font-medium text-primary">Result JSON</h3>
            <CodeBlock code={prettyJSON(task.result_json)} copyLabel="Copy JSON" copiedLabel="Copied" />
          </div>
        </div>
      ) : null}
    </Drawer>
  );
}
