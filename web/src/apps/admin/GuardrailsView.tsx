import { type FormEvent, useCallback, useEffect, useState } from "react";
import { Button, Input, Panel } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { AdminPageHeader } from "./AdminPageHeader";
import { GuardrailsRulesPanel } from "./GuardrailsRulesPanel";
import { useAdminText } from "./i18n";
import type { AdminSettingsPayload } from "./types";

function splitCSV(raw: string): string[] {
  return raw
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean);
}

export function GuardrailsView() {
  const ta = useAdminText();
  const [settings, setSettings] = useState<AdminSettingsPayload | null>(null);
  const [grMode, setGrMode] = useState("off");
  const [grPolicy, setGrPolicy] = useState("fail_open");
  const [extUrl, setExtUrl] = useState("");
  const [extModel, setExtModel] = useState("");
  const [extKey, setExtKey] = useState("");
  const [extTimeoutMs, setExtTimeoutMs] = useState("2000");
  const [exemptTiers, setExemptTiers] = useState("");
  const [exemptModels, setExemptModels] = useState("");
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    const sRes = await apiRequest<AdminSettingsPayload>("/api/v1/admin/settings");
    setSettings(sRes);
    setGrMode(sRes.guardrails?.mode || "off");
    setGrPolicy(sRes.guardrails?.failure_policy || "fail_open");
    setExtUrl(sRes.guardrails?.external_url || "");
    setExtModel(sRes.guardrails?.external_model || "");
    setExtTimeoutMs(String(sRes.guardrails?.external_timeout_ms || 2000));
    setExemptTiers((sRes.guardrails?.exempt_tiers || []).join(", "));
    setExemptModels((sRes.guardrails?.exempt_models || []).join(", "));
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
      setErrMsg(err instanceof ApiError ? err.message : ta("guardrailsSaveFailed"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="mx-auto max-w-[1320px] space-y-6 p-4 md:p-6">
      <AdminPageHeader section="guardrails" />
      {msg ? (
        <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[14px] text-healthy">
          {msg}
        </div>
      ) : null}
      {errMsg ? (
        <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[14px] text-danger">
          {errMsg}
        </div>
      ) : null}

      <GuardrailsRulesPanel />

      <Panel className="p-5">
        <h2 className="text-[16px] font-semibold text-primary">{ta("guardrailsModerationTitle")}</h2>
        <form onSubmit={handleSaveGuardrails} className="mt-4 grid grid-cols-1 gap-3 md:grid-cols-4">
          <div className="flex flex-col gap-1.5">
            <label htmlFor="guardrails-mode" className="text-[12px] font-medium text-secondary">{ta("guardrailsModeLabel")}</label>
            <select
              id="guardrails-mode"
              value={grMode}
              onChange={(e) => setGrMode(e.target.value)}
              className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
            >
              <option value="off">{ta("guardrailsModeOff")}</option>
              <option value="shadow">{ta("guardrailsModeShadow")}</option>
              <option value="enforce">{ta("guardrailsModeEnforce")}</option>
            </select>
          </div>
          <div className="flex flex-col gap-1.5">
            <label htmlFor="guardrails-policy" className="text-[12px] font-medium text-secondary">{ta("guardrailsPolicyLabel")}</label>
            <select
              id="guardrails-policy"
              value={grPolicy}
              onChange={(e) => setGrPolicy(e.target.value)}
              className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
            >
              <option value="fail_open">{ta("guardrailsPolicyFailOpen")}</option>
              <option value="fail_closed">{ta("guardrailsPolicyFailClosed")}</option>
            </select>
          </div>
          <Input
            label={ta("guardrailsExtUrlLabel")}
            value={extUrl}
            onChange={(e) => setExtUrl(e.target.value)}
            placeholder="https://api.openai.com/v1/moderations"
            className="tabular-mono"
            containerClassName="md:col-span-2"
          />
          <Input
            label={ta("guardrailsExtModelLabel")}
            value={extModel}
            onChange={(e) => setExtModel(e.target.value)}
            placeholder="omni-moderation-latest"
            className="tabular-mono"
          />
          <Input
            label={
              settings?.guardrails?.has_external_api_key
                ? `${ta("guardrailsExtKeyLabel")} (${ta("savedWord")})`
                : ta("guardrailsExtKeyLabel")
            }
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
            label={ta("guardrailsExemptTiersLabel")}
            value={exemptTiers}
            onChange={(e) => setExemptTiers(e.target.value)}
            placeholder="enterprise, internal"
            className="tabular-mono"
          />
          <Input
            label={ta("guardrailsExemptModelsLabel")}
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
    </div>
  );
}
