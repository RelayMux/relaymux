export interface RouteEntry {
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

export interface ModelConfig {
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

export interface SettlementRow {
  provider: string;
  costMode: string;
  requests: string;
  revenue: string;
  upstreamCost: string;
  grossMargin: string;
  roi: string;
  status: "Healthy" | "Watch";
}

export const ADMIN_MODELS: ModelConfig[] = [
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

export const SETTLEMENT_ROWS: SettlementRow[] = [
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

export const COST_MIX = [
  { label: "CNY 1:1 Relays", pct: 44 },
  { label: "CPA Monthly Pools", pct: 28 },
  { label: "Live USD Direct", pct: 21 },
  { label: "Multimodal Plugins", pct: 7 },
];
