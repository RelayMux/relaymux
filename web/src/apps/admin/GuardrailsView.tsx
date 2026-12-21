import { type FormEvent, useCallback, useEffect, useRef, useState } from "react";
import { Button, Input, Panel, PanelHeader } from "@/components/ui";
import { Checkbox, Select, SelectOption } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { AdminPageHeader } from "./AdminPageHeader";
import { GuardrailsEndpointsPanel } from "./GuardrailsEndpointsPanel";
import { GuardrailsRulesPanel } from "./GuardrailsRulesPanel";
import { GuardrailsTestPanel } from "./GuardrailsTestPanel";
import { adminEnumLabel } from "./adminEnums";
import { useAdminText } from "./i18n";
import type { AdminGuardrailStats, AdminGuardrailsSettings, AdminGuardrailsSettingsPatch, AdminSettingsPayload } from "./types";

function splitCSV(raw: string): string[] {
  return raw.split(",").map((item) => item.trim()).filter(Boolean);
}

export function GuardrailsView() {
  const ta = useAdminText();
  const [settings, setSettings] = useState<AdminGuardrailsSettings | null>(null);
  const [stats, setStats] = useState<{ data: AdminGuardrailStats; receivedAt: number } | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const saveInProgress = useRef(false);
  const statsRequest = useRef({ sequence: 0 });

  const refreshStats = useCallback(async () => {
    const polling = statsRequest.current;
    const request = ++polling.sequence;
    try {
      const data = await apiRequest<AdminGuardrailStats>("/api/v1/admin/guardrails/stats");
      if (request === polling.sequence) setStats({ data, receivedAt: Date.now() });
    } catch {
      if (request === polling.sequence) setStats(null);
    }
  }, []);

  useEffect(() => {
    let active = true;
    async function load() {
      try {
        const response = await apiRequest<AdminSettingsPayload>("/api/v1/admin/settings");
        if (active) setSettings(response.guardrails);
      } catch (err) {
        if (active) setLoadError(err instanceof ApiError ? err.message : "");
      }
    }
    void load();
    return () => { active = false; };
  }, []);

  useEffect(() => {
    const polling = statsRequest.current;
    void refreshStats();
    const timer = window.setInterval(() => void refreshStats(), 5000);
    return () => {
      window.clearInterval(timer);
      polling.sequence++;
    };
  }, [refreshStats]);

  async function saveGuardrails(guardrails: AdminGuardrailsSettingsPatch) {
    if (saveInProgress.current) throw new Error(ta("saving"));
    saveInProgress.current = true;
    setSaving(true);
    try {
      const response = await apiRequest<Pick<AdminSettingsPayload, "guardrails">>("/api/v1/admin/settings", {
        method: "PUT",
        body: { guardrails },
      });
      setSettings(response.guardrails);
      void refreshStats();
    } finally {
      saveInProgress.current = false;
      setSaving(false);
    }
  }

  return (
    <div className="w-full min-w-0 space-y-4 px-6 pt-3 pb-6">
      <AdminPageHeader section="guardrails" />
      {loadError !== null ? <p role="alert" className="text-[14px] text-arco-danger-6">{loadError || ta("guardrailsLoadFailed")}</p> : null}
      {settings ? (
        <>
          <GuardrailsPolicyForm settings={settings} saving={saving} onSave={saveGuardrails} />
          <GuardrailsEndpointsPanel
            settings={settings}
            stats={stats}
            saving={saving}
            onSave={saveGuardrails}
          />
          <GuardrailsTestPanel
            endpoints={settings.external_endpoints ?? []}
            hasLegacyEndpoint={Boolean(settings.external_url)}
            onTested={refreshStats}
          />
          <GuardrailsRulesPanel
            categories={settings.rule_categories ?? []}
            settingsBusy={saving}
            stats={stats?.data ?? null}
            onCategoriesChange={(rule_categories) => saveGuardrails({ rule_categories })}
            refreshStats={refreshStats}
          />
        </>
      ) : loadError === null ? <p role="status" className="text-[14px] text-arco-text-2">{ta("loadingLabel")}</p> : null}
    </div>
  );
}

