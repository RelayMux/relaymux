import { useCallback, useEffect, useState } from "react";
import { Button, Panel, PanelHeader } from "@/components/ui";
import { Checkbox, TextArea } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { ConsoleResourcesPanel } from "./ConsoleResourcesPanel";
import { useAdminText } from "./i18n";
import type { AdminSettingsPayload } from "./types";

const PORTAL_MODULES = [
  { key: "overview", labelKey: "moduleOverview" },
  { key: "models", labelKey: "moduleModels" },
  { key: "keys", labelKey: "moduleKeys" },
  { key: "usage", labelKey: "moduleUsage" },
  { key: "tasks", labelKey: "moduleTasks" },
  { key: "billing", labelKey: "moduleBilling" },
  { key: "plans", labelKey: "modulePlans" },
  { key: "playground", labelKey: "modulePlayground" },
] as const;

export function ConsoleModulesPanel() {
  const ta = useAdminText();
  const [registrationEnabled, setRegistrationEnabled] = useState(false);
  const [modules, setModules] = useState<Record<string, boolean>>({});
  const [corsOriginsText, setCorsOriginsText] = useState("");
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [loaded, setLoaded] = useState(false);
  const [saving, setSaving] = useState(false);

  const loadConfig = useCallback(async () => {
    const res = await apiRequest<AdminSettingsPayload>("/api/v1/admin/settings");
    const cfg = res.console_config;
    setRegistrationEnabled(Boolean(cfg?.registration_enabled));
    const next: Record<string, boolean> = {};
    for (const mod of PORTAL_MODULES) next[mod.key] = cfg?.portal_modules?.[mod.key] ?? true;
    setModules(next);
    setCorsOriginsText((cfg?.cors_allowed_origins ?? []).join("\n"));
    setLoaded(true);
  }, []);

  useEffect(() => {
    void loadConfig().catch((err: unknown) => {
      setErrMsg(err instanceof ApiError ? err.message : ta("consoleConfigLoadFailed"));
    });
  }, [loadConfig, ta]);

  async function handleSaveConfig() {
    setErrMsg("");
    setMsg("");
    setSaving(true);
    try {
      const portalModules: Record<string, boolean> = {};
      for (const mod of PORTAL_MODULES) portalModules[mod.key] = Boolean(modules[mod.key]);
      const corsAllowedOrigins = corsOriginsText
        .split(/[\n,]+/)
        .map((s) => s.trim())
        .filter(Boolean);
      await apiRequest("/api/v1/admin/settings", {
        method: "PUT",
        body: {
          console_config: {
            registration_enabled: registrationEnabled,
            portal_modules: portalModules,
            cors_allowed_origins: corsAllowedOrigins,
          },
        },
      });
      setMsg(ta("consoleConfigSavedMsg"));
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("consoleConfigSaveFailed"));
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="space-y-4">
      <Panel>
        <PanelHeader
          title={ta("consoleModulesTitle")}
          subtitle={ta("consoleModulesDesc")}
          action={
            <Button type="button" size="sm" variant="primary" disabled={!loaded || saving} onClick={() => void handleSaveConfig()}>
              {ta("saveConsoleConfigBtn")}
            </Button>
          }
        />
        <div className="space-y-4 p-4 md:p-5">
          {msg ? (
            <div
              role="status"
              aria-live="polite"
              className="rounded-md bg-positive-bg px-3 py-2 text-[14px] text-positive-fg"
            >
              {msg}
            </div>
          ) : null}
          {errMsg ? (
            <div
              role="alert"
              className="rounded-md bg-negative-bg px-3 py-2 text-[14px] text-negative-fg"
            >
              {errMsg}
            </div>
          ) : null}
          <Checkbox
            checked={registrationEnabled}
            disabled={!loaded || saving}
            onChange={(e) => setRegistrationEnabled(e.target.checked)}
          >
            {ta("registrationEnabledLabel")}
          </Checkbox>
          <div className="border-t border-border pt-4">
            <div className="text-[12px] font-medium uppercase tracking-[0.06em] text-fg-2">
              {ta("portalModulesLabel")}
            </div>
            <div className="mt-3 space-y-3">
              {PORTAL_MODULES.map((mod) => (
                <div key={mod.key} className="flex items-center justify-between gap-3">
                  <Checkbox
                    checked={Boolean(modules[mod.key])}
                    disabled={!loaded || saving}
                    data-testid={mod.key === "plans" ? "console-module-plans" : undefined}
                    aria-describedby={mod.key === "plans" ? "console-module-plans-hint" : undefined}
                    onChange={(e) =>
                      setModules((prev) => ({ ...prev, [mod.key]: e.target.checked }))
                    }
                  >
                    {ta(mod.labelKey)}
                  </Checkbox>
                  <span className="text-[12px] text-fg-2 tabular-mono">{mod.key}</span>
                </div>
              ))}
              <p id="console-module-plans-hint" className="text-[12px] text-fg-2">
                {ta("modulePlansHint")}
              </p>
            </div>
          </div>
          <div className="border-t border-border pt-4">
            <TextArea
              id="console-cors-origins"
              label={ta("corsAllowedOriginsLabel")}
              value={corsOriginsText}
              disabled={!loaded || saving}
              placeholder={ta("corsAllowedOriginsPlaceholder")}
              onChange={(e) => setCorsOriginsText(e.target.value)}
              rows={3}
              className="tabular-mono"
            />
            <p className="mt-1.5 text-[12px] text-fg-2">
              {ta("corsAllowedOriginsHint")}
            </p>
          </div>
        </div>
      </Panel>
      <ConsoleResourcesPanel />
    </div>
  );
}
