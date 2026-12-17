import { Database } from "lucide-react";
import { type FormEvent, useCallback, useEffect, useRef, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Input,
  Pagination,
  Panel,
  PanelHeader,
  type ColumnDef,
} from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { AdminPageHeader } from "./AdminPageHeader";
import { adminEnumLabel } from "./adminEnums";
import { AuditDetailDrawer } from "./AuditDetailDrawer";
import { useStableAdminText } from "./adminStableText";
import type { AdminBackupRun, AdminSettingsPayload, AuditLogEntry, AuditLogResponse } from "./types";

export function OpsAuditView() {
  const ta = useStableAdminText();
  const auditSeq = useRef(0);
  const [settings, setSettings] = useState<AdminSettingsPayload | null>(null);
  const [backups, setBackups] = useState<AdminBackupRun[]>([]);
  const [mediaEnabled, setMediaEnabled] = useState(false);
  const [mediaEndpoint, setMediaEndpoint] = useState("");
  const [mediaRegion, setMediaRegion] = useState("auto");
  const [mediaBucket, setMediaBucket] = useState("");
  const [mediaPrefix, setMediaPrefix] = useState("");
  const [mediaAccessKey, setMediaAccessKey] = useState("");
  const [mediaSecret, setMediaSecret] = useState("");
  const [mediaForcePathStyle, setMediaForcePathStyle] = useState(false);
  const [mediaSignedTtl, setMediaSignedTtl] = useState("900");
  const [mediaRetentionDays, setMediaRetentionDays] = useState("0");
  const [mediaMaxStageBytes, setMediaMaxStageBytes] = useState("0");
  const [bkpEnabled, setBkpEnabled] = useState(false);
  const [bkpEndpoint, setBkpEndpoint] = useState("");
  const [bkpRegion, setBkpRegion] = useState("auto");
  const [bkpBucket, setBkpBucket] = useState("");
  const [bkpPrefix, setBkpPrefix] = useState("");
  const [bkpAccessKey, setBkpAccessKey] = useState("");
  const [bkpSecret, setBkpSecret] = useState("");
  const [bkpForcePathStyle, setBkpForcePathStyle] = useState(false);
  const [bkpScheduleHours, setBkpScheduleHours] = useState("24");
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [busy, setBusy] = useState(false);

  const [audits, setAudits] = useState<AuditLogEntry[]>([]);
  const [auditTotal, setAuditTotal] = useState(0);
  const [actionFilter, setActionFilter] = useState("");
  const [actorFilter, setActorFilter] = useState("");
  const [auditOffset, setAuditOffset] = useState(0);
  const [auditLimit, setAuditLimit] = useState(50);
  const [auditLoading, setAuditLoading] = useState(true);
  const [selectedAudit, setSelectedAudit] = useState<AuditLogEntry | null>(null);

  const load = useCallback(async () => {
    const [sRes, bRes] = await Promise.all([
      apiRequest<AdminSettingsPayload>("/api/v1/admin/settings"),
      apiRequest<{ data: AdminBackupRun[] }>("/api/v1/admin/ops/backups?limit=25"),
    ]);
    setSettings(sRes);
    setBackups(bRes.data ?? []);
    setMediaEnabled(Boolean(sRes.media_s3?.enabled));
    setMediaEndpoint(sRes.media_s3?.endpoint || "");
    setMediaRegion(sRes.media_s3?.region || "auto");
    setMediaBucket(sRes.media_s3?.bucket || "");
    setMediaPrefix(sRes.media_s3?.prefix || "");
    setMediaAccessKey(sRes.media_s3?.access_key_id || "");
    setMediaForcePathStyle(Boolean(sRes.media_s3?.force_path_style));
    setMediaSignedTtl(String(sRes.media_s3?.signed_url_ttl_sec ?? 900));
    setMediaRetentionDays(String(sRes.media_s3?.retention_days ?? 0));
    setMediaMaxStageBytes(String(sRes.media_s3?.max_stage_bytes ?? 0));
    setBkpEnabled(Boolean(sRes.backup_s3?.enabled));
    setBkpEndpoint(sRes.backup_s3?.endpoint || "");
    setBkpRegion(sRes.backup_s3?.region || "auto");
    setBkpBucket(sRes.backup_s3?.bucket || "");
    setBkpPrefix(sRes.backup_s3?.prefix || "");
    setBkpAccessKey(sRes.backup_s3?.access_key_id || "");
    setBkpForcePathStyle(Boolean(sRes.backup_s3?.force_path_style));
    setBkpScheduleHours(String(sRes.backup_s3?.schedule_hours ?? 0));
  }, []);

  const loadAudits = useCallback(async () => {
    const reqId = ++auditSeq.current;
    setAuditLoading(true);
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
    void load();
  }, [load]);

  useEffect(() => {
    void loadAudits();
  }, [loadAudits]);

  async function handleSaveS3(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setErrMsg("");
    setMsg("");
    try {
      await apiRequest("/api/v1/admin/settings", {
        method: "PUT",
        body: {
          media_s3: {
            enabled: mediaEnabled,
            endpoint: mediaEndpoint.trim(),
            region: mediaRegion.trim() || "auto",
            bucket: mediaBucket.trim(),
            prefix: mediaPrefix.trim(),
            access_key_id: mediaAccessKey.trim(),
            force_path_style: mediaForcePathStyle,
            signed_url_ttl_sec: Number(mediaSignedTtl || 0),
            retention_days: Number(mediaRetentionDays || 0),
            max_stage_bytes: Number(mediaMaxStageBytes || 0),
            ...(mediaSecret.trim() ? { secret_access_key: mediaSecret.trim() } : {}),
          },
          backup_s3: {
            enabled: bkpEnabled,
            endpoint: bkpEndpoint.trim(),
            region: bkpRegion.trim() || "auto",
            bucket: bkpBucket.trim(),
            prefix: bkpPrefix.trim(),
            access_key_id: bkpAccessKey.trim(),
            force_path_style: bkpForcePathStyle,
            schedule_hours: Number(bkpScheduleHours || 0),
            ...(bkpSecret.trim() ? { secret_access_key: bkpSecret.trim() } : {}),
          },
        },
      });
      setMediaSecret("");
      setBkpSecret("");
      setMsg(ta("s3Saved"));
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("s3SaveFailed"));
    } finally {
      setBusy(false);
    }
  }

  async function handleRunBackup() {
    setBusy(true);
    setErrMsg("");
    setMsg("");
    try {
      await apiRequest("/api/v1/admin/ops/backups/run", { method: "POST", body: {} });
      setMsg(ta("backupRunDoneMsg"));
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("backupRunFailed"));
    } finally {
      setBusy(false);
    }
  }

  function resetAuditFilters() {
    setActionFilter("");
    setActorFilter("");
    setAuditOffset(0);
  }

  const hasActiveFilters = actionFilter.trim() !== "" || actorFilter.trim() !== "";

  const backupCols: ColumnDef<AdminBackupRun>[] = [
    { key: "id", header: ta("backupRunIdCol"), mono: true, cell: (r) => r.id },
    { key: "trigger", header: ta("backupTriggerCol"), cell: (r) => <Badge tone="neutral">{adminEnumLabel(ta, r.trigger)}</Badge> },
    {
      key: "status",
      header: ta("statusCol"),
      cell: (r) => (
        <Badge tone={r.status === "completed" ? "healthy" : r.status === "failed" ? "danger" : "accent"}>
          {adminEnumLabel(ta, r.status)}
        </Badge>
      ),
    },
    { key: "size", header: ta("sizeCol"), mono: true, align: "right", cell: (r) => `${(r.size_bytes / 1024).toFixed(1)} KiB` },
    { key: "sha", header: ta("backupShaCol"), mono: true, cell: (r) => (r.sha256 ? r.sha256.slice(0, 12) : "—") },
    { key: "time", header: ta("createdLabel"), align: "right", cell: (r) => new Date(r.created_at).toLocaleString() },
  ];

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
    <div className="mx-auto max-w-[1320px] space-y-6 p-4 md:p-6">
      <AdminPageHeader section="ops" />

      {msg ? (
        <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[14px] text-healthy">{msg}</div>
      ) : null}
      {errMsg ? (
        <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[14px] text-danger">{errMsg}</div>
      ) : null}

      <Panel className="p-5">
        <h2 className="text-[16px] font-semibold text-primary">{ta("opsS3Title")}</h2>
        <form onSubmit={handleSaveS3} className="mt-4 space-y-6">
          <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
            <div className="space-y-3">
              <label className="flex items-center gap-2 text-[14px] font-medium text-primary">
                <input type="checkbox" checked={mediaEnabled} onChange={(e) => setMediaEnabled(e.target.checked)} />
                <span>{ta("opsMediaS3Label")}</span>
              </label>
              <div className="grid grid-cols-2 gap-2.5">
                <Input label={ta("endpointLabel")} value={mediaEndpoint} onChange={(e) => setMediaEndpoint(e.target.value)} placeholder="https://<acct>.r2.cloudflarestorage.com" className="tabular-mono" containerClassName="col-span-2" />
                <Input label={ta("bucketLabel")} value={mediaBucket} onChange={(e) => setMediaBucket(e.target.value)} className="tabular-mono" />
                <Input label={ta("regionLabel")} value={mediaRegion} onChange={(e) => setMediaRegion(e.target.value)} className="tabular-mono" />
                <Input label={ta("objectPrefix")} value={mediaPrefix} onChange={(e) => setMediaPrefix(e.target.value)} className="tabular-mono" />
                <Input label={ta("accessKeyIdLabel")} value={mediaAccessKey} onChange={(e) => setMediaAccessKey(e.target.value)} className="tabular-mono" />
                <Input label={settings?.media_s3?.has_secret ? `${ta("secretKeyLabel")} (${ta("savedWord")})` : ta("secretKeyLabel")} type="password" value={mediaSecret} onChange={(e) => setMediaSecret(e.target.value)} containerClassName="col-span-2" />
                <Input label={ta("signedUrlTtl")} type="number" min="0" value={mediaSignedTtl} onChange={(e) => setMediaSignedTtl(e.target.value)} className="tabular-mono" />
                <Input label={ta("retentionDays")} type="number" min="0" value={mediaRetentionDays} onChange={(e) => setMediaRetentionDays(e.target.value)} className="tabular-mono" />
                <Input label={ta("maxStageBytes")} type="number" min="0" value={mediaMaxStageBytes} onChange={(e) => setMediaMaxStageBytes(e.target.value)} className="tabular-mono" />
                <label className="col-span-2 flex items-center gap-2 text-[14px] text-secondary">
                  <input type="checkbox" checked={mediaForcePathStyle} onChange={(e) => setMediaForcePathStyle(e.target.checked)} />
                  <span>{ta("forcePathStyle")}</span>
                </label>
              </div>
            </div>

            <div className="space-y-3">
              <label className="flex items-center gap-2 text-[14px] font-medium text-primary">
                <input type="checkbox" checked={bkpEnabled} onChange={(e) => setBkpEnabled(e.target.checked)} />
                <span>{ta("opsBackupS3Label")}</span>
              </label>
              <div className="grid grid-cols-2 gap-2.5">
                <Input label={ta("endpointLabel")} value={bkpEndpoint} onChange={(e) => setBkpEndpoint(e.target.value)} placeholder="https://<acct>.r2.cloudflarestorage.com" className="tabular-mono" containerClassName="col-span-2" />
                <Input label={ta("bucketLabel")} value={bkpBucket} onChange={(e) => setBkpBucket(e.target.value)} className="tabular-mono" />
                <Input label={ta("regionLabel")} value={bkpRegion} onChange={(e) => setBkpRegion(e.target.value)} className="tabular-mono" />
                <Input label={ta("objectPrefix")} value={bkpPrefix} onChange={(e) => setBkpPrefix(e.target.value)} className="tabular-mono" />
                <Input label={ta("opsBackupScheduleLabel")} type="number" min="0" value={bkpScheduleHours} onChange={(e) => setBkpScheduleHours(e.target.value)} className="tabular-mono" />
                <Input label={ta("accessKeyIdLabel")} value={bkpAccessKey} onChange={(e) => setBkpAccessKey(e.target.value)} className="tabular-mono" />
                <Input label={settings?.backup_s3?.has_secret ? `${ta("secretKeyLabel")} (${ta("savedWord")})` : ta("secretKeyLabel")} type="password" value={bkpSecret} onChange={(e) => setBkpSecret(e.target.value)} containerClassName="col-span-2" />
                <label className="col-span-2 flex items-center gap-2 text-[14px] text-secondary">
                  <input type="checkbox" checked={bkpForcePathStyle} onChange={(e) => setBkpForcePathStyle(e.target.checked)} />
                  <span>{ta("forcePathStyle")}</span>
                </label>
              </div>
            </div>
          </div>
          <div className="flex justify-end border-t border-hairline pt-3">
            <Button type="submit" variant="primary" disabled={busy} data-testid="save-s3-btn">
              {ta("saveS3Config")}
            </Button>
          </div>
        </form>
      </Panel>

      <Panel>
        <PanelHeader
          title={ta("opsBackupRunsTitle")}
          action={
            <Button size="sm" variant="secondary" disabled={busy} onClick={() => void handleRunBackup()}>
              <Database className="h-3.5 w-3.5" />
              <span>{ta("opsBackupRunBtn")}</span>
            </Button>
          }
        />
        <div className="p-4 md:p-5">
          <DataTable columns={backupCols} rows={backups} rowKey={(r) => r.id} emptyMessage={ta("opsBackupEmpty")} framed={false} />
        </div>
      </Panel>

      <Panel>
        <PanelHeader
          title={ta("opsAuditTitle")}
          action={<span className="text-[12px] text-tertiary">{ta("opsAuditCountHint").replace("{count}", auditTotal.toLocaleString())}</span>}
        />
        <div className="grid grid-cols-1 gap-3 border-b border-hairline p-4 md:grid-cols-3 md:p-5">
          <Input
            label={ta("opsActionFilterLabel")}
            value={actionFilter}
            onChange={(e) => { setActionFilter(e.target.value); setAuditOffset(0); }}
            placeholder="settings.update"
            className="tabular-mono"
          />
          <Input
            label={ta("opsActorFilterLabel")}
            value={actorFilter}
            onChange={(e) => { setActorFilter(e.target.value); setAuditOffset(0); }}
            placeholder={ta("opsActorPlaceholder")}
            className="tabular-mono"
          />
          <div className="flex items-end text-[14px] text-tertiary">
            {auditLoading ? ta("opsAuditLoading") : ta("opsAuditFilterHint")}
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
          toolbarRight={<span className="text-[12px] text-tertiary">{ta("tableSortScopeHint")}</span>}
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
