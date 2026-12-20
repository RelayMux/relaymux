import type { AdminMessageKey } from "./i18n";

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
