import { useCallback, useEffect, useRef, useState } from "react";
import {
  Badge,
  DataTable,
  Input,
  Pagination,
  Panel,
  PanelHeader,
  type ColumnDef,
} from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { useStableAdminText } from "./adminStableText";
import { AuditDetailDrawer } from "./AuditDetailDrawer";
import type { AuditLogEntry, AuditLogResponse } from "./types";

export function AuditLogsPanel() {
  const ta = useStableAdminText();
  const auditSeq = useRef(0);
  const [audits, setAudits] = useState<AuditLogEntry[]>([]);
  const [auditTotal, setAuditTotal] = useState(0);
  const [actionFilter, setActionFilter] = useState("");
  const [actorFilter, setActorFilter] = useState("");
  const [auditOffset, setAuditOffset] = useState(0);
  const [auditLimit, setAuditLimit] = useState(50);
  const [auditLoading, setAuditLoading] = useState(true);
  const [errMsg, setErrMsg] = useState("");
  const [selectedAudit, setSelectedAudit] = useState<AuditLogEntry | null>(null);

  const loadAudits = useCallback(async () => {
    const reqId = ++auditSeq.current;
    setAuditLoading(true);
    setErrMsg("");
    try {
      const qs = new URLSearchParams({ limit: String(auditLimit), offset: String(auditOffset) });
      if (actionFilter.trim()) qs.set("action", actionFilter.trim());
      if (actorFilter.trim()) qs.set("actor", actorFilter.trim());
      const res = await apiRequest<AuditLogResponse>(`/api/v1/admin/audit-logs?${qs.toString()}`);
      if (reqId !== auditSeq.current) return;
      setAudits(res.data ?? []);
      setAuditTotal(res.total ?? (res.data ?? []).length);
    } catch (err) {
      if (reqId !== auditSeq.current) return;
      setErrMsg(err instanceof ApiError ? err.message : ta("auditLoadFailed"));
    } finally {
      if (reqId === auditSeq.current) setAuditLoading(false);
    }
  }, [auditOffset, auditLimit, actionFilter, actorFilter, ta]);

  useEffect(() => {
    void loadAudits();
  }, [loadAudits]);

  function resetAuditFilters() {
    setActionFilter("");
    setActorFilter("");
    setAuditOffset(0);
  }

  const hasActiveFilters = actionFilter.trim() !== "" || actorFilter.trim() !== "";

  const auditCols: ColumnDef<AuditLogEntry>[] = [
    {
      key: "action",
      header: ta("actionCol"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.action,
      cell: (r) => <Badge tone="accent">{r.action}</Badge>,
    },
    {
      key: "target",
      header: ta("targetCol"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.target,
      cell: (r) => r.target,
    },
    {
      key: "actor",
      header: ta("actorCol"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.actor_user_id,
      cell: (r) => r.actor_user_id,
    },
    {
      key: "ip",
      header: ta("ipCol"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.ip || "",
      cell: (r) => r.ip || "--",
    },
    {
      key: "time",
      header: ta("timeLabel"),
      align: "right",
      sortable: true,
      sortValue: (r) => new Date(r.created_at).getTime(),
      cell: (r) => new Date(r.created_at).toLocaleString(),
    },
  ];

  return (
    <div data-testid="admin-audit-logs" className="min-w-0 space-y-4">
      {errMsg ? (
        <div role="alert" className="rounded-md bg-negative-bg px-3 py-2 text-[14px] text-negative-fg">
          <span className="break-words">{errMsg}</span>
        </div>
      ) : null}

      <Panel aria-busy={auditLoading} className="min-w-0">
        <PanelHeader
          title={ta("opsAuditTitle")}
          action={
            <span className="text-[12px] text-fg-2">
              {ta("opsAuditCountHint").replace("{count}", auditTotal.toLocaleString())}
            </span>
          }
        />
        <div className="p-4 md:p-5">
          <div className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto]">
            <Input
              label={ta("opsActionFilterLabel")}
              value={actionFilter}
              onChange={(e) => {
                setActionFilter(e.target.value);
                setAuditOffset(0);
              }}
              placeholder="settings.update"
              className="font-mono tabular-nums"
              containerClassName="min-w-0"
            />
            <Input
              label={ta("opsActorFilterLabel")}
              value={actorFilter}
              onChange={(e) => {
                setActorFilter(e.target.value);
                setAuditOffset(0);
              }}
              placeholder={ta("opsActorPlaceholder")}
              className="font-mono tabular-nums"
              containerClassName="min-w-0"
            />
            <div className="flex items-end text-[14px] text-fg-2 xl:pb-2.5">
              {auditLoading ? ta("opsAuditLoading") : ta("opsAuditFilterHint")}
            </div>
          </div>
        </div>
        <DataTable
          columns={auditCols}
          rows={audits}
          rowKey={(r) => r.id}
          selectedKey={selectedAudit?.id}
          onRowSelect={(row) => setSelectedAudit(row)}
          emptyMessage={ta("opsAuditEmpty")}
          enableColumnToggle
          pageSize={auditLimit}
          pageSizeOptions={[20, 50, 100]}
          onPageSizeChange={(size) => {
            setAuditLimit(size);
            setAuditOffset(0);
          }}
          onResetFilters={resetAuditFilters}
          hasActiveFilters={hasActiveFilters}
          framed={false}
        />
        <Pagination
          page={Math.floor(auditOffset / auditLimit) + 1}
          pageSize={auditLimit}
          total={auditTotal}
          onPageChange={(p) => setAuditOffset((p - 1) * auditLimit)}
        />
      </Panel>

      <AuditDetailDrawer entry={selectedAudit} onClose={() => setSelectedAudit(null)} />
    </div>
  );
}
