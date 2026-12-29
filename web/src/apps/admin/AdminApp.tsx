import {
  Activity,
  BarChart3,
  Cpu,
  CreditCard,
  Database,
  Gauge,
  GitBranch,
  LayoutDashboard,
  LogOut,
  ScrollText,
  Server,
  Settings,
  ShieldCheck,
  Users,
} from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { AppShell, type NavItem } from "@/components/shell/app-shell";
import { AuthGate } from "@/components/shell/auth-gate";
import { Button, Panel, SkeletonBar, type CommandPaletteItem } from "@/components/ui";
import { useI18n } from "@/i18n";
import { apiRequest, fetchSession, fetchSetupStatus, logoutSession, type SessionState } from "@/lib/api";
import type { BrandConfig } from "@/lib/brand";
import { buildSurfacePath, resolveNestedTab, resolveSubSection } from "@/lib/router";
import { BillingOpsView } from "./BillingOpsView";
import { ComputeView } from "./ComputeView";
import { DashboardView } from "./DashboardView";
import { GuardrailsView } from "./GuardrailsView";
import { useStableAdminText } from "./adminStableText";
import { MarginAnalyticsView } from "./MarginAnalyticsView";
import { ModelTelemetryView } from "./ModelTelemetryView";
import { ModelsRoutesView } from "./ModelsRoutesView";
import { OpsAuditView } from "./OpsAuditView";
import { PluginsTasksView } from "./PluginsTasksView";
import { ProvidersView } from "./ProvidersView";
import { RequestLogsView } from "./RequestLogsView";
import { RuntimeOpsView } from "./RuntimeOpsView";
import { SettingsTabsView } from "./SettingsTabsView";
import { UsersTiersView } from "./UsersTiersView";
import type { LogsDrilldown, LogsDrilldownInput } from "./telemetry";
import { UPDATE_API, type UpdateStatus } from "./types-upgrade";

const ADMIN_SECTIONS = [
  "dashboard",
  "analytics",
  "telemetry",
  "logs",
  "models",
  "providers",
  "users",
  "billing",
  "plugins",
  "compute",
  "guardrails",
  "ops",
  "settings",
] as const;

const SETTINGS_TABS = ["brand", "announcements", "commerce", "security"] as const;
const OPS_TABS = ["backups", "status", "audit", "upgrade"] as const;
const OPS_SUB_ROUTES = ["runtime", ...OPS_TABS] as const;

