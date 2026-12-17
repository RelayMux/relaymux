import {
  ArrowUpRight,
  CreditCard,
  KeyRound,
  Layers,
  LayoutGrid,
  LogOut,
  ReceiptText,
} from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { AppShell, type NavItem } from "@/components/shell/app-shell";
import { AuthGate } from "@/components/shell/auth-gate";
import { Button, Panel, SkeletonBar, type CommandPaletteItem } from "@/components/ui";
import { useI18n } from "@/i18n";
import { apiRequest, fetchSession, logoutSession, type SessionState } from "@/lib/api";
import type { BrandConfig } from "@/lib/brand";
import { buildSurfacePath, resolveSubSection } from "@/lib/router";
import { PortalBillingSection } from "./PortalBillingSection";
import { PortalKeysSection } from "./PortalKeysSection";
import { PortalModelsSection } from "./PortalModelsSection";
import { PortalOverviewSection } from "./PortalOverviewSection";
import { PortalUsageSection } from "./PortalUsageSection";
import type {
  PortalApiKey,
  PortalOrder,
  PortalOverview,
  PortalPlan,
  PortalPublicModel,
  PortalUsageRow,
} from "./types";

const PORTAL_SECTIONS = ["overview", "keys", "pricing", "usage", "billing"] as const;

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
  const section = resolveSubSection(pathname, "portal", PORTAL_SECTIONS, "overview");
  const [session, setSession] = useState<SessionState | null>(null);
  const [checkingAuth, setCheckingAuth] = useState(true);

  const [overview, setOverview] = useState<PortalOverview | null>(null);
  const [keys, setKeys] = useState<PortalApiKey[]>([]);
  const [usage, setUsage] = useState<PortalUsageRow[]>([]);
  const [orders, setOrders] = useState<PortalOrder[]>([]);
  const [plans, setPlans] = useState<PortalPlan[]>([]);
  const [models, setModels] = useState<PortalPublicModel[]>([]);
  const [optInBusy, setOptInBusy] = useState(false);

  const loadWorkspace = useCallback(async () => {
    const [ovRes, kRes, uRes, oRes, pRes, mRes] = await Promise.all([
      apiRequest<PortalOverview>("/api/v1/portal/overview"),
      apiRequest<{ data: PortalApiKey[] }>("/api/v1/portal/keys"),
      apiRequest<{ data: PortalUsageRow[] }>("/api/v1/portal/usage?days=30"),
      apiRequest<{ data: PortalOrder[] }>("/api/v1/portal/orders"),
      apiRequest<{ data: PortalPlan[] }>("/api/v1/public/plans"),
      apiRequest<{ data: PortalPublicModel[] }>("/api/v1/public/models"),
    ]);
    setOverview(ovRes);
    setKeys(kRes.data ?? []);
    setUsage(uRes.data ?? []);
    setOrders(oRes.data ?? []);
    setPlans(pRes.data ?? []);
    setModels(mRes.data ?? []);
  }, []);

  useEffect(() => {
    let active = true;
    async function boot() {
      try {
        const s = await fetchSession();
        if (active) setSession(s);
      } finally {
        if (active) setCheckingAuth(false);
      }
    }
    void boot();
    return () => {
      active = false;
    };
  }, []);

  useEffect(() => {
    if (!session) return;
    void loadWorkspace();
  }, [session, loadWorkspace]);

  const navigateSection = useCallback(
    (id: string) => {
      onNavigate(buildSurfacePath("portal", id, "overview"));
    },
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
    } finally {
      setOptInBusy(false);
    }
  }

  async function handleSignOut() {
    await logoutSession();
    setSession(null);
    setOverview(null);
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
        title={t("portal.signInTitle")}
        subtitle={t("portal.signInSubtitle")}
        onAuthenticated={(s) => setSession(s)}
        onNavigate={onNavigate}
      />
    );
  }

  const currency = overview?.base_currency || "";
  const activeSub = overview?.active_subscription ?? null;
  const activeKeys = keys.filter((k) => k.status === "active");

  const navItems: NavItem[] = [
    { id: "overview", label: t("portal.overview"), icon: <LayoutGrid className="h-4 w-4" /> },
    { id: "keys", label: t("portal.apiKeys"), icon: <KeyRound className="h-4 w-4" /> },
    { id: "pricing", label: t("portal.modelsPricing"), icon: <Layers className="h-4 w-4" /> },
    { id: "usage", label: t("portal.usageLedger"), icon: <ReceiptText className="h-4 w-4" /> },
    { id: "billing", label: t("portal.billingRedeem"), icon: <CreditCard className="h-4 w-4" /> },
  ];
  const activeNav = navItems.find((n) => n.id === section) ?? navItems[0];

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
      topRightSlot={
        <Button variant="primary" size="default" onClick={() => navigateSection("billing")}>
          {t("portal.redeemTopUp")}
        </Button>
      }
      sidebarFooter={
        <div className="space-y-2">
          {session.user.role === "admin" ? (
            <Button
              variant="secondary"
              size="sm"
              className="w-full justify-between"
              data-testid="portal-admin-shortcut"
              onClick={() => onNavigate("/admin")}
            >
              <span>{t("portal.adminConsole")}</span>
              <ArrowUpRight className="h-3.5 w-3.5" />
            </Button>
          ) : null}
          <div className="flex items-center justify-between gap-2">
            <div className="min-w-0">
              <div className="truncate text-[12px] text-primary tabular-mono">
                {session.user.email}
              </div>
              <div className="truncate text-[11px] text-tertiary">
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
      <div className="mx-auto max-w-[1320px] space-y-5 p-4 md:p-6">
        {section === "overview" ? (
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
        ) : section === "keys" ? (
          <PortalKeysSection keys={keys} currency={currency} onReload={loadWorkspace} />
        ) : section === "pricing" ? (
          <PortalModelsSection models={models} currency={currency} />
        ) : section === "usage" ? (
          <PortalUsageSection usage={usage} currency={currency} />
        ) : (
          <PortalBillingSection
            currency={currency}
            plans={plans}
            orders={orders}
            onReload={loadWorkspace}
          />
        )}
      </div>
    </AppShell>
  );
}
