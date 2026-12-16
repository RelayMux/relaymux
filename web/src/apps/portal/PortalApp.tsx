import {
  ArrowRight,
  Check,
  Copy,
  CreditCard,
  KeyRound,
  Layers,
  LayoutGrid,
  LogOut,
  Plus,
  ReceiptText,
  ShieldCheck,
} from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { AppShell, type NavItem } from "@/components/shell/app-shell";
import { AuthGate } from "@/components/shell/auth-gate";
import {
  Badge,
  Button,
  CodeBlock,
  DataTable,
  Panel,
  PanelHeader,
  SkeletonBar,
  StatusDot,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  type ColumnDef,
} from "@/components/ui";
import { useI18n } from "@/i18n";
import {
  apiRequest,
  fetchSession,
  formatMicroAmount,
  formatRelativeReset,
  logoutSession,
  type SessionState,
} from "@/lib/api";
import type { BrandConfig } from "@/lib/brand";
import { PortalBillingSection } from "./PortalBillingSection";
import { PortalKeysSection } from "./PortalKeysSection";
import type {
  PortalApiKey,
  PortalOrder,
  PortalOverview,
  PortalPlan,
  PortalPublicModel,
  PortalUsageRow,
  PortalWindowUsage,
} from "./types";

function WindowBar({ w, currency }: { w: PortalWindowUsage; currency: string }) {
  const usedTotal = w.used_micro + w.held_micro;
  const pct = w.limit_micro > 0 ? Math.min(100, Math.round((usedTotal * 1000) / w.limit_micro) / 10) : 0;
  return (
    <div>
      <div className="flex items-baseline justify-between gap-2 text-[12px] tabular-mono">
        <span className="font-medium text-primary">
          {w.window_kind.toUpperCase()} · {formatMicroAmount(usedTotal, currency)}{" "}
          <span className="font-normal text-tertiary">/ {formatMicroAmount(w.limit_micro, currency)}</span>
        </span>
        <span className="text-secondary">
          {pct.toFixed(1)}% · resets in {formatRelativeReset(w.window_end)}
        </span>
      </div>
      <div className="mt-1.5 h-1.5 w-full overflow-hidden rounded-full bg-elevated">
        <div className="h-full bg-accent" style={{ width: `${pct}%` }} />
      </div>
    </div>
  );
}

