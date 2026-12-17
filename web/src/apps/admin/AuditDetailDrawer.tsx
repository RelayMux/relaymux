import { CodeBlock, Drawer, Panel, PanelHeader } from "@/components/ui";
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

function DetailRow({ label, value, mono = true }: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="min-w-0 py-2">
      <dt className="text-[12px] font-medium text-arco-text-2">{label}</dt>
      <dd
        className={
          mono
            ? "mt-0.5 break-all font-mono text-[14px] tabular-nums text-arco-text-1"
            : "mt-0.5 break-words text-[14px] text-arco-text-1"
        }
      >
        {value}
      </dd>
    </div>
  );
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
        <div className="space-y-5">
          <Panel className="min-w-0">
            <PanelHeader title={ta("auditDetailTitle")} />
            <dl className="grid grid-cols-1 gap-x-5 px-4 pb-2 sm:grid-cols-2 md:px-5">
              <DetailRow label={ta("auditIdLabel")} value={entry.id} />
              <DetailRow label={ta("actionCol")} value={entry.action} />
              <DetailRow label={ta("targetCol")} value={entry.target || "--"} />
              <DetailRow label={ta("actorCol")} value={entry.actor_user_id || "--"} />
              <DetailRow label={ta("ipCol")} value={entry.ip || "--"} />
              <DetailRow label={ta("createdAtLabel")} value={new Date(entry.created_at).toLocaleString()} mono={false} />
            </dl>
          </Panel>
          <section className="space-y-2">
            <h3 className="text-[14px] font-semibold text-arco-text-1">{ta("auditDetailJson")}</h3>
            <CodeBlock code={formatDetail(entry.detail)} copyLabel={ta("copyJsonLabel")} copiedLabel={ta("copiedLabel")} />
          </section>
        </div>
      ) : null}
    </Drawer>
  );
}
