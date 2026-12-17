import { useCallback, useEffect, useState } from "react";
import { Button, Panel } from "@/components/ui";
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
      <Panel className="h-fit p-5 md:p-6">
        <h2 className="text-[16px] font-semibold text-primary">{ta("consoleModulesTitle")}</h2>
        <p className="mt-1 text-[14px] leading-5 text-secondary">
          {ta("consoleModulesDesc")}
        </p>
        {msg ? (
          <div className="mt-3 rounded-control border border-healthy-border bg-healthy-subtle px-3 py-1.5 text-[14px] text-healthy">
            {msg}
          </div>
        ) : null}
        {errMsg ? (
          <div role="alert" className="mt-3 rounded-control border border-danger-border bg-danger-subtle px-3 py-1.5 text-[14px] text-danger">
            {errMsg}
          </div>
        ) : null}
        <div className="mt-4 space-y-3">
          <label className="flex items-center gap-2 text-[14px] font-medium text-primary">
            <input
              type="checkbox"
              checked={registrationEnabled}
              onChange={(e) => setRegistrationEnabled(e.target.checked)}
            />
            <span>{ta("registrationEnabledLabel")}</span>
          </label>
          <div className="border-t border-hairline pt-3 text-[14px] font-semibold text-secondary">
            {ta("portalModulesLabel")}
          </div>
          {PORTAL_MODULES.map((mod) => (
            <label key={mod.key} className="flex items-center gap-2 text-[14px] text-secondary">
              <input
                type="checkbox"
                checked={Boolean(modules[mod.key])}
                onChange={(e) => setModules((prev) => ({ ...prev, [mod.key]: e.target.checked }))}
              />
              <span>{ta(mod.labelKey)}</span>
              <span className="ml-auto text-[12px] text-tertiary tabular-mono">{mod.key}</span>
            </label>
          ))}
          <div className="flex justify-end border-t border-hairline pt-3">
            <Button type="button" variant="primary" onClick={() => void handleSaveConfig()}>
              {ta("saveConsoleConfigBtn")}
            </Button>
          </div>
        </div>
      </Panel>
      <ConsoleResourcesPanel />
    </div>
  );
}