export default function PortalApp({
  brand,
  onNavigate,
}: {
  brand: BrandConfig;
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  const [session, setSession] = useState<SessionState | null>(null);
  const [checkingAuth, setCheckingAuth] = useState(true);
  const [section, setSection] = useState("overview");
  const [copiedBase, setCopiedBase] = useState(false);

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
  const sampleModel = models[0]?.id ?? "gpt-5.2";

  const navItems: NavItem[] = [
    { id: "overview", label: t("portal.overview"), icon: <LayoutGrid className="h-4 w-4" /> },
    { id: "keys", label: t("portal.apiKeys"), icon: <KeyRound className="h-4 w-4" /> },
    { id: "pricing", label: t("portal.modelsPricing"), icon: <Layers className="h-4 w-4" /> },
    { id: "usage", label: t("portal.usageLedger"), icon: <ReceiptText className="h-4 w-4" /> },
    { id: "billing", label: t("portal.billingRedeem"), icon: <CreditCard className="h-4 w-4" /> },
  ];
  const activeNav = navItems.find((n) => n.id === section) ?? navItems[0];

  const keyPreviewColumns: ColumnDef<PortalApiKey>[] = [
    { key: "name", header: "Name", mono: true, cell: (r) => <span className="font-medium text-primary">{r.name}</span> },
    { key: "prefix", header: "Key Prefix", mono: true, cell: (r) => <span className="text-secondary">{r.key_prefix}...</span> },
    {
      key: "budget",
      header: "Spend / Cap",
      mono: true,
      align: "right",
      cell: (r) =>
        r.budget_micro !== null
          ? `${formatMicroAmount(r.spent_micro, currency)} / ${formatMicroAmount(r.budget_micro, currency)}`
          : formatMicroAmount(r.spent_micro, currency),
    },
    {
      key: "status",
      header: "Status",
      align: "right",
      cell: (r) => (
        <Badge tone="healthy">
          <StatusDot tone="healthy" label={r.status} />
        </Badge>
      ),
    },
  ];

  const usageColumns: ColumnDef<PortalUsageRow>[] = [
    { key: "model", header: "Model", mono: true, cell: (r) => <span className="font-medium text-primary">{r.model_id}</span> },
    { key: "funding", header: "Source", cell: (r) => <Badge>{r.funding_source || "wallet"}</Badge> },
    {
      key: "tokens",
      header: "In / Out Tokens",
      mono: true,
      align: "right",
      cell: (r) => `${r.input_tokens.toLocaleString()} / ${r.output_tokens.toLocaleString()}`,
    },
    {
      key: "charge",
      header: "Charge",
      mono: true,
      align: "right",
      cell: (r) => formatMicroAmount(r.charge_micro, currency, 4),
    },
    { key: "status", header: "HTTP", mono: true, align: "right", cell: (r) => r.status_code },
  ];

  const modelColumns: ColumnDef<PortalPublicModel>[] = [
    { key: "id", header: "Model ID", mono: true, cell: (r) => <span className="font-medium text-primary">{r.id}</span> },
    { key: "modality", header: "Modality", cell: (r) => <Badge>{r.modality.toUpperCase()}</Badge> },
    {
      key: "price",
      header: `Price (${currency || "Credits"})`,
      mono: true,
      align: "right",
      cell: (r) =>
        r.billing_mode === "per_call"
          ? `${formatMicroAmount(r.fixed_micro, currency)} / call`
          : `${formatMicroAmount(r.input_micro_per_1m, currency)} / ${formatMicroAmount(r.output_micro_per_1m, currency)} per 1M`,
    },
  ];

  const dailyBars = overview?.daily_usage ?? [];
  const maxDayMicro = Math.max(1, ...dailyBars.map((d) => d.llm_micro + d.multimodal_micro));

  const openAiSnippet = `import OpenAI from "openai";\n\nconst client = new OpenAI({\n  baseURL: "${brand.apiBaseUrl}",\n  apiKey: process.env.GATEWAY_API_KEY,\n});\n\nconst res = await client.chat.completions.create({\n  model: "${sampleModel}",\n  messages: [{ role: "user", content: "Ping" }],\n});`;
  const claudeCodeSnippet = `export ANTHROPIC_BASE_URL="${brand.apiBaseUrl.replace(/\/v1$/, "")}"\nexport ANTHROPIC_AUTH_TOKEN="$GATEWAY_API_KEY"\nclaude --model ${sampleModel}`;
  const curlSnippet = `curl ${brand.apiBaseUrl}/chat/completions \\\n  -H "Authorization: Bearer $GATEWAY_API_KEY" \\\n  -H "Content-Type: application/json" \\\n  -d '{"model":"${sampleModel}","messages":[{"role":"user","content":"Ping"}]}'`;

  async function copyBaseUrl() {
    try {
      await navigator.clipboard.writeText(brand.apiBaseUrl);
    } catch {
      // Ignore clipboard failures in restricted environments.
    }
    setCopiedBase(true);
    window.setTimeout(() => setCopiedBase(false), 1500);
  }

  return (
    <AppShell
      brand={brand}
      consoleLabel={t("portal.breadcrumbRoot")}
      breadcrumbRoot={t("portal.breadcrumbRoot")}
      breadcrumbCurrent={activeNav.label}
      navItems={navItems}
      activeNavId={section}
      onSelectNav={setSection}
      searchPlaceholder={t("common.searchPlaceholder")}
      onNavigateSurface={onNavigate}
      topRightSlot={
        <Button variant="primary" size="default" onClick={() => setSection("billing")}>
          {t("portal.redeemTopUp")}
        </Button>
      }
      sidebarFooter={
        <div className="flex items-center justify-between gap-2">
          <div className="min-w-0">
            <div className="truncate text-[12px] text-primary tabular-mono">{session.user.email}</div>
            <div className="truncate text-[11px] text-tertiary">
              {activeSub ? activeSub.plan.name : t("portal.noActivePlan")}
            </div>
          </div>
          <Button size="icon" variant="ghost" onClick={handleSignOut} aria-label={t("common.signOut")}>
            <LogOut className="h-3.5 w-3.5" />
          </Button>
        </div>
      }
    >
      <div className="mx-auto max-w-[1320px] space-y-5 p-4 md:p-6">
        {section === "overview" ? (
          <>
            <Panel className="grid grid-cols-1 divide-y divide-hairline overflow-hidden lg:grid-cols-[minmax(0,1.55fr)_minmax(0,1fr)] lg:divide-x lg:divide-y-0">
              <div className="flex flex-col justify-between gap-4 p-5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2.5">
                    <span className="text-[11px] font-medium uppercase tracking-[0.06em] text-tertiary">
                      {t("portal.activePlan")}
                    </span>
                    <Badge tone={activeSub ? "healthy" : "neutral"}>
                      <StatusDot
                        tone={activeSub ? "healthy" : "neutral"}
                        label={activeSub ? activeSub.plan.name : t("portal.noActivePlan")}
                      />
                    </Badge>
                  </div>
                  {activeSub ? (
                    <span className="text-[12px] text-secondary tabular-mono">
                      Expires {new Date(activeSub.subscription.expires_at).toLocaleDateString()}
                    </span>
                  ) : null}
                </div>

                {activeSub ? (
                  <div className="space-y-3">
                    {activeSub.window_5h ? <WindowBar w={activeSub.window_5h} currency={currency} /> : null}
                    {activeSub.window_7d ? <WindowBar w={activeSub.window_7d} currency={currency} /> : null}
                  </div>
                ) : (
                  <div className="text-[13px] text-secondary">
                    Requests bill directly from your prepaid wallet balance. Redeem a plan voucher or subscribe under Billing.
                  </div>
                )}

                <div className="flex flex-wrap items-center justify-between gap-2 text-[12px]">
                  {activeSub ? (
                    <button
                      type="button"
                      disabled={optInBusy}
                      onClick={() => void toggleWalletOptIn()}
                      className="inline-flex items-center gap-1.5 text-secondary hover:text-primary cursor-pointer"
                      data-testid="wallet-opt-in-toggle"
                    >
                      <ShieldCheck
                        className={
                          activeSub.subscription.wallet_opt_in
                            ? "h-3.5 w-3.5 text-healthy"
                            : "h-3.5 w-3.5 text-tertiary"
                        }
                      />
                      <span>
                        {activeSub.subscription.wallet_opt_in
                          ? t("portal.autoFallback")
                          : t("portal.autoFallbackOff")}
                      </span>
                    </button>
                  ) : (
                    <span className="text-tertiary">Pay-as-you-go mode</span>
                  )}
                  <button
                    type="button"
                    onClick={() => setSection("billing")}
                    className="font-medium text-accent hover:underline cursor-pointer"
                  >
                    {t("portal.managePlan")}
                  </button>
                </div>
              </div>

              <div className="flex flex-col justify-between gap-4 p-5">
                <div className="grid grid-cols-2 gap-4">
                  <div>
                    <div className="text-[11px] font-medium uppercase tracking-[0.06em] text-tertiary">
                      {t("portal.walletBalance")}
                    </div>
                    <div
                      data-testid="portal-wallet-balance"
                      className="mt-1 text-[18px] font-semibold tracking-[-0.02em] text-primary tabular-mono"
                    >
                      {formatMicroAmount(overview?.balance_micro ?? 0, currency)}
                    </div>
                    <div className="mt-0.5 text-[12px] text-tertiary tabular-mono">
                      Held {formatMicroAmount(overview?.held_micro ?? 0, currency)}
                      {(overview?.debt_micro ?? 0) > 0
                        ? ` · Debt ${formatMicroAmount(overview?.debt_micro ?? 0, currency)}`
                        : ""}
                    </div>
                  </div>
                  <div>
                    <div className="text-[11px] font-medium uppercase tracking-[0.06em] text-tertiary">
                      {t("portal.todaySpend")}
                    </div>
                    <div className="mt-1 text-[18px] font-semibold tracking-[-0.02em] text-primary tabular-mono">
                      {formatMicroAmount(overview?.today_spend_micro ?? 0, currency)}
                    </div>
                    <div className="mt-0.5 text-[12px] text-secondary tabular-mono">
                      7d: {formatMicroAmount(overview?.seven_day_spend_micro ?? 0, currency)}
                    </div>
                  </div>
                </div>

                <div className="flex justify-end">
                  <Button variant="secondary" size="sm" onClick={() => setSection("usage")}>
                    <span>{t("portal.viewUsageLedger")}</span>
                    <ArrowRight className="h-3.5 w-3.5" />
                  </Button>
                </div>
              </div>
            </Panel>

            <div className="grid grid-cols-1 gap-5 xl:grid-cols-[minmax(0,1.35fr)_minmax(0,1fr)]">
              <Panel className="flex flex-col justify-between p-5">
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div>
                    <h2 className="text-[14px] font-medium text-primary">{t("portal.consumptionTitle")}</h2>
                    <p className="mt-0.5 text-[12px] text-secondary">{t("portal.consumptionSubtitle")}</p>
                  </div>
                  <div className="text-right tabular-mono">
                    <div className="font-medium text-primary">
                      {formatMicroAmount(overview?.seven_day_spend_micro ?? 0, currency)}
                    </div>
                    <div className="text-[11px] text-tertiary">7d Total</div>
                  </div>
                </div>

                <div className="mt-6 grid h-48 grid-cols-7 items-end gap-3 pt-4">
                  {dailyBars.map((bar) => {
                    const llmPct = Math.round((bar.llm_micro / maxDayMicro) * 100);
                    const multiPct = Math.round((bar.multimodal_micro / maxDayMicro) * 100);
                    return (
                      <div key={bar.date} className="flex h-full flex-col items-center justify-end gap-2">
                        <div className="flex h-full w-full max-w-9 flex-col justify-end overflow-hidden rounded-t-control border border-hairline bg-canvas">
                          <div className="w-full bg-strong" style={{ height: `${multiPct}%` }} />
                          <div className="w-full bg-accent" style={{ height: `${llmPct}%` }} />
                        </div>
                        <span className="text-[11px] text-tertiary tabular-mono">
                          {bar.date.slice(5)}
                        </span>
                      </div>
                    );
                  })}
                </div>
              </Panel>

              <Panel className="p-5">
                <Tabs defaultValue="openai">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <h2 className="text-[14px] font-medium text-primary">{t("portal.quickConnect")}</h2>
                    <TabsList>
                      <TabsTrigger value="openai">OpenAI SDK</TabsTrigger>
                      <TabsTrigger value="claude">Claude Code</TabsTrigger>
                      <TabsTrigger value="curl">cURL</TabsTrigger>
                    </TabsList>
                  </div>
                  <div className="mt-3 flex items-center justify-between gap-2 rounded-control border border-hairline bg-code px-3 py-2 text-[12px]">
                    <div className="min-w-0 truncate tabular-mono">
                      <span className="mr-2 text-[11px] uppercase tracking-[0.06em] text-tertiary">BASE URL</span>
                      <span className="text-accent">{brand.apiBaseUrl}</span>
                    </div>
                    <button
                      type="button"
                      onClick={copyBaseUrl}
                      aria-label="Copy workspace base URL"
                      className="shrink-0 text-secondary hover:text-primary cursor-pointer"
                    >
                      {copiedBase ? <Check className="h-3.5 w-3.5 text-healthy" /> : <Copy className="h-3.5 w-3.5" />}
                    </button>
                  </div>
                  <TabsContent value="openai">
                    <CodeBlock code={openAiSnippet} copyLabel={t("common.copy")} copiedLabel={t("common.copied")} />
                  </TabsContent>
                  <TabsContent value="claude">
                    <CodeBlock code={claudeCodeSnippet} copyLabel={t("common.copy")} copiedLabel={t("common.copied")} />
                  </TabsContent>
                  <TabsContent value="curl">
                    <CodeBlock code={curlSnippet} copyLabel={t("common.copy")} copiedLabel={t("common.copied")} />
                  </TabsContent>
                </Tabs>
              </Panel>
            </div>

            <Panel>
              <PanelHeader
                title={
                  <div className="flex items-center gap-2">
                    <span>{t("portal.activeKeys")}</span>
                    <Badge>{activeKeys.length} Active</Badge>
                  </div>
                }
                action={
                  <Button variant="primary" size="sm" onClick={() => setSection("keys")}>
                    <Plus className="h-3.5 w-3.5" />
                    <span>{t("portal.createKey")}</span>
                  </Button>
                }
              />
              <div className="p-3">
                <DataTable
                  columns={keyPreviewColumns}
                  rows={activeKeys}
                  rowKey={(r) => r.id}
                  emptyMessage="No active API keys yet."
                  className="border-0"
                />
              </div>
            </Panel>
          </>
        ) : section === "keys" ? (
          <PortalKeysSection keys={keys} currency={currency} onReload={loadWorkspace} />
        ) : section === "pricing" ? (
          <Panel>
            <PanelHeader title={t("portal.modelsPricing")} />
            <div className="p-3">
              <DataTable
                columns={modelColumns}
                rows={models}
                rowKey={(r) => r.id}
                emptyMessage="No published storefront models."
                className="border-0"
              />
            </div>
          </Panel>
        ) : section === "usage" ? (
          <Panel>
            <PanelHeader title={t("portal.usageLedger")} />
            <div className="p-3">
              <DataTable
                columns={usageColumns}
                rows={usage}
                rowKey={(r) => r.request_id}
                emptyMessage="No API requests recorded in the last 30 days."
                className="border-0"
              />
            </div>
          </Panel>
        ) : (
          <PortalBillingSection currency={currency} plans={plans} orders={orders} onReload={loadWorkspace} />
        )}
      </div>
    </AppShell>
  );
}
