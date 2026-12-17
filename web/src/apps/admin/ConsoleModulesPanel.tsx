import { useCallback, useEffect, useState } from "react";
import { Button, Panel, PanelHeader } from "@/components/ui";
import { Checkbox } from "@/components/ui/form-controls";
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
  { key: "playground", labelKey: "modulePlayground" },
] as const;

export function ConsoleModulesPanel() {
  const ta = useAdminText();
  const [registrationEnabled, setRegistrationEnabled] = useState(false);
  const [modules, setModules] = useState<Record<string, boolean>>({});
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");

  const loadConfig = useCallback(async () => {
    const res = await apiRequest<AdminSettingsPayload>("/api/v1/admin/settings");
    const cfg = res.console_config;
    setRegistrationEnabled(Boolean(cfg?.registration_enabled));
    const next: Record<string, boolean> = {};
    for (const mod of PORTAL_MODULES) next[mod.key] = cfg?.portal_modules?.[mod.key] ?? true;
    setModules(next);
  }, []);

  useEffect(() => {
    void loadConfig();
  }, [loadConfig]);

  async function handleSaveConfig() {
    setErrMsg("");
    setMsg("");
    try {
      const portalModules: Record<string, boolean> = {};
      for (const mod of PORTAL_MODULES) portalModules[mod.key] = Boolean(modules[mod.key]);
      await apiRequest("/api/v1/admin/settings", {
        method: "PUT",
        body: {
          console_config: {
            registration_enabled: registrationEnabled,
            portal_modules: portalModules,
          },
        },
      });
      setMsg(ta("consoleConfigSavedMsg"));
      await loadConfig();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("consoleConfigSaveFailed"));
    }
  }

  return (
    <div className="space-y-4">
      <Panel>
        <PanelHeader
          title={ta("consoleModulesTitle")}
          subtitle={ta("consoleModulesDesc")}
          action={
            <Button type="button" size="sm" variant="primary" onClick={() => void handleSaveConfig()}>
              {ta("saveConsoleConfigBtn")}
            </Button>
          }
        />
        <div className="space-y-4 p-4 md:p-5">
          {msg ? (
            <div
              role="status"
              aria-live="polite"
              className="rounded-arco-medium bg-arco-success-light-1 px-3 py-2 text-[14px] text-arco-success-6"
            >
              {msg}
            </div>
          ) : null}
          {errMsg ? (
            <div
              role="alert"
              className="rounded-arco-medium bg-arco-danger-light-1 px-3 py-2 text-[14px] text-arco-danger-6"
            >
              {errMsg}
            </div>
          ) : null}
          <Checkbox
            checked={registrationEnabled}
            onChange={(e) => setRegistrationEnabled(e.target.checked)}
          >
            {ta("registrationEnabledLabel")}
          </Checkbox>
          <div className="border-t border-arco-border-2 pt-4">
            <div className="text-[12px] font-medium uppercase tracking-[0.06em] text-arco-text-3">
              {ta("portalModulesLabel")}
            </div>
            <div className="mt-3 space-y-3">
              {PORTAL_MODULES.map((mod) => (
                <div key={mod.key} className="flex items-center justify-between gap-3">
                  <Checkbox
                    checked={Boolean(modules[mod.key])}
                    onChange={(e) =>
                      setModules((prev) => ({ ...prev, [mod.key]: e.target.checked }))
                    }
                  >
                    {ta(mod.labelKey)}
                  </Checkbox>
                  <span className="text-[12px] text-arco-text-3 tabular-mono">{mod.key}</span>
                </div>
              ))}
            </div>
          </div>
        </div>
      </Panel>
      <ConsoleResourcesPanel />
    </div>
  );
}
