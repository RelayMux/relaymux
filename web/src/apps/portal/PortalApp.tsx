import {
  ArrowUpRight,
  CreditCard,
  KeyRound,
  Layers,
  LayoutGrid,
  ListChecks,
  LogOut,
  Play,
  ReceiptText,
  ShieldCheck,
} from "lucide-react";
import { useCallback, useEffect, useState, type ReactNode } from "react";
import { AppShell, type NavItem } from "@/components/shell/app-shell";
import { AuthGate } from "@/components/shell/auth-gate";
import { Button, EmptyState, Panel, SkeletonBar, type CommandPaletteItem } from "@/components/ui";
import { useI18n } from "@/i18n";
import { apiRequest, fetchSession, logoutSession, type SessionState } from "@/lib/api";
import type { BrandConfig } from "@/lib/brand";
import { buildSurfacePath, resolveSubSection } from "@/lib/router";
import { PortalAccountSection } from "./PortalAccountSection";
import { PortalBillingSection } from "./PortalBillingSection";
import { PortalFaq, PortalGatewayEndpoints } from "./PortalFaq";
import { PortalKeysSection } from "./PortalKeysSection";
import { PortalModelsSection } from "./PortalModelsSection";
import { PortalOnboarding } from "./PortalOnboarding";
import { PortalOverviewSection } from "./PortalOverviewSection";
import { PortalPlaygroundSection } from "./PortalPlaygroundSection";
import { PortalRegisterView } from "./PortalRegisterView";
import { PortalTasksSection } from "./PortalTasksSection";
import { PortalTopbarBell } from "./PortalTopbarBell";
import { PortalUsageSection } from "./PortalUsageSection";
import { usePortalConsoleConfig } from "./portal-m6-types";
import { loadPortalWorkspace } from "./portal-workspace";
import type { PortalApiKey, PortalOrder, PortalOverview, PortalPlan, PortalPublicModel } from "./types";

const PORTAL_ROUTES = ["overview", "models", "pricing", "keys", "usage", "tasks", "playground", "billing", "account"] as const;
type PortalSection = "overview" | "models" | "keys" | "usage" | "tasks" | "playground" | "billing" | "account";

