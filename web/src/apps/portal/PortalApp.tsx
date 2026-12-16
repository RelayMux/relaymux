import {
  ArrowRight,
  Check,
  Copy,
  CreditCard,
  KeyRound,
  Layers,
  LayoutGrid,
  Plus,
  ReceiptText,
  ShieldCheck,
} from "lucide-react";
import { useState } from "react";
import { AppShell, type NavItem } from "@/components/shell/app-shell";
import {
  Badge,
  Button,
  CodeBlock,
  DataTable,
  EmptyState,
  Panel,
  PanelHeader,
  StatusDot,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  type ColumnDef,
} from "@/components/ui";
import { useI18n } from "@/i18n";
import type { BrandConfig } from "@/lib/brand";

interface ApiKeyRow {
  id: string;
  name: string;
  prefix: string;
  scopes: string;
  rpmLimit: string;
  lastUsed: string;
  status: "Active";
}

const API_KEYS: ApiKeyRow[] = [
  {
    id: "key-1",
    name: "prod-gateway",
    prefix: "sk-rm-...9f2a",
    scopes: "LLM / Image / Video",
    rpmLimit: "600 RPM",
    lastUsed: "2m ago",
    status: "Active",
  },
  {
    id: "key-2",
    name: "claude-code-cli",
    prefix: "sk-rm-...3c8e",
    scopes: "LLM Only",
    rpmLimit: "120 RPM",
    lastUsed: "14m ago",
    status: "Active",
  },
  {
    id: "key-3",
    name: "staging-tests",
    prefix: "sk-rm-...7b11",
    scopes: "LLM / Audio",
    rpmLimit: "60 RPM",
    lastUsed: "3h ago",
    status: "Active",
  },
];

const DAILY_USAGE = [
  { day: "May 06", llmPct: 42, multiPct: 16 },
  { day: "May 07", llmPct: 50, multiPct: 18 },
  { day: "May 08", llmPct: 38, multiPct: 12 },
  { day: "May 09", llmPct: 56, multiPct: 22 },
  { day: "May 10", llmPct: 58, multiPct: 20 },
  { day: "May 11", llmPct: 46, multiPct: 16 },
  { day: "Today", llmPct: 38, multiPct: 14 },
];