function GuardrailsPolicyForm({
  settings, saving, onSave,
}: {
  settings: AdminGuardrailsSettings;
  saving: boolean;
  onSave: (patch: AdminGuardrailsSettingsPatch) => Promise<void>;
}) {
  const ta = useAdminText();
  const [mode, setMode] = useState(settings.mode ?? "off");
  const [policy, setPolicy] = useState(settings.failure_policy ?? "fail_open");
  const [stage, setStage] = useState(settings.external_stage ?? "pre_only");
  const [latestOnly, setLatestOnly] = useState(settings.check_latest_user_only ?? true);
  const [cacheTTL, setCacheTTL] = useState(String(settings.cache_ttl_sec ?? 300));
  const [exemptTiers, setExemptTiers] = useState((settings.exempt_tiers ?? []).join(", "));
  const [exemptModels, setExemptModels] = useState((settings.exempt_models ?? []).join(", "));
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");

  async function savePolicy(event: FormEvent) {
    event.preventDefault();
    if (saving || busy) return;
    setBusy(true);
    setMessage("");
    setError("");
    try {
      await onSave({
        mode,
        failure_policy: policy,
        external_stage: stage,
        check_latest_user_only: latestOnly,
        cache_ttl_sec: Number(cacheTTL),
        exempt_tiers: splitCSV(exemptTiers),
        exempt_models: splitCSV(exemptModels),
      });
      setMessage(ta("guardrailsSaved"));
    } catch (err) {
      setError(err instanceof ApiError ? err.message : ta("guardrailsSaveFailed"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Panel>
      <PanelHeader title={ta("guardrailsModerationTitle")} />
      <form onSubmit={savePolicy} className="grid grid-cols-1 gap-4 p-4 md:grid-cols-2 md:p-5 xl:grid-cols-4">
        <Select id="guardrails-mode" label={ta("guardrailsModeLabel")} value={mode} onChange={setMode}>
          <SelectOption value="off">{ta("guardrailsModeOff")}</SelectOption>
          <SelectOption value="shadow">{ta("guardrailsModeShadow")}</SelectOption>
          <SelectOption value="enforce">{ta("guardrailsModeEnforce")}</SelectOption>
        </Select>
        <Select id="guardrails-policy" label={ta("guardrailsPolicyLabel")} value={policy} onChange={setPolicy}>
          <SelectOption value="fail_open">{ta("guardrailsPolicyFailOpen")}</SelectOption>
          <SelectOption value="fail_closed">{ta("guardrailsPolicyFailClosed")}</SelectOption>
        </Select>
        <Select id="guardrails-ext-stage" label={ta("guardrailsExternalStage")} value={stage} onChange={setStage}>
          {["pre_only", "pre_and_post_async", "pre_and_post_sync"].map((value) => (
            <SelectOption key={value} value={value}>{adminEnumLabel(ta, value)}</SelectOption>
          ))}
        </Select>
        <Input id="guardrails-cache-ttl" label={ta("guardrailsCacheTTL")} type="number" min="0" max="3600" step="1"
          required value={cacheTTL} onChange={(event) => setCacheTTL(event.target.value)} className="tabular-mono" />
        <Input id="guardrails-exempt-tiers" label={ta("guardrailsExemptTiersLabel")}
          value={exemptTiers} onChange={(event) => setExemptTiers(event.target.value)} />
        <Input id="guardrails-exempt-models" label={ta("guardrailsExemptModelsLabel")}
          value={exemptModels} onChange={(event) => setExemptModels(event.target.value)} />
        <div className="flex items-center md:col-span-2">
          <Checkbox checked={latestOnly} onChange={(event) => setLatestOnly(event.target.checked)}>
            {ta("guardrailsLatestUser")}
          </Checkbox>
        </div>
        <div className="flex flex-wrap items-center justify-end gap-3 md:col-span-2 xl:col-span-4">
          {message ? <p role="status" className="mr-auto text-[13px] text-arco-success-6">{message}</p> : null}
          {error ? <p role="alert" className="mr-auto text-[13px] text-arco-danger-6">{error}</p> : null}
          <Button type="submit" variant="primary" loading={busy} disabled={saving} data-testid="save-guardrails-btn">
            {ta("saveGuardrailsConfig")}
          </Button>
        </div>
      </form>
    </Panel>
  );
}