export default function PortalApp({
  brand,
  pathname,
  onNavigate,
}: {
  brand: BrandConfig;
  pathname: string;
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  const rawSection = resolveSubSection(pathname, "portal", PORTAL_ROUTES, "overview");
  const section: PortalSection =
    rawSection === "pricing" ? "models" : (rawSection as PortalSection);
  const cleanPath = pathname.split("?")[0].split("#")[0].replace(/\/+$/, "");
  const registerRoute = cleanPath === "/portal/register";

  const config = usePortalConsoleConfig();
  const [session, setSession] = useState<SessionState | null>(null);
  const [checkingAuth, setCheckingAuth] = useState(true);
  const [overview, setOverview] = useState<PortalOverview | null>(null);
  const [keys, setKeys] = useState<PortalApiKey[]>([]);
  const [orders, setOrders] = useState<PortalOrder[]>([]);
  const [plans, setPlans] = useState<PortalPlan[]>([]);
  const [models, setModels] = useState<PortalPublicModel[]>([]);
  const [optInBusy, setOptInBusy] = useState(false);

  useEffect(() => {
    let active = true;
    fetchSession()
      .then((current) => { if (active) setSession(current); })
      .catch(() => undefined)
      .finally(() => { if (active) setCheckingAuth(false); });
    return () => { active = false; };
  }, []);

  const loadWorkspace = useCallback(async () => {
    const data = await loadPortalWorkspace(config.portal_modules);
    setOverview(data.overview);
    setKeys(data.keys);
    setOrders(data.orders);
    setPlans(data.plans);
    setModels(data.models);
  }, [config.portal_modules]);

  useEffect(() => {
    if (session) void loadWorkspace();
  }, [session, loadWorkspace]);

  const reloadSession = useCallback(async () => {
    setSession(await fetchSession());
  }, []);

  const navigateSection = useCallback(
    (id: string) => onNavigate(buildSurfacePath("portal", id, "overview")),
    [onNavigate],
  );

  async function toggleWalletOptIn() {
    if (!overview?.active_subscription) return;
    setOptInBusy(true);
    try {
      await apiRequest("/api/v1/portal/subscription/wallet-opt-in", {
        method: "PUT",
        body: { wallet_opt_in: !overview.active_subscription.subscription.wallet_opt_in },
      });
      await loadWorkspace();
    } catch {
      // Keep the current toggle state when the update fails.
    } finally {
      setOptInBusy(false);
    }
  }

  async function handleSignOut() {
    try {
      await logoutSession();
    } catch {
      // Sign-out still clears local workspace state.
    } finally {
      setSession(null);
      setOverview(null);
      setKeys([]);
      setOrders([]);
      setPlans([]);
      setModels([]);
    }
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
    if (registerRoute) {
      return (
        <PortalRegisterView
          brand={brand}
          registrationEnabled={config.registration_enabled}
          onAuthenticated={(next) => { setSession(next); onNavigate("/portal"); }}
          onBackToSignIn={() => onNavigate("/portal")}
          onNavigate={onNavigate}
        />
      );
    }
    return (
      <AuthGate
        brand={brand}
        title={t("portal.signInTitle")}
        subtitle={t("portal.signInSubtitle")}
        registrationEnabled={config.registration_enabled}
        onOpenRegister={() => onNavigate("/portal/register")}
        onAuthenticated={(next) => setSession(next)}
        onNavigate={onNavigate}
      />
    );
  }

  const mods = config.portal_modules;
  const currency = overview?.base_currency || "";
  const activeSub = overview?.active_subscription ?? null;
  const activeKeys = keys.filter((k) => k.status === "active");
  const moduleEnabled = section === "account" ? true : mods[section];
  const workspaceGroup = t("portal.groupWorkspace");
  const billingGroup = t("portal.groupBillingAccount");
  const meta: Record<PortalSection, { label: string; icon: ReactNode }> = {
    overview: { label: t("portal.overview"), icon: <LayoutGrid className="h-4 w-4" /> },
    models: { label: t("portal.modelsPricing"), icon: <Layers className="h-4 w-4" /> },
    keys: { label: t("portal.apiKeys"), icon: <KeyRound className="h-4 w-4" /> },
    usage: { label: t("portal.usageLedger"), icon: <ReceiptText className="h-4 w-4" /> },
    tasks: { label: t("portal.tasks"), icon: <ListChecks className="h-4 w-4" /> },
    playground: { label: t("portal.playground"), icon: <Play className="h-4 w-4" /> },
    billing: { label: t("portal.billingRedeem"), icon: <CreditCard className="h-4 w-4" /> },
    account: { label: t("portal.account"), icon: <ShieldCheck className="h-4 w-4" /> },
  };
  const navItems: NavItem[] = [];
  const addNav = (id: PortalSection, group: string) => navItems.push({ id, ...meta[id], group });
  if (mods.overview) addNav("overview", workspaceGroup);
  if (mods.models) addNav("models", workspaceGroup);
  if (mods.keys) addNav("keys", workspaceGroup);
  if (mods.usage) addNav("usage", workspaceGroup);
  if (mods.tasks) addNav("tasks", workspaceGroup);
  if (mods.playground) addNav("playground", workspaceGroup);
  if (mods.billing) addNav("billing", billingGroup);
  addNav("account", billingGroup);
  const activeNav = navItems.find((n) => n.id === section) ?? { id: section, ...meta[section] };
  const commandItems: CommandPaletteItem[] = navItems.map((item) => ({
    id: `portal-${item.id}`, label: item.label, group: t("common.navigateGroup"), keywords: [item.id],
    onSelect: () => navigateSection(item.id),
  }));
  if (session.user.role === "admin") {
    commandItems.push({
      id: "portal-admin", label: t("portal.adminConsole"), group: t("common.navigateGroup"),
      keywords: ["admin"], onSelect: () => onNavigate("/admin"),
    });
  }

  return (
    <AppShell
      brand={brand}
      consoleLabel={t("portal.breadcrumbRoot")}
      breadcrumbRoot={t("portal.breadcrumbRoot")}
      breadcrumbCurrent={activeNav.label}
      navItems={navItems}
      activeNavId={section}
      onSelectNav={navigateSection}
      searchPlaceholder={t("common.searchPlaceholder")}
      onNavigateSurface={onNavigate}
      commandItems={commandItems}
      notificationSlot={<PortalTopbarBell />}
      topRightSlot={
        mods.billing ? (
          <Button variant="primary" size="default" onClick={() => navigateSection("billing")}>
            {t("portal.redeemTopUp")}
          </Button>
        ) : undefined
      }
      sidebarFooter={
        <div className="space-y-2">
          {session.user.role === "admin" ? (
            <Button
              variant="secondary"
              className="w-full justify-between"
              data-testid="portal-admin-shortcut"
              onClick={() => onNavigate("/admin")}
            >
              <span>{t("portal.adminConsole")}</span>
              <ArrowUpRight className="h-4 w-4" />
            </Button>
          ) : null}
          <div className="flex items-center justify-between gap-2">
            <div className="min-w-0">
              <div className="truncate text-[12px] text-primary tabular-mono">{session.user.email}</div>
              <div className="truncate text-[12px] text-tertiary">
                {activeSub ? activeSub.plan.name : t("portal.noActivePlan")}
              </div>
            </div>
            <Button size="icon" variant="ghost" onClick={handleSignOut} aria-label={t("common.signOut")}>
              <LogOut className="h-3.5 w-3.5" />
            </Button>
          </div>
        </div>
      }
    >
      <div className="mx-auto max-w-[1320px] space-y-6 p-4 md:p-6">
        {!moduleEnabled ? (
          <EmptyState title={t("portal.moduleDisabledTitle")} description={t("portal.moduleDisabledDesc")} />
        ) : section === "overview" ? (
          <>
            <PortalOverviewSection
              brand={brand}
              overview={overview}
              currency={currency}
              activeSub={activeSub}
              activeKeys={activeKeys}
              models={models}
              optInBusy={optInBusy}
              onToggleWalletOptIn={() => void toggleWalletOptIn()}
              onNavigateSection={(target) => navigateSection(target)}
            />
            <PortalOnboarding
              activeKeys={activeKeys}
              models={models}
              overview={overview}
              modules={mods}
              onNavigateSection={navigateSection}
              onNavigateDocs={() => onNavigate("/docs/quickstart")}
            />
            <PortalFaq items={config.faq_items} />
            <PortalGatewayEndpoints
              endpoints={config.gateway_endpoints}
              fallbackUrl={brand.apiBaseUrl}
            />
          </>
        ) : section === "models" ? (
          <PortalModelsSection />
        ) : section === "keys" ? (
          <PortalKeysSection keys={keys} currency={currency} onReload={loadWorkspace} />
        ) : section === "usage" ? (
          <PortalUsageSection currency={currency} keys={keys} />
        ) : section === "tasks" ? (
          <PortalTasksSection />
        ) : section === "playground" ? (
          <PortalPlaygroundSection />
        ) : section === "billing" ? (
          <PortalBillingSection currency={currency} plans={plans} orders={orders} onReload={loadWorkspace} />
        ) : (
          <PortalAccountSection session={session} onSessionRefresh={reloadSession} />
        )}
      </div>
    </AppShell>
  );
}
