import type { AdminMessageKey } from "./i18n";
import type { ModelMarginStatus } from "./types";

const ENUM_KEYS: Record<string, AdminMessageKey> = {
  active: "statusActive",
  disabled: "statusDisabled",
  revoked: "statusRevoked",
  expired: "statusExpired",
  cancelled: "statusCancelled",
  pending: "statusPending",
  paid: "statusPaid",
  failed: "statusFailed",
  completed: "statusCompleted",
  running: "statusRunning",
  settled: "statusSettled",
  unknown: "statusUnknown",
  ok: "statusOk",
  healthy: "statusHealthy",
  circuit_open: "statusCircuitOpen",
  degraded: "statusDegraded",
  watch: "statusWatch",
  margin_inversion: "statusMarginInversion",
  ready: "statusReady",
  unchanged: "statusUnchanged",
  blocked: "statusBlocked",
  manual: "triggerManual",
  scheduled: "triggerScheduled",
  plan: "kindPlan",
  topup: "kindTopup",
  wallet: "kindWallet",
  user: "roleUser",
  admin: "roleAdmin",
  info: "levelInfo",
  warning: "levelWarning",
  critical: "levelCritical",
  public: "accessModePublic",
  whitelist_only: "accessModeWhitelistShort",
  failover: "strategyFailover",
  weighted: "strategyWeighted",
  per_token: "billingPerToken",
  per_call: "billingPerCall",
  items: "billingItemsShort",
  direct: "egressModeDirectShort",
  proxy_required: "egressModeProxyShort",
  metered: "costModeMetered",
  monthly_contract: "costModeMonthly",
  off: "guardrailsModeOff",
  shadow: "ruleActionShadow",
  enforce: "ruleActionEnforce",
  fail_open: "guardrailsPolicyFailOpen",
  fail_closed: "guardrailsPolicyFailClosed",
  keyword: "ruleKindKeyword",
  regex: "ruleKindRegex",
  openai_moderation: "guardrailsProviderModeration",
  openai_chat_guard: "guardrailsProviderChat",
  custom_classifier: "guardrailsProviderCustom",
  pre_only: "guardrailsStagePre",
  pre_and_post_async: "guardrailsStageAsync",
  pre_and_post_sync: "guardrailsStageSync",
  both: "ruleScopeBoth",
  pre: "ruleScopePre",
  post: "ruleScopePost",
  current: "fxStatusCurrent",
  stale: "fxStatusStale",
  missing: "fxStatusMissing",
};

const MODALITY_KEYS: Record<string, AdminMessageKey> = {
  llm: "modalityLlm",
  image: "modalityImageLabel",
  video: "modalityVideoLabel",
  audio: "modalityAudioLabel",
  embedding: "modalityEmbeddingLabel",
  rerank: "modalityRerankLabel",
};

export function adminEnumLabel(
  ta: (key: AdminMessageKey) => string,
  value: string,
): string {
  const key = ENUM_KEYS[value];
  return key ? ta(key) : value;
}

export function adminModalityLabel(
  ta: (key: AdminMessageKey) => string,
  value: string,
): string {
  const key = MODALITY_KEYS[value.toLowerCase()];
  return key ? ta(key) : value.toUpperCase();
}

export const MARGIN_FILTERS = [
  { value: "all", key: "modalityAll" },
  { value: "healthy", key: "marginFilterHealthy" },
  { value: "low_margin", key: "marginStatusLow" },
  { value: "lossy", key: "marginStatusLossy" },
  { value: "needs_setup", key: "marginFilterNeedsSetup" },
] as const satisfies ReadonlyArray<{ value: string; key: AdminMessageKey }>;

export function marginPresentation(status: ModelMarginStatus, bps: number | null | undefined, ta: (key: AdminMessageKey) => string) {
  const percent = typeof bps === "number" ? new Intl.NumberFormat("en-US", {
    maximumFractionDigits: 1,
    minimumFractionDigits: 1,
    signDisplay: "exceptZero",
  }).format(bps / 100) + "%" : "";
  switch (status) {
    case "healthy": return { tone: "healthy", label: percent || ta("marginFilterHealthy") } as const;
    case "low_margin": return { tone: "warning", label: [ta("marginStatusLow"), percent].filter(Boolean).join(" ") } as const;
    case "lossy": return { tone: "danger", label: [ta("marginStatusLossy"), (bps ?? 0) < 0 ? percent : ""].filter(Boolean).join(" ") } as const;
    case "cost_unknown": return { tone: "neutral", label: ta("marginCostUnknown") } as const;
    case "no_routes": return { tone: "neutral", label: ta("marginStatusNoRoutes") } as const;
  }
}
