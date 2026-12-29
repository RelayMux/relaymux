import { ArrowUpRight, LogOut } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { AppShell } from "@/components/shell/app-shell";
import { AuthGate } from "@/components/shell/auth-gate";
import { Button, EmptyState, Panel, SkeletonBar, type CommandPaletteItem } from "@/components/ui";
import { useI18n } from "@/i18n";
import { apiRequest, fetchSession, fetchSetupStatus, logoutSession, type SessionState } from "@/lib/api";
import type { BrandConfig } from "@/lib/brand";
import { notifyCatalogSessionChange, watchCatalogSession } from "@/lib/display-currency-context";
import { buildSurfacePath } from "@/lib/router";
import { PortalAnnouncementsBanner } from "./PortalAnnouncementsBanner";
import { usePortalAnnouncements } from "./use-portal-announcements";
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
import { DEFAULT_PORTAL_CONFIG, usePortalConsoleConfig } from "./portal-m6-types";
import {
  buildPortalNavigation,
  isPortalRegisterRoute,
  resolvePortalSection,
} from "./portal-nav";
import { loadPortalWorkspace, type BillingSubscriptionSummary, type PortalWorkspaceModel } from "./portal-workspace";
import type { PortalApiKey, PortalOrder, PortalOverview, PortalPlan } from "./types";