export default function AdminApp({
  brand,
  pathname,
  onNavigate,
}: {
  brand: BrandConfig;
  pathname: string;
  onNavigate: (path: string, replace?: boolean) => void;
}) {
  const { t } = useI18n();
  const ta = useStableAdminText();
  const rawSection = resolveSubSection(pathname, "admin", ADMIN_SECTIONS, "dashboard");
  const settingsTab = resolveNestedTab(pathname, "/admin/settings", SETTINGS_TABS, "brand");
  const opsSub = resolveNestedTab(pathname, "/admin/ops", OPS_SUB_ROUTES, "backups");
  const isRuntimeOps = rawSection === "ops" && opsSub === "runtime";
  const section = isRuntimeOps ? "runtime" : rawSection;
  const opsTab = opsSub === "runtime" ? "backups" : opsSub;
  const [session, setSession] = useState<SessionState | null>(null);
  const [checkingAuth, setCheckingAuth] = useState(true);
  const [createModelSignal, setCreateModelSignal] = useState(0);
  const [exportCsvSignal, setExportCsvSignal] = useState(0);
  const [logsDrilldown, setLogsDrilldown] = useState<LogsDrilldown | null>(null);
  const [updateStatus, setUpdateStatus] = useState<UpdateStatus | null>(null);
  const [updateCheck, setUpdateCheck] = useState<"loading" | "ready" | "failed">("loading");
  const adminId = session?.user.id;

  useEffect(() => {
    if (!adminId) return;
    let active = true;
    void apiRequest<UpdateStatus>(`${UPDATE_API}/status`).then(
      (status) => {
        if (!active) return;
        setUpdateStatus(status);
        setUpdateCheck("ready");
      },
      () => {
        if (active) setUpdateCheck("failed");
      },
    );
    return () => {
      active = false;
    };
  }, [adminId]);

  async function checkForUpdate() {
    setUpdateCheck("loading");
    try {
      setUpdateStatus(await apiRequest<UpdateStatus>(`${UPDATE_API}/status?refresh=1`));
      setUpdateCheck("ready");
    } catch {
      setUpdateCheck("failed");
    }
  }

  useEffect(() => {
    const clean = pathname.split("?")[0].split("#")[0].replace(/\/+$/, "");
    if (session && clean === "/admin") {
      onNavigate("/admin/dashboard");
    }
  }, [pathname, onNavigate, session]);

  function navigateSection(id: string) {
    if (id === "logs") setLogsDrilldown(null);
    if (id === "runtime") {
      onNavigate(buildSurfacePath("admin", "ops/runtime", ""));
      return;
    }
    onNavigate(buildSurfacePath("admin", id, ""));
  }

  const handleCreateModelHandled = useCallback(() => setCreateModelSignal(0), []);
  const handleExportHandled = useCallback(() => setExportCsvSignal(0), []);

  function handleTelemetryDrilldown(drilldown: LogsDrilldownInput) {
    setLogsDrilldown((prev) => ({ ...drilldown, id: (prev?.id ?? 0) + 1 }));
    onNavigate(buildSurfacePath("admin", "logs", ""));
  }

  const reloadSession = useCallback(async () => {
    const s = await fetchSession();
    if (s && s.user.role === "admin") {
      setSession(s);
    } else {
      setSession(null);
    }
  }, []);

  useEffect(() => {
    let active = true;
    void Promise.allSettled([fetchSetupStatus(), fetchSession()]).then(([setup, auth]) => {
      if (!active) return;
      if (setup.status === "fulfilled" && setup.value.needs_setup) {
        onNavigate("/setup", true);
        return;
      }
      if (auth.status === "fulfilled" && auth.value?.user.role === "admin") {
        setSession(auth.value);
      }
      setCheckingAuth(false);
    });
    return () => {
      active = false;
    };
  }, [onNavigate]);

  async function handleSignOut() {
    await logoutSession();
    setSession(null);
    setUpdateStatus(null);
    setUpdateCheck("loading");
  }

  if (checkingAuth) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-bg p-6">
        <Panel className="w-full max-w-[360px] p-5">
          <div className="space-y-3">
            <SkeletonBar className="h-5 w-1/2" />
            <SkeletonBar className="h-8 w-full" />
          </div>
        </Panel>
      </div>
    );
  }

  if (!session) {
    return (
      <AuthGate
        brand={brand}
        title={ta("signInTitle")}
        subtitle={ta("signInSubtitle")}
        requireAdmin
        onAuthenticated={(s) => setSession(s)}
        onNavigate={onNavigate}
      />
    );
  }

  const navItems: NavItem[] = [
    { id: "dashboard", label: ta("dashboard"), icon: <LayoutDashboard className="h-4 w-4" />, group: ta("groupObserve") },
    { id: "analytics", label: ta("marginAnalytics"), icon: <BarChart3 className="h-4 w-4" />, group: ta("groupObserve") },
    { id: "telemetry", label: ta("modelTelemetry"), icon: <Activity className="h-4 w-4" />, group: ta("groupObserve") },
    { id: "logs", label: ta("requestLogs"), icon: <ScrollText className="h-4 w-4" />, group: ta("groupObserve") },
    { id: "models", label: ta("modelsRoutes"), icon: <GitBranch className="h-4 w-4" />, group: ta("groupCore") },
    { id: "providers", label: ta("providersEgress"), icon: <Server className="h-4 w-4" />, group: ta("groupCore") },
    { id: "users", label: ta("usersTiers"), icon: <Users className="h-4 w-4" />, group: ta("groupCommerce") },
    { id: "billing", label: ta("billingOps"), icon: <CreditCard className="h-4 w-4" />, group: ta("groupCommerce") },
    { id: "runtime", label: ta("runtimeOps"), icon: <Gauge className="h-4 w-4" />, group: ta("groupRuntime") },
    { id: "plugins", label: ta("pluginsTasks"), icon: <Cpu className="h-4 w-4" />, group: ta("groupRuntime") },
    { id: "compute", label: ta("managedCompute"), icon: <Server className="h-4 w-4" />, group: ta("groupRuntime") },
    { id: "guardrails", label: ta("guardrails"), icon: <ShieldCheck className="h-4 w-4" />, group: ta("groupRuntime") },
    { id: "ops", label: ta("opsAudit"), icon: <Database className="h-4 w-4" />, group: ta("groupRuntime") },
    { id: "settings", label: ta("settings"), icon: <Settings className="h-4 w-4" />, group: ta("groupSystem") },
  ];

  const activeNav = navItems.find((n) => n.id === section) ?? navItems[0];

  const commandItems: CommandPaletteItem[] = [
    ...navItems.map((item) => ({
      id: `admin-${item.id}`,
      label: item.label,
      group: ta("commandNavGroup"),
      keywords: [item.id],
      onSelect: () => navigateSection(item.id),
    })),
    {
      id: "admin-action-new-model",
      label: ta("addModel"),
      group: ta("commandNavGroup"),
      keywords: ["create", "model"],
      onSelect: () => {
        navigateSection("models");
        setCreateModelSignal((n) => n + 1);
      },
    },
    {
      id: "admin-action-export-csv",
      label: ta("exportCsv"),
      group: ta("commandNavGroup"),
      keywords: ["analytics", "margin", "csv"],
      onSelect: () => {
        navigateSection("analytics");
        setExportCsvSignal((n) => n + 1);
      },
    },
    {
      id: "admin-goto-portal",
      label: t("common.portal"),
      group: ta("commandNavGroup"),
      keywords: ["portal"],
      onSelect: () => onNavigate("/portal"),
    },
    {
      id: "admin-goto-docs",
      label: t("common.docs"),
      group: ta("commandNavGroup"),
      keywords: ["docs"],
      onSelect: () => onNavigate("/docs"),
    },
  ];

  return (
    <AppShell
      brand={brand}
      consoleLabel={ta("breadcrumbRoot")}
      breadcrumbRoot={ta("breadcrumbRoot")}
      breadcrumbCurrent={activeNav.label}
      navItems={navItems}
      activeNavId={section}
      onSelectNav={navigateSection}
      searchPlaceholder={ta("searchPlaceholder")}
      onNavigateSurface={onNavigate}
      commandItems={commandItems}
      sidebarVersionSlot={updateStatus ? (
        <button
          type="button"
          className="flex max-w-full items-center gap-1.5 rounded-md px-1 text-[11px] text-fg-2 hover:bg-hover hover:text-fg"
          title={`${ta("upgradeTitle")} · ${updateStatus.current_version}`}
          aria-label={[ta("upgradeTitle"), updateStatus.current_version, updateStatus.has_update && ta("upgradeAvailable")].filter(Boolean).join(" · ")}
          data-testid="sidebar-version"
          onClick={() => onNavigate("/admin/ops/upgrade")}
        >
          <span className="truncate font-mono tabular-nums">{updateStatus.current_version}</span>
          {updateStatus.has_update ? (
            <span aria-hidden="true" data-testid="update-available-dot" className="size-2 shrink-0 rounded-full bg-negative-fg" />
          ) : null}
        </button>
      ) : undefined}
      sidebarFooter={
        <div className="space-y-2">
          <div className="flex items-center justify-between gap-2">
            <div className="min-w-0">
              <div className="truncate text-[12px] text-fg">{session.user.email}</div>
              <div className="truncate text-[12px] text-fg-2">{ta("adminRole")}</div>
            </div>
            <Button size="icon" variant="ghost" onClick={handleSignOut} aria-label={t("common.signOut")}>
              <LogOut className="h-3.5 w-3.5" />
            </Button>
          </div>
          <div className="flex items-center gap-1.5">
            <Button size="sm" variant="secondary" className="flex-1" onClick={() => onNavigate("/portal")}>
              {t("common.portal")}
            </Button>
            <Button size="sm" variant="secondary" className="flex-1" onClick={() => onNavigate("/docs")}>
              {t("common.docs")}
            </Button>
          </div>
        </div>
      }
    >
      {section === "dashboard" ? (
        <DashboardView ta={ta} onNavigateSection={navigateSection} />
      ) : section === "analytics" ? (
        <MarginAnalyticsView
          exportSignal={exportCsvSignal}
          onExportHandled={handleExportHandled}
        />
      ) : section === "telemetry" ? (
        <ModelTelemetryView
          onOpenLogs={handleTelemetryDrilldown}
          onOpenRuntimeOps={() => navigateSection("runtime")}
        />
      ) : section === "runtime" ? (
        <RuntimeOpsView onOpenLogs={handleTelemetryDrilldown} />
      ) : section === "logs" ? (
        <RequestLogsView key={logsDrilldown?.id ?? 0} preset={logsDrilldown} />
      ) : section === "models" ? (
        <ModelsRoutesView
          ta={ta}
          createSignal={createModelSignal}
          onCreateHandled={handleCreateModelHandled}
        />
      ) : section === "providers" ? (
        <ProvidersView />
      ) : section === "users" ? (
        <UsersTiersView currentUserId={session.user.id} />
      ) : section === "billing" ? (
        <BillingOpsView />
      ) : section === "plugins" ? (
        <PluginsTasksView />
      ) : section === "compute" ? (
        <ComputeView />
      ) : section === "guardrails" ? (
        <GuardrailsView />
      ) : section === "ops" ? (
        <OpsAuditView
          tab={opsTab}
          onTabChange={(next) => onNavigate(next === "backups" ? "/admin/ops" : `/admin/ops/${next}`)}
          status={updateStatus}
          checkState={updateCheck}
          onCheckForUpdate={checkForUpdate}
          totpEnabled={session.user.totp_enabled}
        />
      ) : (
        <SettingsTabsView
          tab={settingsTab}
          onTabChange={(next) => onNavigate(`/admin/settings/${next}`)}
          totpEnabled={session.user.totp_enabled}
          onTotpChanged={reloadSession}
        />
      )}
    </AppShell>
  );
}
