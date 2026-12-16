import {
  Activity,
  BarChart3,
  Download,
  GitBranch,
  GripVertical,
  Palette,
  Plug,
  Plus,
  Search,
  Server,
  Users,
} from "lucide-react";
import { useMemo, useState } from "react";
import { AppShell, type NavItem } from "@/components/shell/app-shell";
import {
  Badge,
  Button,
  DataTable,
  EmptyState,
  Input,
  MetricStrip,
  Panel,
  PanelHeader,
  SplitInspector,
  StatusDot,
  type ColumnDef,
} from "@/components/ui";
import { useI18n } from "@/i18n";
import { adminText } from "./i18n";
import type { BrandConfig } from "@/lib/brand";
import { cn } from "@/lib/cn";

interface RouteEntry {
  id: string;
  priority: string;
  weight: string;
  providerName: string;
  costModeLabel: string;
  upstreamModel: string;
  zone: string;
  sticky: string;
  estCost: string;
  grossMargin: string;
  blocked?: boolean;
  health: "healthy" | "warning" | "danger";
}

interface ModelConfig {
  id: string;
  modality: "LLM" | "Image" | "Video" | "Audio";
  retailBasis: string;
  retailSummary: string;
  protectedMargin: string;
  routingPolicy: string;
  activeRoutes: string;
  lowestCost: string;
  cacheHit: string;
  routes: RouteEntry[];
}

