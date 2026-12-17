import { Database } from "lucide-react";
import { type FormEvent, useCallback, useEffect, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Input,
  Panel,
  PanelHeader,
  type ColumnDef,
} from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { GuardrailsRulesPanel } from "./GuardrailsRulesPanel";
import { useAdminText } from "./i18n";
import type { AdminBackupRun, AdminSettingsPayload } from "./types";

function splitCSV(raw: string): string[] {
  return raw
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean);
}

export function GuardrailsOpsView() {
  const ta = useAdminText();
  const [settings, setSettings] = useState<AdminSettingsPayload | null>(null);
  const [backups, setBackups] = useState<AdminBackupRun[]>([]);

  // External Guardrails + Exemptions
  const [grMode, setGrMode] = useState("off");
  const [grPolicy, setGrPolicy] = useState("fail_open");
  const [extUrl, setExtUrl] = useState("");
  const [extModel, setExtModel] = useState("");
  const [extKey, setExtKey] = useState("");
  const [extTimeoutMs, setExtTimeoutMs] = useState("2000");
  const [exemptTiers, setExemptTiers] = useState("");
  const [exemptModels, setExemptModels] = useState("");

  // Media S3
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

  // Backup S3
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

  const load = useCallback(async () => {
    const [sRes, bRes] = await Promise.all([
      apiRequest<AdminSettingsPayload>("/api/v1/admin/settings"),
      apiRequest<{ data: AdminBackupRun[] }>("/api/v1/admin/ops/backups?limit=25"),
    ]);
    setSettings(sRes);
    setBackups(bRes.data ?? []);

    setGrMode(sRes.guardrails?.mode || "off");
    setGrPolicy(sRes.guardrails?.failure_policy || "fail_open");
    setExtUrl(sRes.guardrails?.external_url || "");
    setExtModel(sRes.guardrails?.external_model || "");
    setExtTimeoutMs(String(sRes.guardrails?.external_timeout_ms || 2000));
    setExemptTiers((sRes.guardrails?.exempt_tiers || []).join(", "));
    setExemptModels((sRes.guardrails?.exempt_models || []).join(", "));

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

  useEffect(() => {
    void load();
  }, [load]);

  async function handleSaveGuardrails(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setErrMsg("");
    setMsg("");
    try {
      await apiRequest("/api/v1/admin/settings", {
        method: "PUT",
        body: {
          guardrails: {
            mode: grMode,
            failure_policy: grPolicy,
            external_url: extUrl.trim(),
            external_model: extModel.trim(),
            external_timeout_ms: Number(extTimeoutMs || 2000),
            exempt_tiers: splitCSV(exemptTiers),
            exempt_models: splitCSV(exemptModels),
            ...(extKey.trim() ? { external_api_key: extKey.trim() } : {}),
          },
        },
      });
      setExtKey("");
      setMsg(ta("guardrailsSaved"));
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to save guardrails configuration");
    } finally {
      setBusy(false);
    }
  }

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
      setErrMsg(err instanceof ApiError ? err.message : "Failed to save S3 configuration");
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
      setMsg("Manual S3 snapshot completed and checksum verified.");
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Manual backup failed");
    } finally {
      setBusy(false);
    }
  }

  const backupCols: ColumnDef<AdminBackupRun>[] = [
    { key: "id", header: "Run ID", mono: true, cell: (r) => r.id },
    { key: "trigger", header: "Trigger", cell: (r) => <Badge tone="neutral">{r.trigger}</Badge> },
    {
      key: "status",
      header: "Status",
      cell: (r) => (
        <Badge tone={r.status === "completed" ? "healthy" : r.status === "failed" ? "danger" : "accent"}>
          {r.status}
        </Badge>
      ),
    },
    { key: "size", header: "Size", mono: true, align: "right", cell: (r) => `${(r.size_bytes / 1024).toFixed(1)} KiB` },
    { key: "sha", header: "SHA-256", mono: true, cell: (r) => (r.sha256 ? r.sha256.slice(0, 12) : "—") },
    { key: "time", header: "Created", mono: true, align: "right", cell: (r) => new Date(r.created_at).toLocaleString() },
  ];

  return (
    <div className="mx-auto max-w-[1320px] space-y-5 p-4 md:p-6">
      {msg ? (
        <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[12px] text-healthy">
          {msg}
        </div>
      ) : null}
      {errMsg ? (
        <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[12px] text-danger">
          {errMsg}
        </div>
      ) : null}

      <GuardrailsRulesPanel />

      <Panel className="p-5">
        <h2 className="text-[14px] font-medium text-primary">Guardrails Moderation & Exemptions</h2>
        <form onSubmit={handleSaveGuardrails} className="mt-4 grid grid-cols-1 gap-3 md:grid-cols-4">
          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-medium text-secondary">Guardrails Mode</label>
            <select
              value={grMode}
              onChange={(e) => setGrMode(e.target.value)}
              className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary"
            >
              <option value="off">off</option>
              <option value="shadow">shadow</option>
              <option value="enforce">enforce</option>
            </select>
          </div>
          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-medium text-secondary">Failure Policy</label>
            <select
              value={grPolicy}
              onChange={(e) => setGrPolicy(e.target.value)}
              className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary"
            >
              <option value="fail_open">fail_open</option>
              <option value="fail_closed">fail_closed</option>
            </select>
          </div>
          <Input
            label="External Moderation URL"
            value={extUrl}
            onChange={(e) => setExtUrl(e.target.value)}
            placeholder="https://api.openai.com/v1/moderations"
            className="tabular-mono"
            containerClassName="md:col-span-2"
          />
          <Input
            label="External Model"
            value={extModel}
            onChange={(e) => setExtModel(e.target.value)}
            placeholder="omni-moderation-latest"
            className="tabular-mono"
          />
          <Input
            label={settings?.guardrails?.has_external_api_key ? "External API Key (saved)" : "External API Key"}
            type="password"
            value={extKey}
            onChange={(e) => setExtKey(e.target.value)}
          />
          <Input
            label={ta("externalTimeout")}
            type="number"
            min="100"
            value={extTimeoutMs}
            onChange={(e) => setExtTimeoutMs(e.target.value)}
            className="tabular-mono"
          />
          <Input
            label="Exempt Tiers (CSV)"
            value={exemptTiers}
            onChange={(e) => setExemptTiers(e.target.value)}
            placeholder="enterprise, internal"
            className="tabular-mono"
          />
          <Input
            label="Exempt Models (CSV)"
            value={exemptModels}
            onChange={(e) => setExemptModels(e.target.value)}
            placeholder="eval-model"
            className="tabular-mono"
          />
          <div className="flex justify-end md:col-span-4">
            <Button type="submit" variant="primary" disabled={busy} data-testid="save-guardrails-btn">
              {ta("saveGuardrailsConfig")}
            </Button>
          </div>
        </form>
      </Panel>

      <Panel className="p-5">
        <h2 className="text-[14px] font-medium text-primary">S3/R2 Media & Backup Custody</h2>
        <form onSubmit={handleSaveS3} className="mt-4 space-y-4">
          <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
            <div className="space-y-2">
              <label className="flex items-center gap-2 text-[12px] font-medium text-primary">
                <input type="checkbox" checked={mediaEnabled} onChange={(e) => setMediaEnabled(e.target.checked)} />
                <span>White-Label Media S3/R2 Custody</span>
              </label>
              <div className="grid grid-cols-2 gap-2">
                <Input label="Endpoint" value={mediaEndpoint} onChange={(e) => setMediaEndpoint(e.target.value)} placeholder="https://<acct>.r2.cloudflarestorage.com" className="tabular-mono" containerClassName="col-span-2" />
                <Input label="Bucket" value={mediaBucket} onChange={(e) => setMediaBucket(e.target.value)} className="tabular-mono" />
                <Input label="Region" value={mediaRegion} onChange={(e) => setMediaRegion(e.target.value)} className="tabular-mono" />
                <Input label={ta("objectPrefix")} value={mediaPrefix} onChange={(e) => setMediaPrefix(e.target.value)} className="tabular-mono" />
                <Input label="Access Key ID" value={mediaAccessKey} onChange={(e) => setMediaAccessKey(e.target.value)} className="tabular-mono" />
                <Input label={settings?.media_s3?.has_secret ? "Secret (saved)" : "Secret Key"} type="password" value={mediaSecret} onChange={(e) => setMediaSecret(e.target.value)} containerClassName="col-span-2" />
                <Input label={ta("signedUrlTtl")} type="number" min="0" value={mediaSignedTtl} onChange={(e) => setMediaSignedTtl(e.target.value)} className="tabular-mono" />
                <Input label={ta("retentionDays")} type="number" min="0" value={mediaRetentionDays} onChange={(e) => setMediaRetentionDays(e.target.value)} className="tabular-mono" />
                <Input label={ta("maxStageBytes")} type="number" min="0" value={mediaMaxStageBytes} onChange={(e) => setMediaMaxStageBytes(e.target.value)} className="tabular-mono" />
                <label className="col-span-2 flex items-center gap-2 text-[12px] text-secondary">
                  <input type="checkbox" checked={mediaForcePathStyle} onChange={(e) => setMediaForcePathStyle(e.target.checked)} />
                  <span>{ta("forcePathStyle")}</span>
                </label>
              </div>
            </div>

            <div className="space-y-2">
              <label className="flex items-center gap-2 text-[12px] font-medium text-primary">
                <input type="checkbox" checked={bkpEnabled} onChange={(e) => setBkpEnabled(e.target.checked)} />
                <span>Automated S3/R2 Database Backups</span>
              </label>
              <div className="grid grid-cols-2 gap-2">
                <Input label="Endpoint" value={bkpEndpoint} onChange={(e) => setBkpEndpoint(e.target.value)} placeholder="https://<acct>.r2.cloudflarestorage.com" className="tabular-mono" containerClassName="col-span-2" />
                <Input label="Bucket" value={bkpBucket} onChange={(e) => setBkpBucket(e.target.value)} className="tabular-mono" />
                <Input label="Region" value={bkpRegion} onChange={(e) => setBkpRegion(e.target.value)} className="tabular-mono" />
                <Input label={ta("objectPrefix")} value={bkpPrefix} onChange={(e) => setBkpPrefix(e.target.value)} className="tabular-mono" />
                <Input label="Schedule (hours, 0=manual)" type="number" min="0" value={bkpScheduleHours} onChange={(e) => setBkpScheduleHours(e.target.value)} className="tabular-mono" />
                <Input label="Access Key ID" value={bkpAccessKey} onChange={(e) => setBkpAccessKey(e.target.value)} className="tabular-mono" />
                <Input label={settings?.backup_s3?.has_secret ? "Secret (saved)" : "Secret Key"} type="password" value={bkpSecret} onChange={(e) => setBkpSecret(e.target.value)} containerClassName="col-span-2" />
                <label className="col-span-2 flex items-center gap-2 text-[12px] text-secondary">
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
          title="S3 Backup Runs (SHA-256 Verified)"
          action={
            <Button size="sm" variant="secondary" disabled={busy} onClick={() => void handleRunBackup()}>
              <Database className="h-3.5 w-3.5" />
              <span>Run Backup Now</span>
            </Button>
          }
        />
        <div className="overflow-x-auto p-3">
          <DataTable columns={backupCols} rows={backups} rowKey={(r) => r.id} emptyMessage="No S3 backup snapshots yet." className="border-0" />
        </div>
      </Panel>
    </div>
  );
}
