import {
  BarChart3,
  Cpu,
  Download,
  GitBranch,
  LogOut,
  Palette,
  Plus,
  Server,
  ShieldCheck,
  Users,
} from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { AppShell, type NavItem } from "@/components/shell/app-shell";
import { AuthGate } from "@/components/shell/auth-gate";
import { Button, Panel, SkeletonBar } from "@/components/ui";
import { useI18n } from "@/i18n";
import { fetchSession, logoutSession, type SessionState } from "@/lib/api";
import type { BrandConfig } from "@/lib/brand";
import { GuardrailsOpsView } from "./GuardrailsOpsView";
import { adminText, type AdminMessageKey } from "./i18n";
import { MarginAnalyticsView } from "./MarginAnalyticsView";
import { ModelsRoutesView } from "./ModelsRoutesView";
import { PlansUsersView } from "./PlansUsersView";
import { PluginsTasksView } from "./PluginsTasksView";
import { ProvidersView } from "./ProvidersView";
import { SettingsBrandView } from "./SettingsBrandView";

export default function AdminApp({
  brand,
  onNavigate,
}: {
  brand: BrandConfig;
  onNavigate: (path: string) => void;
}) {
  const { locale, t } = useI18n();
  const ta = (key: AdminMessageKey) => adminText(locale, key);
  const [session, setSession] = useState<SessionState | null>(null);
  const [checkingAuth, setCheckingAuth] = useState(true);
  const [section, setSection] = useState("models");
  const [createModelSignal, setCreateModelSignal] = useState(0);
  const [exportCsvSignal, setExportCsvSignal] = useState(0);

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
    async function boot() {
      try {
        const s = await fetchSession();
        if (active && s && s.user.role === "admin") {
          setSession(s);
        }
      } finally {
        if (active) setCheckingAuth(false);
      }
    }
    void boot();
    return () => {
      active = false;
    };
  }, []);

  async function handleSignOut() {
    await logoutSession();
    setSession(null);
  }

  if (checkingAuth) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-canvas p-6">
        <Panel className="w-full max-w-[360px] space-y-3 p-5">
          <SkeletonBar className="h-5 w-1/2" />
          <SkeletonBar className="h-8 w-full" />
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
    { id: "models", label: ta("modelsRoutes"), icon: <GitBranch className="h-4 w-4" /> },
    { id: "providers", label: ta("providersCosts"), icon: <Server className="h-4 w-4" /> },
    { id: "analytics", label: ta("marginAnalytics"), icon: <BarChart3 className="h-4 w-4" /> },
    { id: "plugins", label: ta("pluginsTasks"), icon: <Cpu className="h-4 w-4" /> },
    { id: "guardrails", label: ta("guardrailsOps"), icon: <ShieldCheck className="h-4 w-4" /> },
    { id: "plans", label: ta("plansUsers"), icon: <Users className="h-4 w-4" /> },
    { id: "settings", label: ta("settingsBrand"), icon: <Palette className="h-4 w-4" /> },
  ];

  const activeNav = navItems.find((n) => n.id === section) ?? navItems[0];

  return (
    <AppShell
      brand={brand}
      consoleLabel={ta("breadcrumbRoot")}
      breadcrumbRoot={ta("breadcrumbRoot")}
      breadcrumbCurrent={activeNav.label}
      navItems={navItems}
      activeNavId={section}
      onSelectNav={setSection}
      searchPlaceholder="Search models, routes, providers..."
      onNavigateSurface={onNavigate}
      topRightSlot={
        section === "analytics" ? (
          <Button variant="primary" size="default" onClick={() => setExportCsvSignal((n) => n + 1)}>
            <Download className="h-3.5 w-3.5" />
            <span>{ta("exportCsv")}</span>
          </Button>
        ) : (
          <Button
            variant="primary"
            size="default"
            onClick={() => {
              setSection("models");
              setCreateModelSignal((n) => n + 1);
            }}
          >
            <Plus className="h-3.5 w-3.5" />
            <span>{ta("addModel")}</span>
          </Button>
        )
      }
      sidebarFooter={
        <div className="flex items-center justify-between gap-2">
          <div className="min-w-0">
            <div className="truncate text-[12px] text-primary tabular-mono">{session.user.email}</div>
            <div className="truncate text-[11px] text-tertiary">Administrator</div>
          </div>
          <Button size="icon" variant="ghost" onClick={handleSignOut} aria-label={t("common.signOut")}>
            <LogOut className="h-3.5 w-3.5" />
          </Button>
        </div>
      }
    >
      {section === "models" ? (
        <ModelsRoutesView ta={ta} createSignal={createModelSignal} />
      ) : section === "providers" ? (
        <ProvidersView />
      ) : section === "analytics" ? (
        <MarginAnalyticsView exportSignal={exportCsvSignal} />
      ) : section === "plugins" ? (
        <PluginsTasksView />
      ) : section === "guardrails" ? (
        <GuardrailsOpsView />
      ) : section === "plans" ? (
        <PlansUsersView />
      ) : (
        <SettingsBrandView
          totpEnabled={session.user.totp_enabled}
          onTotpChanged={reloadSession}
        />
      )}
    </AppShell>
  );
}