const ADMIN_MODELS: ModelConfig[] = [
  {
    id: "claude-sonnet-4-6",
    modality: "LLM",
    retailBasis: "CNY 1:1",
    retailSummary: "¥12.00 / 1M in  |  ¥60.00 / 1M out",
    protectedMargin: "Protected +35.0%",
    routingPolicy: "Failover + Sticky",
    activeRoutes: "3 / 3",
    lowestCost: "¥4.20 / 1M",
    cacheHit: "78.4%",
    routes: [
      {
        id: "r-1",
        priority: "P10",
        weight: "70%",
        providerName: "CPA-Claude-Pool",
        costModeLabel: "Monthly ROI",
        upstreamModel: "claude-sonnet-4-6",
        zone: "Global",
        sticky: "Session",
        estCost: "¥4.20",
        grossMargin: "+65.0%",
        health: "healthy",
      },
      {
        id: "r-2",
        priority: "P10",
        weight: "30%",
        providerName: "CN-Relay-Alpha",
        costModeLabel: "CNY 1:1 x0.65",
        upstreamModel: "claude-sonnet-4-6",
        zone: "CN",
        sticky: "Session",
        estCost: "¥7.80",
        grossMargin: "+35.0%",
        health: "healthy",
      },
      {
        id: "r-3",
        priority: "P5 Fallback",
        weight: "100%",
        providerName: "Anthropic-Direct",
        costModeLabel: "Live USD x7.24",
        upstreamModel: "claude-sonnet-4-6",
        zone: "Global",
        sticky: "None",
        estCost: "¥21.72",
        grossMargin: "Blocked -81.0%",
        blocked: true,
        health: "warning",
      },
    ],
  },
  {
    id: "gpt-5.2",
    modality: "LLM",
    retailBasis: "CNY 1:1",
    retailSummary: "¥10.00 / 1M in  |  ¥40.00 / 1M out",
    protectedMargin: "Protected +42.0%",
    routingPolicy: "Weighted + Sticky",
    activeRoutes: "2 / 2",
    lowestCost: "¥5.80 / 1M",
    cacheHit: "64.1%",
    routes: [
      {
        id: "r-gpt-1",
        priority: "P10",
        weight: "60%",
        providerName: "CN-Relay-Alpha",
        costModeLabel: "CNY 1:1 x0.58",
        upstreamModel: "gpt-5.2",
        zone: "CN",
        sticky: "Session",
        estCost: "¥5.80",
        grossMargin: "+42.0%",
        health: "healthy",
      },
      {
        id: "r-gpt-2",
        priority: "P5 Fallback",
        weight: "40%",
        providerName: "OpenAI-Direct",
        costModeLabel: "Live USD x7.24",
        upstreamModel: "gpt-5.2",
        zone: "Global",
        sticky: "None",
        estCost: "¥7.24",
        grossMargin: "+27.6%",
        health: "healthy",
      },
    ],
  },
  {
    id: "gemini-2.5-pro",
    modality: "LLM",
    retailBasis: "CNY 1:1",
    retailSummary: "¥9.00 / 1M in  |  ¥36.00 / 1M out",
    protectedMargin: "Protected +48.0%",
    routingPolicy: "Failover",
    activeRoutes: "2 / 2",
    lowestCost: "¥4.68 / 1M",
    cacheHit: "71.2%",
    routes: [
      {
        id: "r-gem-1",
        priority: "P10",
        weight: "100%",
        providerName: "Vertex-Pool-Global",
        costModeLabel: "Monthly ROI",
        upstreamModel: "gemini-2.5-pro",
        zone: "Global",
        sticky: "Session",
        estCost: "¥4.68",
        grossMargin: "+48.0%",
        health: "healthy",
      },
    ],
  },
  {
    id: "kling-v2-master",
    modality: "Video",
    retailBasis: "Fixed Unit",
    retailSummary: "¥1.80 / 5s clip",
    protectedMargin: "Protected +32.0%",
    routingPolicy: "Async Poller",
    activeRoutes: "2 / 2",
    lowestCost: "¥1.22 / clip",
    cacheHit: "--",
    routes: [
      {
        id: "r-kl-1",
        priority: "P10",
        weight: "100%",
        providerName: "Kling-Plugin",
        costModeLabel: "Plugin CNY",
        upstreamModel: "kling-v2-master",
        zone: "CN",
        sticky: "None",
        estCost: "¥1.22",
        grossMargin: "+32.2%",
        health: "healthy",
      },
    ],
  },
  {
    id: "flux-kontext-pro",
    modality: "Image",
    retailBasis: "Fixed Unit",
    retailSummary: "¥0.28 / image",
    protectedMargin: "Protected +24.0%",
    routingPolicy: "Direct",
    activeRoutes: "1 / 1",
    lowestCost: "¥0.21 / img",
    cacheHit: "--",
    routes: [
      {
        id: "r-fl-1",
        priority: "P10",
        weight: "100%",
        providerName: "Fal-Multimodal",
        costModeLabel: "Plugin USD",
        upstreamModel: "fal-ai/flux-pro/kontext",
        zone: "Global",
        sticky: "None",
        estCost: "¥0.21",
        grossMargin: "+25.0%",
        health: "healthy",
      },
    ],
  },
  {
    id: "whisper-v3-turbo",
    modality: "Audio",
    retailBasis: "Fixed Unit",
    retailSummary: "¥0.04 / min",
    protectedMargin: "Protected +50.0%",
    routingPolicy: "Direct",
    activeRoutes: "1 / 1",
    lowestCost: "¥0.02 / min",
    cacheHit: "--",
    routes: [
      {
        id: "r-wh-1",
        priority: "P10",
        weight: "100%",
        providerName: "Groq-Audio-Compat",
        costModeLabel: "Live USD x7.24",
        upstreamModel: "whisper-large-v3-turbo",
        zone: "Global",
        sticky: "None",
        estCost: "¥0.02",
        grossMargin: "+50.0%",
        health: "healthy",
      },
    ],
  },
];

interface SettlementRow {
  provider: string;
  costMode: string;
  requests: string;
  revenue: string;
  upstreamCost: string;
  grossMargin: string;
  roi: string;
  status: "Healthy" | "Watch";
}

