import { type FormEvent, useCallback, useEffect, useState } from "react";
import { Button, Input, Panel, PanelHeader } from "@/components/ui";
import { Checkbox, Select, SelectOption } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { AdminPageHeader } from "./AdminPageHeader";
import { GuardrailsRulesPanel } from "./GuardrailsRulesPanel";
import { GuardrailsTestPanel } from "./GuardrailsTestPanel";
import { adminEnumLabel } from "./adminEnums";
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
  const [extProvider, setExtProvider] = useState("openai_moderation");
  const [extStage, setExtStage] = useState("pre_only");
  const [latestOnly, setLatestOnly] = useState(true);
  const [cacheTTL, setCacheTTL] = useState("300");
  const [blockControversial, setBlockControversial] = useState(false);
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
    setExtProvider(sRes.guardrails?.external_provider ?? "openai_moderation");
    setExtStage(sRes.guardrails?.external_stage ?? "pre_only");
    setLatestOnly(sRes.guardrails?.check_latest_user_only ?? true);
    setCacheTTL(String(sRes.guardrails?.cache_ttl_sec ?? 300));
    setBlockControversial(sRes.guardrails?.block_controversial ?? false);
    setExemptTiers((sRes.guardrails?.exempt_tiers || []).join(", "));
    setExemptModels((sRes.guardrails?.exempt_models || []).join(", "));
  }, []);

  useEffect(() => {
    void load().catch((error: unknown) => setErrMsg(error instanceof ApiError ? error.message : ta("guardrailsLoadFailed")));
  }, [load, ta]);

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
            external_provider: extProvider,
            external_stage: extStage,
            check_latest_user_only: latestOnly,
            cache_ttl_sec: Number(cacheTTL),
            block_controversial: blockControversial,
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
    <div className="w-full min-w-0 space-y-4 px-6 pt-3 pb-6">
      <AdminPageHeader section="guardrails" />
      {msg ? (
        <div className="rounded-arco-medium bg-arco-success-light-1 px-3 py-2 text-[14px] text-arco-success-6">
          {msg}
        </div>
      ) : null}
      {errMsg ? (
        <div role="alert" className="rounded-arco-medium bg-arco-danger-light-1 px-3 py-2 text-[14px] text-arco-danger-6">
          {errMsg}
        </div>
      ) : null}

      <GuardrailsRulesPanel />

      <Panel>
        <PanelHeader title={ta("guardrailsModerationTitle")} />
        <form onSubmit={handleSaveGuardrails} className="grid grid-cols-1 gap-4 p-4 md:grid-cols-2 md:p-5 xl:grid-cols-4">
          <Select id="guardrails-mode" label={ta("guardrailsModeLabel")} value={grMode} onChange={setGrMode}>
            <SelectOption value="off">{ta("guardrailsModeOff")}</SelectOption>
            <SelectOption value="shadow">{ta("guardrailsModeShadow")}</SelectOption>
            <SelectOption value="enforce">{ta("guardrailsModeEnforce")}</SelectOption>
          </Select>
          <Select id="guardrails-policy" label={ta("guardrailsPolicyLabel")} value={grPolicy} onChange={setGrPolicy}>
            <SelectOption value="fail_open">{ta("guardrailsPolicyFailOpen")}</SelectOption>
            <SelectOption value="fail_closed">{ta("guardrailsPolicyFailClosed")}</SelectOption>
          </Select>
          <Select id="guardrails-ext-provider" label={ta("guardrailsExternalProvider")} value={extProvider} onChange={setExtProvider}>
            {["openai_moderation", "openai_chat_guard", "custom_classifier"].map((provider) => (
              <SelectOption key={provider} value={provider}>{adminEnumLabel(ta, provider)}</SelectOption>
            ))}
          </Select>
          <Select id="guardrails-ext-stage" label={ta("guardrailsExternalStage")} value={extStage} onChange={setExtStage}>
            {["pre_only", "pre_and_post_async", "pre_and_post_sync"].map((stage) => (
              <SelectOption key={stage} value={stage}>{adminEnumLabel(ta, stage)}</SelectOption>
            ))}
          </Select>
          <Input
            id="guardrails-ext-url"
            label={ta("guardrailsExtUrlLabel")}
            value={extUrl}
            onChange={(e) => setExtUrl(e.target.value)}
            placeholder={extProvider === "openai_moderation" ? "https://api.openai.com/v1/moderations" :
              extProvider === "openai_chat_guard" ? "https://guard.example.net/v1/chat/completions" : "https://guard.example.net/classify"}
            className="tabular-mono"
            containerClassName="md:col-span-2"
          />
          <Input
            id="guardrails-ext-model"
            label={ta("guardrailsExtModelLabel")}
            value={extModel}
            onChange={(e) => setExtModel(e.target.value)}
            placeholder={extProvider === "openai_moderation" ? "omni-moderation-latest" : undefined}
            className="tabular-mono"
          />
          <Input
            id="guardrails-ext-key"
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
            id="guardrails-ext-timeout"
            label={ta("externalTimeout")}
            type="number"
            min="0"
            max="10000"
            value={extTimeoutMs}
            onChange={(e) => setExtTimeoutMs(e.target.value)}
            className="tabular-mono"
          />
          <Input
            id="guardrails-cache-ttl"
            label={ta("guardrailsCacheTTL")}
            type="number"
            min="0"
            max="3600"
            step="1"
            required
            value={cacheTTL}
            onChange={(e) => setCacheTTL(e.target.value)}
            className="tabular-mono"
          />
          <Input
            id="guardrails-exempt-tiers"
            label={ta("guardrailsExemptTiersLabel")}
            value={exemptTiers}
            onChange={(e) => setExemptTiers(e.target.value)}
            placeholder="enterprise, internal"
            className="tabular-mono"
          />
          <Input
            id="guardrails-exempt-models"
            label={ta("guardrailsExemptModelsLabel")}
            value={exemptModels}
            onChange={(e) => setExemptModels(e.target.value)}
            placeholder="eval-model"
            className="tabular-mono"
          />
          <div className="flex flex-wrap items-center gap-4 md:col-span-2 xl:col-span-4">
            <Checkbox checked={latestOnly} onChange={(e) => setLatestOnly(e.target.checked)}>
              {ta("guardrailsLatestUser")}
            </Checkbox>
            {extProvider === "openai_chat_guard" ? (
              <Checkbox checked={blockControversial} onChange={(e) => setBlockControversial(e.target.checked)}>
                {ta("guardrailsBlockControversial")}
              </Checkbox>
            ) : null}
          </div>
          <div className="flex items-end justify-end md:col-span-2 xl:col-span-4">
            <Button type="submit" variant="primary" loading={busy} disabled={busy || !settings} data-testid="save-guardrails-btn">
              {ta("saveGuardrailsConfig")}
            </Button>
          </div>
        </form>
      </Panel>
      <GuardrailsTestPanel />
    </div>
  );
}