export default function PortalApp({
  brand,
  onNavigate,
}: {
  brand: BrandConfig;
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  const [section, setSection] = useState("overview");
  const [copiedBase, setCopiedBase] = useState(false);

  const navItems: NavItem[] = [
    { id: "overview", label: t("portal.overview"), icon: <LayoutGrid className="h-4 w-4" /> },
    { id: "keys", label: t("portal.apiKeys"), icon: <KeyRound className="h-4 w-4" /> },
    { id: "pricing", label: t("portal.modelsPricing"), icon: <Layers className="h-4 w-4" /> },
    { id: "usage", label: t("portal.usageLedger"), icon: <ReceiptText className="h-4 w-4" /> },
    { id: "billing", label: t("portal.billingRedeem"), icon: <CreditCard className="h-4 w-4" /> },
  ];

  const activeNav = navItems.find((n) => n.id === section) ?? navItems[0];

  const keyColumns: ColumnDef<ApiKeyRow>[] = [
    {
      key: "name",
      header: "Name",
      mono: true,
      cell: (row) => <span className="font-medium text-primary">{row.name}</span>,
    },
    {
      key: "prefix",
      header: "Key Prefix",
      mono: true,
      cell: (row) => <span className="text-secondary">{row.prefix}</span>,
    },
    {
      key: "scopes",
      header: "Allowed Scopes",
      cell: (row) => <span className="text-secondary">{row.scopes}</span>,
    },
    {
      key: "rpm",
      header: "RPM Limit",
      mono: true,
      align: "right",
      cell: (row) => row.rpmLimit,
    },
    {
      key: "lastUsed",
      header: "Last Used",
      mono: true,
      align: "right",
      cell: (row) => <span className="text-secondary">{row.lastUsed}</span>,
    },
    {
      key: "status",
      header: "Status",
      align: "right",
      cell: (row) => (
        <Badge tone="healthy">
          <StatusDot tone="healthy" label={row.status} />
        </Badge>
      ),
    },
  ];

  const openAiSnippet = `import OpenAI from "openai";\n\nconst client = new OpenAI({\n  baseURL: "${brand.apiBaseUrl}",\n  apiKey: process.env.GATEWAY_API_KEY,\n});\n\nconst res = await client.chat.completions.create({\n  model: "claude-sonnet-4-6",\n  messages: [{ role: "user", content: "Ping" }],\n});`;

  const claudeCodeSnippet = `export ANTHROPIC_BASE_URL="${brand.apiBaseUrl.replace(/\/v1$/, "")}"\nexport ANTHROPIC_AUTH_TOKEN="$GATEWAY_API_KEY"\nclaude --model claude-sonnet-4-6`;

  const curlSnippet = `curl ${brand.apiBaseUrl}/chat/completions \\\n  -H "Authorization: Bearer $GATEWAY_API_KEY" \\\n  -H "Content-Type: application/json" \\\n  -d '{"model":"gpt-5.2","messages":[{"role":"user","content":"Ping"}]}'`;

  async function copyBaseUrl() {
    try {
      await navigator.clipboard.writeText(brand.apiBaseUrl);
    } catch {
      // Ignore clipboard failures in restricted headless environments.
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
        <div className="flex items-center gap-2.5">
          <div className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full border border-hairline bg-elevated text-[11px] font-medium text-secondary tabular-mono">
            DL
          </div>
          <div className="min-w-0">
            <div className="truncate text-[12px] text-primary tabular-mono">
              dev@lokarts.studio
            </div>
            <div className="truncate text-[11px] text-tertiary">Pro Monthly</div>
          </div>
        </div>
      }
    >
      <div className="mx-auto max-w-[1320px] space-y-5 p-4 md:p-6">
        {section === "overview" ? (
          <>
            {/* Asymmetric 60/40 Active Plan + Wallet Summary */}
            <Panel className="grid grid-cols-1 divide-y divide-hairline overflow-hidden lg:grid-cols-[minmax(0,1.55fr)_minmax(0,1fr)] lg:divide-x lg:divide-y-0">
              <div className="flex flex-col justify-between gap-4 p-5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2.5">
                    <span className="text-[11px] font-medium uppercase tracking-[0.06em] text-tertiary">
                      {t("portal.activePlan")}
                    </span>
                    <Badge tone="healthy">
                      <StatusDot tone="healthy" label="Pro Monthly" />
                    </Badge>
                  </div>
                  <span className="text-[12px] text-secondary tabular-mono">
                    Resets in 4d 11h
                  </span>
                </div>

                <div>
                  <div className="flex items-baseline justify-between gap-2 tabular-mono">
                    <span className="text-[14px] font-medium text-primary">
                      64,200{" "}
                      <span className="text-tertiary font-normal">/ 100,000 Credits</span>
                    </span>
                    <span className="text-[12px] text-secondary">64.2%</span>
                  </div>
                  <div className="mt-2 h-1.5 w-full overflow-hidden rounded-full bg-elevated">
                    <div className="h-full w-[64.2%] bg-accent" />
                  </div>
                </div>

                <div className="flex flex-wrap items-center justify-between gap-2 text-[12px]">
                  <span className="inline-flex items-center gap-1.5 text-secondary">
                    <ShieldCheck className="h-3.5 w-3.5 text-healthy" />
                    {t("portal.autoFallback")}
                  </span>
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
                    <div className="mt-1 text-[18px] font-semibold tracking-[-0.02em] text-primary tabular-mono">
                      42,850 Credits
                    </div>
                    <div className="mt-0.5 text-[12px] text-tertiary tabular-mono">
                      (¥428.50)
                    </div>
                  </div>
                  <div>
                    <div className="text-[11px] font-medium uppercase tracking-[0.06em] text-tertiary">
                      {t("portal.todaySpend")}
                    </div>
                    <div className="mt-1 text-[18px] font-semibold tracking-[-0.02em] text-primary tabular-mono">
                      3,120 Credits
                    </div>
                    <div className="mt-0.5 text-[12px] text-secondary tabular-mono">
                      -12.4% vs avg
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

            {/* 7-Day Consumption + Quick Connect */}
            <div className="grid grid-cols-1 gap-5 xl:grid-cols-[minmax(0,1.35fr)_minmax(0,1fr)]">
              <Panel className="flex flex-col justify-between p-5">
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div>
                    <h2 className="text-[14px] font-medium text-primary">
                      {t("portal.consumptionTitle")}
                    </h2>
                    <p className="mt-0.5 text-[12px] text-secondary">
                      {t("portal.consumptionSubtitle")}
                    </p>
                  </div>
                  <div className="flex items-center gap-4 text-[12px]">
                    <span className="inline-flex items-center gap-1.5 text-secondary">
                      <span className="h-2 w-2 rounded-sm bg-accent" />
                      LLM
                    </span>
                    <span className="inline-flex items-center gap-1.5 text-secondary">
                      <span className="h-2 w-2 rounded-sm bg-strong" />
                      Multimodal
                    </span>
                    <div className="text-right tabular-mono">
                      <div className="font-medium text-primary">28,440</div>
                      <div className="text-[11px] text-tertiary">7d Total</div>
                    </div>
                  </div>
                </div>

                <div className="mt-6 grid h-48 grid-cols-7 items-end gap-3 pt-4">
                  {DAILY_USAGE.map((bar) => (
                    <div key={bar.day} className="flex h-full flex-col items-center justify-end gap-2">
                      <div className="flex h-full w-full max-w-9 flex-col justify-end overflow-hidden rounded-t-control border border-hairline bg-canvas">
                        <div
                          className="w-full bg-strong"
                          style={{ height: `${bar.multiPct}%` }}
                        />
                        <div
                          className="w-full bg-accent"
                          style={{ height: `${bar.llmPct}%` }}
                        />
                      </div>
                      <span
                        className={
                          bar.day === "Today"
                            ? "text-[11px] font-medium text-accent tabular-mono"
                            : "text-[11px] text-tertiary tabular-mono"
                        }
                      >
                        {bar.day}
                      </span>
                    </div>
                  ))}
                </div>
              </Panel>

              <Panel className="p-5">
                <Tabs defaultValue="openai">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <h2 className="text-[14px] font-medium text-primary">
                      {t("portal.quickConnect")}
                    </h2>
                    <TabsList>
                      <TabsTrigger value="openai">OpenAI SDK</TabsTrigger>
                      <TabsTrigger value="claude">Claude Code</TabsTrigger>
                      <TabsTrigger value="curl">cURL</TabsTrigger>
                    </TabsList>
                  </div>

                  <div className="mt-3 flex items-center justify-between gap-2 rounded-control border border-hairline bg-code px-3 py-2 text-[12px]">
                    <div className="min-w-0 truncate tabular-mono">
                      <span className="mr-2 text-[11px] uppercase tracking-[0.06em] text-tertiary">
                        BASE URL
                      </span>
                      <span className="text-accent">{brand.apiBaseUrl}</span>
                    </div>
                    <button
                      type="button"
                      onClick={copyBaseUrl}
                      aria-label="Copy workspace base URL"
                      className="shrink-0 text-secondary hover:text-primary cursor-pointer"
                    >
                      {copiedBase ? (
                        <Check className="h-3.5 w-3.5 text-healthy" />
                      ) : (
                        <Copy className="h-3.5 w-3.5" />
                      )}
                    </button>
                  </div>

                  <TabsContent value="openai">
                    <CodeBlock
                      code={openAiSnippet}
                      copyLabel={t("common.copy")}
                      copiedLabel={t("common.copied")}
                    />
                  </TabsContent>
                  <TabsContent value="claude">
                    <CodeBlock
                      code={claudeCodeSnippet}
                      copyLabel={t("common.copy")}
                      copiedLabel={t("common.copied")}
                    />
                  </TabsContent>
                  <TabsContent value="curl">
                    <CodeBlock
                      code={curlSnippet}
                      copyLabel={t("common.copy")}
                      copiedLabel={t("common.copied")}
                    />
                  </TabsContent>
                </Tabs>
              </Panel>
            </div>

            {/* Active API Keys */}
            <Panel>
              <PanelHeader
                title={
                  <div className="flex items-center gap-2">
                    <span>{t("portal.activeKeys")}</span>
                    <Badge>{API_KEYS.length} Active</Badge>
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
                  columns={keyColumns}
                  rows={API_KEYS}
                  rowKey={(r) => r.id}
                  className="border-0"
                />
              </div>
            </Panel>
          </>
        ) : (
          <EmptyState
            title={activeNav.label}
            description="M0 workspace skeleton verified. Full CRUD workflows land in M1–M2 without changing the visual shell or white-label isolation."
            action={
              <Button variant="secondary" onClick={() => setSection("overview")}>
                Return to Overview
              </Button>
            }
          />
        )}
      </div>
    </AppShell>
  );
}