const SETTLEMENT_ROWS: SettlementRow[] = [
  {
    provider: "CPA-Claude-Pool",
    costMode: "Fixed Monthly",
    requests: "1,428,400",
    revenue: "¥14,280.00",
    upstreamCost: "¥4,800.00",
    grossMargin: "+66.4%",
    roi: "2.97x ROI",
    status: "Healthy",
  },
  {
    provider: "CN-Relay-Alpha",
    costMode: "CNY 1:1",
    requests: "2,891,200",
    revenue: "¥19,450.20",
    upstreamCost: "¥12,642.63",
    grossMargin: "+35.0%",
    roi: "--",
    status: "Healthy",
  },
  {
    provider: "Anthropic-Direct",
    costMode: "Live USD",
    requests: "612,050",
    revenue: "¥8,910.00",
    upstreamCost: "¥7,840.80",
    grossMargin: "+12.0%",
    roi: "--",
    status: "Watch",
  },
  {
    provider: "Fal-Multimodal",
    costMode: "Plugin USD",
    requests: "184,900",
    revenue: "¥6,280.20",
    upstreamCost: "¥5,821.69",
    grossMargin: "+7.3%",
    roi: "--",
    status: "Healthy",
  },
];

const COST_MIX = [
  { label: "CNY 1:1 Relays", pct: 44 },
  { label: "CPA Monthly Pools", pct: 28 },
  { label: "Live USD Direct", pct: 21 },
  { label: "Multimodal Plugins", pct: 7 },
];

