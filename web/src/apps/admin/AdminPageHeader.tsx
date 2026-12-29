import type { ReactNode } from "react";
import { PageHeader } from "@/components/ui";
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
  | "compute"
  | "guardrails"
  | "runtime"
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
  compute: { title: "managedCompute", subtitle: "sectionSubtitleCompute" },
  guardrails: { title: "guardrails", subtitle: "sectionSubtitleGuardrails" },
  runtime: { title: "runtimeOps", subtitle: "sectionSubtitleRuntimeOps" },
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
    <PageHeader
      title={ta(meta.title)}
      actions={actions}
    />
  );
}
