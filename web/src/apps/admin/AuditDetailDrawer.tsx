import { CodeBlock, Drawer, Panel } from "@/components/ui";
import { useAdminText } from "./i18n";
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
  const ta = useAdminText();
  return (
    <Drawer
      open={Boolean(entry)}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={entry ? ta("auditDrawerTitle").replace("{action}", entry.action) : ta("auditDetailTitle")}
      subtitle={entry ? new Date(entry.created_at).toLocaleString() : undefined}
    >
      {entry ? (
        <div className="space-y-4">
          <Panel className="p-5 text-[14px]">
            <div className="flex justify-between gap-3 border-b border-hairline py-1.5">
              <span className="text-secondary">{ta("auditIdLabel")}</span>
              <span className="truncate text-primary tabular-mono">{entry.id}</span>
            </div>
            <div className="flex justify-between gap-3 border-b border-hairline py-1.5">
              <span className="text-secondary">{ta("actionCol")}</span>
              <span className="truncate text-primary tabular-mono">{entry.action}</span>
            </div>
            <div className="flex justify-between gap-3 border-b border-hairline py-1.5">
              <span className="text-secondary">{ta("targetCol")}</span>
              <span className="truncate text-primary tabular-mono">{entry.target || "--"}</span>
            </div>
            <div className="flex justify-between gap-3 border-b border-hairline py-1.5">
              <span className="text-secondary">{ta("actorCol")}</span>
              <span className="truncate text-primary tabular-mono">{entry.actor_user_id || "--"}</span>
            </div>
            <div className="flex justify-between gap-3 border-b border-hairline py-1.5">
              <span className="text-secondary">{ta("ipCol")}</span>
              <span className="truncate text-primary tabular-mono">{entry.ip || "--"}</span>
            </div>
            <div className="flex justify-between gap-3 py-1.5">
              <span className="text-secondary">{ta("createdAtLabel")}</span>
              <span className="truncate text-primary">
                {new Date(entry.created_at).toLocaleString()}
              </span>
            </div>
          </Panel>
          <div>
            <h3 className="mb-2 text-[14px] font-semibold text-primary">{ta("auditDetailJson")}</h3>
            <CodeBlock code={formatDetail(entry.detail)} copyLabel={ta("copyJsonLabel")} copiedLabel={ta("copiedLabel")} />
          </div>
        </div>
      ) : null}
    </Drawer>
  );
}
