import { Database, Plus, ShieldAlert, Trash2 } from "lucide-react";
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
import type { AdminBackupRun, AdminGuardrailRule, AdminSettingsPayload } from "./types";

function splitCSV(raw: string): string[] {
  return raw
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean);
}

export function GuardrailsOpsView() {
  const [settings, setSettings] = useState<AdminSettingsPayload | null>(null);
  const [rules, setRules] = useState<AdminGuardrailRule[]>([]);
  const [backups, setBackups] = useState<AdminBackupRun[]>([]);

  // New RE2 rule form
  const [ruleName, setRuleName] = useState("");
  const [ruleKind, setRuleKind] = useState<"keyword" | "regex">("keyword");
  const [rulePattern, setRulePattern] = useState("");
  const [ruleCategory, setRuleCategory] = useState("policy");
  const [ruleScope, setRuleScope] = useState<"pre" | "post" | "both">("both");
  const [ruleAction, setRuleAction] = useState<"shadow" | "enforce">("enforce");

  // External Guardrails + Exemptions
  const [grMode, setGrMode] = useState("off");
  const [grPolicy, setGrPolicy] = useState("fail_open");
  const [extUrl, setExtUrl] = useState("");
  const [extModel, setExtModel] = useState("");
  const [extKey, setExtKey] = useState("");
  const [extTimeoutMs, setExtTimeoutMs] = useState("2000");
  const [exemptTiers, setExemptTiers] = useState("");
  const [exemptModels, setExemptModels] = useState("");

  // Media S3 & Backup S3
  const [mediaEnabled, setMediaEnabled] = useState(false);
  const [mediaEndpoint, setMediaEndpoint] = useState("");
  const [mediaRegion, setMediaRegion] = useState("auto");
  const [mediaBucket, setMediaBucket] = useState("");
  const [mediaAccessKey, setMediaAccessKey] = useState("");
  const [mediaSecret, setMediaSecret] = useState("");

  const [bkpEnabled, setBkpEnabled] = useState(false);
  const [bkpEndpoint, setBkpEndpoint] = useState("");
  const [bkpRegion, setBkpRegion] = useState("auto");
  const [bkpBucket, setBkpBucket] = useState("");
  const [bkpAccessKey, setBkpAccessKey] = useState("");
  const [bkpSecret, setBkpSecret] = useState("");
  const [bkpScheduleHours, setBkpScheduleHours] = useState("24");

  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    const [sRes, rRes, bRes] = await Promise.all([
      apiRequest<AdminSettingsPayload>("/api/v1/admin/settings"),
      apiRequest<{ data: AdminGuardrailRule[] }>("/api/v1/admin/guardrails/rules"),
      apiRequest<{ data: AdminBackupRun[] }>("/api/v1/admin/ops/backups?limit=25"),
    ]);
    setSettings(sRes);
    setRules(rRes.data ?? []);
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
    setMediaAccessKey(sRes.media_s3?.access_key_id || "");

    setBkpEnabled(Boolean(sRes.backup_s3?.enabled));
    setBkpEndpoint(sRes.backup_s3?.endpoint || "");
    setBkpRegion(sRes.backup_s3?.region || "auto");
    setBkpBucket(sRes.backup_s3?.bucket || "");
    setBkpAccessKey(sRes.backup_s3?.access_key_id || "");
    setBkpScheduleHours(String(sRes.backup_s3?.schedule_hours ?? 0));
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  async function handleCreateRule(e: FormEvent) {
    e.preventDefault();
    setErrMsg("");
    setMsg("");
    try {
      await apiRequest("/api/v1/admin/guardrails/rules", {
        method: "POST",
        body: {
          name: ruleName.trim(),
          kind: ruleKind,
          pattern: rulePattern.trim(),
          category: ruleCategory.trim() || "policy",
          scope: ruleScope,
          action: ruleAction,
          enabled: true,
        },
      });
      setRuleName("");
      setRulePattern("");
      setMsg("Guardrail RE2 rule created.");
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to create rule");
    }
  }

  async function handleDeleteRule(id: string) {
    setErrMsg("");
    setMsg("");
    try {
      await apiRequest(`/api/v1/admin/guardrails/rules/${encodeURIComponent(id)}`, { method: "DELETE" });
      setMsg("Guardrail rule deleted.");
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to delete rule");
    }
  }

  async function handleSaveOpsConfig(e: FormEvent) {
    e.preventDefault();
    if (!settings) return;
    setBusy(true);
    setErrMsg("");
    setMsg("");
    try {
      await apiRequest("/api/v1/admin/settings", {
        method: "PUT",
        body: {
          revision: settings.settings.revision,
          base_currency: settings.settings.base_currency || "USD",
          margin_floor_bps: settings.settings.margin_floor_bps,
          sync_fx: settings.settings.sync_fx,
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
          media_s3: {
            enabled: mediaEnabled,
            endpoint: mediaEndpoint.trim(),
            region: mediaRegion.trim() || "auto",
            bucket: mediaBucket.trim(),
            prefix: "media",
            access_key_id: mediaAccessKey.trim(),
            force_path_style: true,
            ...(mediaSecret.trim() ? { secret_access_key: mediaSecret.trim() } : {}),
          },
          backup_s3: {
            enabled: bkpEnabled,
            endpoint: bkpEndpoint.trim(),
            region: bkpRegion.trim() || "auto",
            bucket: bkpBucket.trim(),
            prefix: "backups",
            access_key_id: bkpAccessKey.trim(),
            force_path_style: true,
            schedule_hours: Number(bkpScheduleHours || 0),
            ...(bkpSecret.trim() ? { secret_access_key: bkpSecret.trim() } : {}),
          },
        },
      });
      setExtKey("");
      setMediaSecret("");
      setBkpSecret("");
      setMsg("Guardrails external moderation and S3 media/backup settings saved.");
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to save configuration");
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

  const ruleCols: ColumnDef<AdminGuardrailRule>[] = [
    { key: "name", header: "Rule", cell: (r) => <span className="font-medium text-primary">{r.name}</span> },
    { key: "kind", header: "Kind", cell: (r) => <Badge tone="neutral">{r.kind}</Badge> },
    { key: "pattern", header: "Pattern (RE2)", mono: true, cell: (r) => r.pattern },
    { key: "scope", header: "Scope", mono: true, cell: (r) => r.scope },
    { key: "action", header: "Action", cell: (r) => <Badge tone={r.action === "enforce" ? "danger" : "warning"}>{r.action}</Badge> },
    {
      key: "del",
      header: "",
      align: "right",
      cell: (r) => (
        <Button size="sm" variant="ghost" onClick={() => void handleDeleteRule(r.id)} aria-label={`Delete ${r.name}`}>
          <Trash2 className="h-3.5 w-3.5 text-danger" />
        </Button>
      ),
    },
  ];

  const backupCols: ColumnDef<AdminBackupRun>[] = [
    { key: "id", header: "Run ID", mono: true, cell: (r) => r.id },
    { key: "trigger", header: "Trigger", cell: (r) => <Badge tone="neutral">{r.trigger}</Badge> },
    { key: "status", header: "Status", cell: (r) => <Badge tone={r.status === "completed" ? "healthy" : r.status === "failed" ? "danger" : "accent"}>{r.status}</Badge> },
    { key: "size", header: "Size", mono: true, align: "right", cell: (r) => `${(r.size_bytes / 1024).toFixed(1)} KiB` },
    { key: "sha", header: "SHA-256", mono: true, cell: (r) => (r.sha256 ? r.sha256.slice(0, 12) : "—") },
    { key: "time", header: "Created", mono: true, align: "right", cell: (r) => new Date(r.created_at).toLocaleString() },
  ];

  return (
    <div className="mx-auto max-w-[1320px] space-y-5 p-4 md:p-6">
      {msg ? <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[12px] text-healthy">{msg}</div> : null}
      {errMsg ? <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[12px] text-danger">{errMsg}</div> : null}

      <Panel>
        <PanelHeader
          title="Content Guardrails RE2 Ruleset"
          action={<Badge tone="accent"><ShieldAlert className="mr-1 inline h-3 w-3" />Linear-Time RE2</Badge>}
        />
        <form onSubmit={handleCreateRule} className="grid grid-cols-1 gap-3 border-b border-hairline p-4 md:grid-cols-6">
          <Input label="Rule Name" value={ruleName} onChange={(e) => setRuleName(e.target.value)} placeholder="Block Secret Token" required />
          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-medium text-secondary">Kind</label>
            <select value={ruleKind} onChange={(e) => setRuleKind(e.target.value as "keyword" | "regex")} className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary">
              <option value="keyword">keyword</option>
              <option value="regex">regex (RE2)</option>
            </select>
          </div>
          <Input label="Pattern" value={rulePattern} onChange={(e) => setRulePattern(e.target.value)} placeholder="keyword or \\bregex\\b" required className="tabular-mono" />
          <Input label="Category" value={ruleCategory} onChange={(e) => setRuleCategory(e.target.value)} placeholder="policy / pii" />
          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-medium text-secondary">Scope / Action</label>
            <div className="flex gap-1.5">
              <select value={ruleScope} onChange={(e) => setRuleScope(e.target.value as "pre" | "post" | "both")} className="h-8 w-1/2 rounded-control border border-hairline bg-panel px-1.5 text-[12px] text-primary">
                <option value="both">both</option>
                <option value="pre">pre</option>
                <option value="post">post</option>
              </select>
              <select value={ruleAction} onChange={(e) => setRuleAction(e.target.value as "shadow" | "enforce")} className="h-8 w-1/2 rounded-control border border-hairline bg-panel px-1.5 text-[12px] text-primary">
                <option value="enforce">enforce</option>
                <option value="shadow">shadow</option>
              </select>
            </div>
          </div>
          <div className="flex items-end">
            <Button type="submit" variant="primary" className="w-full" data-testid="add-guardrail-rule-btn">
              <Plus className="h-3.5 w-3.5" />
              <span>Add Rule</span>
            </Button>
          </div>
        </form>
        <div className="overflow-x-auto p-3">
          <DataTable columns={ruleCols} rows={rules} rowKey={(r) => r.id} emptyMessage="No guardrail rules defined." className="border-0" />
        </div>
      </Panel>

      <Panel className="p-5">
        <h2 className="text-[14px] font-medium text-primary">External Moderation Engine & S3/R2 Media / Backup Custody</h2>
        <form onSubmit={handleSaveOpsConfig} className="mt-4 space-y-4">
          <div className="grid grid-cols-1 gap-3 md:grid-cols-4">
            <div className="flex flex-col gap-1.5">
              <label className="text-[12px] font-medium text-secondary">Guardrails Mode</label>
              <select value={grMode} onChange={(e) => setGrMode(e.target.value)} className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary">
                <option value="off">off</option>
                <option value="shadow">shadow</option>
                <option value="enforce">enforce</option>
              </select>
            </div>
            <div className="flex flex-col gap-1.5">
              <label className="text-[12px] font-medium text-secondary">Failure Policy</label>
              <select value={grPolicy} onChange={(e) => setGrPolicy(e.target.value)} className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary">
                <option value="fail_open">fail_open</option>
                <option value="fail_closed">fail_closed</option>
              </select>
            </div>
            <Input label="External Moderation URL" value={extUrl} onChange={(e) => setExtUrl(e.target.value)} placeholder="https://api.openai.com/v1/moderations" className="tabular-mono" containerClassName="md:col-span-2" />
            <Input label="External Model" value={extModel} onChange={(e) => setExtModel(e.target.value)} placeholder="omni-moderation-latest" className="tabular-mono" />
            <Input label={settings?.guardrails?.has_external_api_key ? "External API Key (saved)" : "External API Key"} type="password" value={extKey} onChange={(e) => setExtKey(e.target.value)} />
            <Input label="Exempt Tiers (CSV)" value={exemptTiers} onChange={(e) => setExemptTiers(e.target.value)} placeholder="enterprise, internal" className="tabular-mono" />
            <Input label="Exempt Models (CSV)" value={exemptModels} onChange={(e) => setExemptModels(e.target.value)} placeholder="eval-model" className="tabular-mono" />
          </div>

          <div className="grid grid-cols-1 gap-4 border-t border-hairline pt-4 lg:grid-cols-2">
            <div className="space-y-2">
              <label className="flex items-center gap-2 text-[12px] font-medium text-primary">
                <input type="checkbox" checked={mediaEnabled} onChange={(e) => setMediaEnabled(e.target.checked)} />
                <span>White-Label Media S3/R2 Custody</span>
              </label>
              <div className="grid grid-cols-2 gap-2">
                <Input label="Endpoint" value={mediaEndpoint} onChange={(e) => setMediaEndpoint(e.target.value)} placeholder="https://<acct>.r2.cloudflarestorage.com" className="tabular-mono" containerClassName="col-span-2" />
                <Input label="Bucket" value={mediaBucket} onChange={(e) => setMediaBucket(e.target.value)} className="tabular-mono" />
                <Input label="Region" value={mediaRegion} onChange={(e) => setMediaRegion(e.target.value)} className="tabular-mono" />
                <Input label="Access Key ID" value={mediaAccessKey} onChange={(e) => setMediaAccessKey(e.target.value)} className="tabular-mono" />
                <Input label={settings?.media_s3?.has_secret ? "Secret (saved)" : "Secret Key"} type="password" value={mediaSecret} onChange={(e) => setMediaSecret(e.target.value)} />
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
                <Input label="Schedule (hours, 0=manual)" type="number" min="0" value={bkpScheduleHours} onChange={(e) => setBkpScheduleHours(e.target.value)} className="tabular-mono" />
                <Input label="Access Key ID" value={bkpAccessKey} onChange={(e) => setBkpAccessKey(e.target.value)} className="tabular-mono" />
                <Input label={settings?.backup_s3?.has_secret ? "Secret (saved)" : "Secret Key"} type="password" value={bkpSecret} onChange={(e) => setBkpSecret(e.target.value)} />
              </div>
            </div>
          </div>

          <div className="flex justify-end">
            <Button type="submit" variant="primary" disabled={busy}>Save Moderation & S3 Config</Button>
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