export default function PortalApp({
  brand,
  pathname,
  onNavigate,
}: {
  brand: BrandConfig;
  pathname: string;
  onNavigate: (path: string, replace?: boolean) => void;
}) {
  const { t } = useI18n();
  const section = resolvePortalSection(pathname);
  const registerRoute = isPortalRegisterRoute(pathname);

  const loadedConfig = usePortalConsoleConfig();
  const config = loadedConfig ?? DEFAULT_PORTAL_CONFIG;
  const [session, setSession] = useState<SessionState | null>(null);
  const [checkingAuth, setCheckingAuth] = useState(true);
  const [overview, setOverview] = useState<PortalOverview | null>(null);
  const [billingSummary, setBillingSummary] = useState<BillingSubscriptionSummary | null>(null);
  const [keys, setKeys] = useState<PortalApiKey[]>([]);
  const [orders, setOrders] = useState<PortalOrder[]>([]);
  const [plans, setPlans] = useState<PortalPlan[]>([]);
  const [models, setModels] = useState<PortalWorkspaceModel[]>([]);
  const [optInBusy, setOptInBusy] = useState(false);
  const announcements = usePortalAnnouncements(Boolean(session));
  const activeUser = useRef<string | undefined>(undefined);
  const workspaceGeneration = useRef(0);

  const applySession = useCallback((next: SessionState | null) => {
    if (activeUser.current !== next?.user.id) {
      activeUser.current = next?.user.id;
      workspaceGeneration.current++;
      setOverview(null);
      setBillingSummary(null);
      setKeys([]);
      setOrders([]);
      setPlans([]);
      setModels([]);
    }
    setSession(next);
  }, []);

  useEffect(() => {
    let active = true;
    void Promise.allSettled([fetchSetupStatus(), fetchSession()]).then(([setup, auth]) => {
      if (!active) return;
      if (setup.status === "fulfilled" && setup.value.needs_setup) {
        onNavigate("/setup", true);
        return;
      }
      if (auth.status === "fulfilled") applySession(auth.value);
      setCheckingAuth(false);
    });
    return () => { active = false; };
  }, [onNavigate, applySession]);

  const loadWorkspace = useCallback(async () => {
    const generation = ++workspaceGeneration.current;
    const data = await loadPortalWorkspace(config.portal_modules);
    if (generation !== workspaceGeneration.current) return;
    setOverview(data.overview);
    setBillingSummary(data.billingSummary);
    setKeys(data.keys);
    setOrders(data.orders);
    setPlans(data.plans);
    setModels(data.models);
  }, [config.portal_modules]);

  useEffect(() => {
    if (session && loadedConfig) void loadWorkspace();
  }, [session, loadedConfig, loadWorkspace]);

  const reloadSession = useCallback(async () => {
    applySession(await fetchSession());
  }, [applySession]);

  useEffect(() => {
    let sequence = 0;
    const stop = watchCatalogSession(() => {
      const check = ++sequence;
      void fetchSession().then((next) => {
        if (check === sequence && activeUser.current !== next?.user.id) applySession(next);
      }).catch(() => undefined);
    });
    return () => { sequence++; stop(); };
  }, [session?.user.id, applySession]);

  function authenticate(next: SessionState) {
    applySession(next);
    notifyCatalogSessionChange();
  }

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
      applySession(null);
      notifyCatalogSessionChange();
    }
  }

  if (checkingAuth || (session && !loadedConfig)) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-bg p-6">
        <Panel className="w-full max-w-[360px]" bodyPadding="default">
          <div className="space-y-3">
            <SkeletonBar className="h-5 w-1/2" />
            <SkeletonBar className="h-8 w-full" />
          </div>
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
          onAuthenticated={(next) => { authenticate(next); onNavigate("/portal"); }}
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
        onAuthenticated={authenticate}
        onNavigate={onNavigate}
      />
    );
  }

  const mods = config.portal_modules;
  const currency = overview?.base_currency || billingSummary?.base_currency || "";
  const activeSub = overview?.active_subscription ?? null;
  const activeSubs = overview?.active_subscriptions ?? (activeSub ? [activeSub] : []);
  const billingActiveSubs =
    overview?.active_subscriptions ??
    billingSummary?.active_subscriptions ??
    (activeSub ? [activeSub] : billingSummary?.active_subscription ? [billingSummary.active_subscription] : []);
  const activeKeys = keys.filter((k) => k.status === "active");
  const moduleEnabled = section === "account" ? true : mods[section];
  const { navItems, activeNavFor } = buildPortalNavigation(t, mods);
  const activeNav = activeNavFor(section);
  const commandItems: CommandPaletteItem[] = navItems.map((item) => ({
    id: `portal-${item.id}`,
    label: item.label,
    group: t("common.navigateGroup"),
    keywords: [item.id],
    onSelect: () => navigateSection(item.id),
  }));
  if (session.user.role === "admin") {
    commandItems.push({
      id: "portal-admin",
      label: t("portal.adminConsole"),
      group: t("common.navigateGroup"),
      keywords: ["admin"],
      onSelect: () => onNavigate("/admin"),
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
      notificationSlot={<PortalTopbarBell items={announcements} />}
      announcementSlot={<PortalAnnouncementsBanner items={announcements} />}
      topRightSlot={
        mods.billing && section !== "billing" ? (
          <Button variant="primary" size="default" onClick={() => navigateSection("billing")}>
            {t(config.online_checkout_enabled ? "portal.redeemTopUp" : "portal.redeemCodeCta")}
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
              <div className="truncate text-[12px] text-fg tabular-mono">{session.user.email}</div>
              {mods.plans ? (
                <div className="truncate text-[12px] text-fg-3">
                  {activeSub ? activeSub.plan.name : t("portal.noActivePlan")}
                </div>
              ) : null}
            </div>
            <Button size="icon" variant="ghost" onClick={handleSignOut} aria-label={t("common.signOut")}>
              <LogOut className="h-3.5 w-3.5" />
            </Button>
          </div>
        </div>
      }
    >
      <div className="w-full min-w-0 space-y-5 px-4 pt-3 pb-6 sm:px-6">
        {!moduleEnabled ? (
          <EmptyState title={t("portal.moduleDisabledTitle")} description={t("portal.moduleDisabledDesc")} />
        ) : section === "overview" ? (
          <>
            <PortalOverviewSection
              brand={brand}
              overview={overview}
              currency={currency}
              plansEnabled={mods.plans}
              activeSub={activeSub}
              activeSubs={activeSubs}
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
          <PortalModelsSection key={session.user.id} userId={session.user.id} baseUrl={brand.apiBaseUrl} />
        ) : section === "keys" ? (
          <PortalKeysSection keys={keys} models={models} currency={currency} onReload={loadWorkspace} />
        ) : section === "usage" ? (
          <PortalUsageSection currency={currency} keys={keys} />
        ) : section === "tasks" ? (
          <PortalTasksSection />
        ) : section === "playground" ? (
          <PortalPlaygroundSection />
        ) : section === "billing" ? (
          <PortalBillingSection
            currency={currency}
            plansEnabled={mods.plans}
            onlineCheckoutEnabled={config.online_checkout_enabled}
            redeemPurchaseUrl={config.redeem_purchase_url}
            activeSub={activeSub ?? billingSummary?.active_subscription ?? null}
            activeSubs={billingActiveSubs}
            plans={plans}
            orders={orders}
            onReload={loadWorkspace}
          />
        ) : (
          <PortalAccountSection session={session} onSessionRefresh={reloadSession} />
        )}
      </div>
    </AppShell>
  );
}
