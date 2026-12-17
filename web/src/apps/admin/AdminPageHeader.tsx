import type { ReactNode } from "react";
import { useAdminText, type AdminMessageKey } from "./i18n";

export type AdminSection =
  | "dashboard"
  | "analytics"
  | "telemetry"
  | "logs"
  | "models"
  | "providers"
  | "users"
  | "billing"
  | "plugins"
  | "guardrails"
  | "ops"
  | "settings";

const SECTION_KEYS: Record<AdminSection, { title: AdminMessageKey; subtitle: AdminMessageKey }> = {
  dashboard: { title: "dashboard", subtitle: "sectionSubtitleDashboard" },
  analytics: { title: "marginAnalytics", subtitle: "sectionSubtitleAnalytics" },
  telemetry: { title: "modelTelemetry", subtitle: "sectionSubtitleTelemetry" },
  logs: { title: "requestLogs", subtitle: "logsSubtitle" },
  models: { title: "modelsRoutes", subtitle: "sectionSubtitleModels" },
  providers: { title: "providersEgress", subtitle: "sectionSubtitleProviders" },
  users: { title: "usersTiers", subtitle: "sectionSubtitleUsers" },
  billing: { title: "billingOps", subtitle: "sectionSubtitleBilling" },
  plugins: { title: "pluginsTasks", subtitle: "sectionSubtitlePlugins" },
  guardrails: { title: "guardrails", subtitle: "sectionSubtitleGuardrails" },
  ops: { title: "opsAudit", subtitle: "sectionSubtitleOps" },
  settings: { title: "settings", subtitle: "sectionSubtitleSettings" },
};

export function AdminPageHeader({
  section,
  actions,
}: {
  section: AdminSection;
  actions?: ReactNode;
}) {
  const ta = useAdminText();
  const meta = SECTION_KEYS[section];
  return (
    <div className="flex flex-wrap items-end justify-between gap-3">
      <div className="min-w-0 space-y-1">
        <h1 className="text-[22px] font-semibold text-primary md:text-[24px]">
          {ta(meta.title)}
        </h1>
        <p className="max-w-3xl text-[14px] leading-5 text-secondary">
          {ta(meta.subtitle)}
        </p>
      </div>
      {actions ? (
        <div className="flex flex-wrap items-center gap-2">{actions}</div>
      ) : null}
    </div>
  );
}
