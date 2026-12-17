import { CodeBlock, Drawer, Panel } from "@/components/ui";
import type { AuditLogEntry } from "./types";

function formatDetail(detail: unknown): string {
  if (detail === undefined || detail === null) return "{}";
  if (typeof detail === "string") {
    try {
      return JSON.stringify(JSON.parse(detail), null, 2);
    } catch {
      return detail;
    }
  }
  return JSON.stringify(detail, null, 2);
}

export function AuditDetailDrawer({
  entry,
  onClose,
}: {
  entry: AuditLogEntry | null;
  onClose: () => void;
}) {
  return (
    <Drawer
      open={Boolean(entry)}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={entry ? `Audit · ${entry.action}` : "Audit Detail"}
      subtitle={entry ? new Date(entry.created_at).toLocaleString() : undefined}
    >
      {entry ? (
        <div className="space-y-4">
          <Panel className="p-3 text-[12px]">
            <div className="flex justify-between gap-3 border-b border-hairline py-1.5">
              <span className="text-secondary">Audit ID</span>
              <span className="truncate text-primary tabular-mono">{entry.id}</span>
            </div>
            <div className="flex justify-between gap-3 border-b border-hairline py-1.5">
              <span className="text-secondary">Action</span>
              <span className="truncate text-primary tabular-mono">{entry.action}</span>
            </div>
            <div className="flex justify-between gap-3 border-b border-hairline py-1.5">
              <span className="text-secondary">Target</span>
              <span className="truncate text-primary tabular-mono">{entry.target || "--"}</span>
            </div>
            <div className="flex justify-between gap-3 border-b border-hairline py-1.5">
              <span className="text-secondary">Actor</span>
              <span className="truncate text-primary tabular-mono">{entry.actor_user_id || "--"}</span>
            </div>
            <div className="flex justify-between gap-3 border-b border-hairline py-1.5">
              <span className="text-secondary">IP</span>
              <span className="truncate text-primary tabular-mono">{entry.ip || "--"}</span>
            </div>
            <div className="flex justify-between gap-3 py-1.5">
              <span className="text-secondary">Created At</span>
              <span className="truncate text-primary tabular-mono">
                {new Date(entry.created_at).toLocaleString()}
              </span>
            </div>
          </Panel>
          <div>
            <h3 className="mb-1.5 text-[12px] font-medium text-primary">Detail JSON</h3>
            <CodeBlock code={formatDetail(entry.detail)} copyLabel="Copy JSON" copiedLabel="Copied" />
          </div>
        </div>
      ) : null}
    </Drawer>
  );
}
