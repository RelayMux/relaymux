import { useCallback, useEffect, useState } from "react";
import { Button, Panel } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import type { AdminSettingsPayload } from "./types";

const PORTAL_MODULES = [
  { key: "overview", label: "Overview" },
  { key: "models", label: "Models & Pricing" },
  { key: "keys", label: "API Keys" },
  { key: "usage", label: "Usage Logs" },
  { key: "tasks", label: "Async Tasks & Media" },
  { key: "billing", label: "Billing & Subscriptions" },
  { key: "playground", label: "Playground" },
] as const;

export function ConsoleModulesPanel() {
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
      setMsg("Console registration and portal module visibility saved.");
      await loadConfig();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to save console configuration");
    }
  }

  return (
    <Panel className="h-fit p-5">
      <h2 className="text-[14px] font-medium text-primary">Console Registration &amp; Portal Modules</h2>
      <p className="mt-1 text-[12px] text-secondary">
        Admin veto authority over customer-visible portal modules.
      </p>
      {msg ? (
        <div className="mt-3 rounded-control border border-healthy-border bg-healthy-subtle px-3 py-1.5 text-[12px] text-healthy">
          {msg}
        </div>
      ) : null}
      {errMsg ? (
        <div role="alert" className="mt-3 rounded-control border border-danger-border bg-danger-subtle px-3 py-1.5 text-[12px] text-danger">
          {errMsg}
        </div>
      ) : null}
      <div className="mt-4 space-y-2.5">
        <label className="flex items-center gap-2 text-[12px] font-medium text-primary">
          <input
            type="checkbox"
            checked={registrationEnabled}
            onChange={(e) => setRegistrationEnabled(e.target.checked)}
          />
          <span>Self-service registration enabled (default off)</span>
        </label>
        <div className="border-t border-hairline pt-3 text-[12px] font-medium text-secondary">
          Portal Modules
        </div>
        {PORTAL_MODULES.map((mod) => (
          <label key={mod.key} className="flex items-center gap-2 text-[12px] text-secondary">
            <input
              type="checkbox"
              checked={Boolean(modules[mod.key])}
              onChange={(e) => setModules((prev) => ({ ...prev, [mod.key]: e.target.checked }))}
            />
            <span>{mod.label}</span>
            <span className="ml-auto text-[11px] text-tertiary tabular-mono">{mod.key}</span>
          </label>
        ))}
        <div className="flex justify-end border-t border-hairline pt-3">
          <Button type="button" variant="primary" onClick={() => void handleSaveConfig()}>
            Save Console Configuration
          </Button>
        </div>
      </div>
    </Panel>
  );
}