export default function AdminApp({
  brand,
  onNavigate,
}: {
  brand: BrandConfig;
  onNavigate: (path: string) => void;
}) {
  const { locale } = useI18n();
  const ta = (key: Parameters<typeof adminText>[1]) => adminText(locale, key);
  const [section, setSection] = useState("models");
  const [modelQuery, setModelQuery] = useState("");
  const [modality, setModality] = useState("All");
  const [selectedModelId, setSelectedModelId] = useState(ADMIN_MODELS[0].id);

  const navItems: NavItem[] = [
    { id: "models", label: ta("modelsRoutes"), icon: <GitBranch className="h-4 w-4" /> },
    { id: "providers", label: ta("providersCosts"), icon: <Server className="h-4 w-4" /> },
    { id: "analytics", label: ta("marginAnalytics"), icon: <BarChart3 className="h-4 w-4" /> },
    { id: "plans", label: ta("plansUsers"), icon: <Users className="h-4 w-4" /> },
    { id: "plugins", label: ta("plugins"), icon: <Plug className="h-4 w-4" /> },
    { id: "brand", label: ta("whiteLabelBrand"), icon: <Palette className="h-4 w-4" /> },
  ];

  const activeNav = navItems.find((n) => n.id === section) ?? navItems[0];

  const filteredModels = useMemo(() => {
    const q = modelQuery.trim().toLowerCase();
    return ADMIN_MODELS.filter((m) => {
      const okMod = modality === "All" || m.modality === modality;
      const okQ = !q || m.id.toLowerCase().includes(q);
      return okMod && okQ;
    });
  }, [modelQuery, modality]);

  const activeModel =
    ADMIN_MODELS.find((m) => m.id === selectedModelId) ?? filteredModels[0] ?? ADMIN_MODELS[0];

  const routeColumns: ColumnDef<RouteEntry>[] = [
    {
      key: "drag",
      header: "",
      cell: () => <GripVertical className="h-3.5 w-3.5 text-tertiary" />,
    },
    {
      key: "priority",
      header: "Priority",
      mono: true,
      cell: (r) => <span className="whitespace-nowrap">{r.priority}</span>,
    },
    {
      key: "weight",
      header: "Weight",
      mono: true,
      align: "right",
      cell: (r) => r.weight,
    },
    {
      key: "provider",
      header: "Provider",
      cell: (r) => (
        <div className="min-w-[140px]">
          <div className="font-medium text-primary">{r.providerName}</div>
          <div className="text-[11px] text-tertiary tabular-mono">{r.costModeLabel}</div>
        </div>
      ),
    },
    {
      key: "upstreamModel",
      header: "Upstream Model",
      mono: true,
      cell: (r) => <span className="text-[12px] text-secondary">{r.upstreamModel}</span>,
    },
    {
      key: "zone",
      header: "Zone",
      cell: (r) => <span className="text-secondary">{r.zone}</span>,
    },
    {
      key: "sticky",
      header: "Sticky",
      cell: (r) => <span className="text-secondary">{r.sticky}</span>,
    },
    {
      key: "estCost",
      header: "Est. Cost",
      mono: true,
      align: "right",
      cell: (r) => r.estCost,
    },
    {
      key: "grossMargin",
      header: "Gross Margin",
      mono: true,
      align: "right",
      cell: (r) =>
        r.blocked ? (
          <Badge tone="danger" className="tabular-mono">
            {r.grossMargin}
          </Badge>
        ) : (
          <span className="text-healthy tabular-mono">{r.grossMargin}</span>
        ),
    },
    {
      key: "health",
      header: "Health",
      align: "right",
      cell: (r) => <StatusDot tone={r.health} />,
    },
  ];

  const settlementColumns: ColumnDef<SettlementRow>[] = [
    {
      key: "provider",
      header: "Provider",
      cell: (r) => <span className="font-medium text-primary">{r.provider}</span>,
    },
    {
      key: "costMode",
      header: "Cost Mode",
      cell: (r) => <span className="text-secondary">{r.costMode}</span>,
    },
    {
      key: "requests",
      header: "Requests",
      mono: true,
      align: "right",
      cell: (r) => r.requests,
    },
    {
      key: "revenue",
      header: "Revenue (CNY)",
      mono: true,
      align: "right",
      cell: (r) => r.revenue,
    },
    {
      key: "cost",
      header: "Upstream Cost (CNY)",
      mono: true,
      align: "right",
      cell: (r) => r.upstreamCost,
    },
    {
      key: "margin",
      header: "Gross Margin",
      mono: true,
      align: "right",
      cell: (r) => (
        <span className={r.status === "Watch" ? "text-warning" : "text-healthy"}>
          {r.grossMargin}
        </span>
      ),
    },
    {
      key: "roi",
      header: "30d Sub ROI",
      mono: true,
      align: "right",
      cell: (r) => <span className="text-secondary">{r.roi}</span>,
    },
    {
      key: "status",
      header: "Status",
      align: "right",
      cell: (r) => (
        <StatusDot
          tone={r.status === "Healthy" ? "healthy" : "warning"}
          label={r.status}
          className="text-secondary"
        />
      ),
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
      onSelectNav={setSection}
      searchPlaceholder="Search models, routes, providers..."
      onNavigateSurface={onNavigate}
      topRightSlot={
        section === "analytics" ? (
          <Button variant="primary" size="default">
            <Download className="h-3.5 w-3.5" />
            <span>{ta("exportCsv")}</span>
          </Button>
        ) : (
          <Button variant="primary" size="default">
            <Plus className="h-3.5 w-3.5" />
            <span>{ta("addModel")}</span>
          </Button>
        )
      }
    >
      {section === "models" ? (
        <SplitInspector
          listPane={
            <div className="flex h-full flex-col">
              <div className="space-y-2.5 border-b border-hairline p-3">
                <Input
                  value={modelQuery}
                  onChange={(e) => setModelQuery(e.target.value)}
                  placeholder="Filter models..."
                  leadingIcon={<Search className="h-3.5 w-3.5" />}
                />
                <div className="flex flex-wrap gap-1">
                  {["All", "LLM", "Image", "Video", "Audio"].map((mod) => (
                    <button
                      key={mod}
                      type="button"
                      onClick={() => setModality(mod)}
                      className={cn(
                        "h-6 rounded-control border px-2 text-[11px] font-medium transition-colors cursor-pointer",
                        modality === mod
                          ? "border-strong bg-elevated text-primary"
                          : "border-transparent text-secondary hover:bg-elevated hover:text-primary",
                      )}
                    >
                      {mod}
                    </button>
                  ))}
                </div>
              </div>

              <div className="divide-y divide-hairline">
                {filteredModels.map((m) => {
                  const selected = m.id === activeModel.id;
                  return (
                    <button
                      key={m.id}
                      type="button"
                      onClick={() => setSelectedModelId(m.id)}
                      className={cn(
                        "flex w-full items-center justify-between gap-2 px-3 py-2.5 text-left transition-colors cursor-pointer",
                        selected
                          ? "border-l-2 border-l-accent bg-elevated"
                          : "hover:bg-elevated",
                      )}
                    >
                      <div className="flex min-w-0 items-center gap-2">
                        <StatusDot tone="healthy" />
                        <span className="truncate text-[12px] font-medium text-primary tabular-mono">
                          {m.id}
                        </span>
                      </div>
                      <div className="flex shrink-0 items-center gap-1.5">
                        <Badge>{m.modality}</Badge>
                        <span className="text-[11px] text-tertiary tabular-mono">
                          {m.routes.length}r
                        </span>
                      </div>
                    </button>
                  );
                })}
              </div>
            </div>
          }
          inspectorPane={
            <div className="space-y-5">
              <div>
                <div className="flex flex-wrap items-center gap-2">
                  <h1 className="text-[22px] font-semibold tracking-[-0.02em] text-primary tabular-mono">
                    {activeModel.id}
                  </h1>
                  <Badge>{activeModel.modality}</Badge>
                  <Badge tone="accent">{activeModel.retailBasis}</Badge>
                </div>
                <div className="mt-2 flex flex-wrap items-center gap-3 text-[13px] text-secondary tabular-mono">
                  <span>{activeModel.retailSummary}</span>
                  <Badge tone="healthy">
                    <StatusDot tone="healthy" label={activeModel.protectedMargin} />
                  </Badge>
                </div>
              </div>

              <MetricStrip
                compact
                items={[
                  { label: "Routing Policy", value: activeModel.routingPolicy },
                  { label: "Active Routes", value: activeModel.activeRoutes },
                  { label: "Lowest Cost", value: activeModel.lowestCost },
                  { label: "Prompt Cache Hit", value: activeModel.cacheHit },
                ]}
              />

              <DataTable
                columns={routeColumns}
                rows={activeModel.routes}
                rowKey={(r) => r.id}
              />
            </div>
          }
          footerPane={
            <>
              <div className="flex flex-wrap items-center gap-2">
                <Button variant="secondary" size="default">
                  <Activity className="h-3.5 w-3.5" />
                  <span>{ta("testRouteProbe")}</span>
                </Button>
                <Button variant="secondary" size="default">
                  {ta("editRetailPricing")}
                </Button>
              </div>
              <Button variant="primary" size="default">
                <Plus className="h-3.5 w-3.5" />
                <span>{ta("attachRoute")}</span>
              </Button>
            </>
          }
        />
      ) : section === "analytics" ? (
        <div className="mx-auto max-w-[1320px] space-y-5 p-4 md:p-6">
          <MetricStrip
            items={[
              { label: "Gross Revenue", value: "¥48,920.40" },
              { label: "Upstream Cost", value: "¥31,105.12" },
              { label: "Net Gross Profit", value: "¥17,815.28", tone: "accent" },
              { label: "Blended Margin", value: "36.4%", tone: "healthy" },
              { label: "Margin Guard Blocks", value: "14", tone: "warning" },
            ]}
          />

          <div className="grid grid-cols-1 gap-5 xl:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
            <Panel className="p-5">
              <div className="flex flex-wrap items-start justify-between gap-2">
                <div>
                  <h2 className="text-[14px] font-medium text-primary">
                    Revenue vs. Cost Trend
                  </h2>
                  <p className="mt-0.5 text-[12px] text-secondary">
                    30-day daily gross revenue against upstream procurement cost
                  </p>
                </div>
                <div className="flex items-center gap-4 text-[12px] text-secondary">
                  <span className="inline-flex items-center gap-1.5">
                    <span className="h-0.5 w-3 bg-accent" />
                    Daily Revenue
                  </span>
                  <span className="inline-flex items-center gap-1.5">
                    <span className="h-0.5 w-3 bg-tertiary" />
                    Upstream Cost
                  </span>
                </div>
              </div>

              <div className="mt-4 w-full overflow-hidden rounded-control border border-hairline bg-canvas p-3">
                <svg
                  viewBox="0 0 600 180"
                  role="img"
                  aria-label="30-day revenue versus upstream cost trend"
                  className="h-44 w-full"
                >
                  <line x1="0" y1="45" x2="600" y2="45" className="stroke-hairline" strokeWidth="1" />
                  <line x1="0" y1="95" x2="600" y2="95" className="stroke-hairline" strokeWidth="1" />
                  <line x1="0" y1="145" x2="600" y2="145" className="stroke-hairline" strokeWidth="1" />
                  <polyline
                    fill="none"
                    className="stroke-accent"
                    strokeWidth="2"
                    points="10,126 60,115 110,118 160,104 210,96 260,88 310,92 360,80 410,72 460,64 510,58 585,48"
                  />
                  <polyline
                    fill="none"
                    className="stroke-tertiary"
                    strokeWidth="1.75"
                    points="10,152 60,145 110,149 160,141 210,136 260,133 310,138 360,129 410,126 460,120 510,118 585,112"
                  />
                </svg>
                <div className="mt-1 flex justify-between text-[11px] text-tertiary tabular-mono">
                  <span>Nov 21</span>
                  <span>Nov 28</span>
                  <span>Dec 05</span>
                  <span>Dec 12</span>
                  <span>Dec 18</span>
                  <span>Dec 20</span>
                </div>
              </div>
            </Panel>

            <Panel className="flex flex-col justify-between gap-5 p-5">
              <div>
                <h2 className="text-[14px] font-medium text-primary">
                  Procurement Cost Mix
                </h2>
                <div className="mt-4 space-y-3">
                  {COST_MIX.map((item) => (
                    <div key={item.label}>
                      <div className="flex items-center justify-between text-[12px]">
                        <span className="text-secondary">{item.label}</span>
                        <span className="text-primary tabular-mono">{item.pct}%</span>
                      </div>
                      <div className="mt-1.5 h-1.5 w-full overflow-hidden rounded-full bg-elevated">
                        <div
                          className="h-full bg-accent"
                          style={{ width: `${item.pct}%` }}
                        />
                      </div>
                    </div>
                  ))}
                </div>
              </div>

              <div className="border-t border-hairline pt-4">
                <div className="flex items-center justify-between text-[12px]">
                  <span className="font-medium text-primary">Margin Guard Alerts</span>
                  <span className="text-tertiary tabular-mono">2 routes</span>
                </div>
                <div className="mt-2.5 space-y-2">
                  <div className="flex items-center justify-between rounded-control border border-hairline bg-canvas px-3 py-2 text-[12px]">
                    <div className="min-w-0">
                      <div className="truncate font-medium text-primary tabular-mono">
                        claude-sonnet-direct
                      </div>
                      <div className="text-[11px] text-tertiary">Floor 10.0%</div>
                    </div>
                    <Badge tone="warning" className="tabular-mono">
                      +12.0%
                    </Badge>
                  </div>
                  <div className="flex items-center justify-between rounded-control border border-hairline bg-canvas px-3 py-2 text-[12px]">
                    <div className="min-w-0">
                      <div className="truncate font-medium text-primary tabular-mono">
                        fal-flux-pro-1.1-ultra
                      </div>
                      <div className="text-[11px] text-tertiary">Floor 5.0%</div>
                    </div>
                    <Badge tone="danger" className="tabular-mono">
                      +7.3%
                    </Badge>
                  </div>
                </div>
              </div>
            </Panel>
          </div>

          <Panel>
            <PanelHeader
              title="Provider Settlement"
              action={
                <span className="text-[12px] text-tertiary tabular-mono">
                  {SETTLEMENT_ROWS.length} active settlement channels
                </span>
              }
            />
            <div className="p-3">
              <DataTable
                columns={settlementColumns}
                rows={SETTLEMENT_ROWS}
                rowKey={(r) => r.provider}
                className="border-0"
              />
            </div>
          </Panel>
        </div>
      ) : (
        <div className="mx-auto max-w-[1320px] p-4 md:p-6">
          <EmptyState
            title={activeNav.label}
            description="M0 admin control plane skeleton active. Full provider management, subscription rules, plugin marketplace, and live white-label editor land in M1–M3."
            action={
              <Button variant="secondary" onClick={() => setSection("models")}>
                Open Models & Routes
              </Button>
            }
          />
        </div>
      )}
    </AppShell>
  );
}
