import type {
  AdminAccessTier,
  AdminApiKey,
  AdminUser,
  EffectiveUserLimits,
  UserTierOverride,
} from "./types";

export interface MarginRouteAlert {
  model_id: string;
  route_id: string;
  provider_name: string;
  status: string;
  allow_lossy_failover: boolean;
}

export interface MarginAnalyticsResponse {
  by_currency: Array<{ currency: string; revenue_micro: string; cost_micro: string; profit_micro: string; unknown_cost_count: number }>;
  days: number;
  base_currency: string;
  margin_floor_bps: number;
  gross_revenue_micro: number;
  payg_revenue_micro: number;
  subscription_revenue_micro: number;
  upstream_cost_micro: number;
  metered_cost_micro: number;
  monthly_contract_cost_micro: number;
  net_profit_micro: number;
  blended_margin_bps: number;
  unknown_cost_attempts: number;
  margin_guard_blocks: number;
  daily: Array<{
    date: string;
    revenue_micro: number;
    cost_micro: number;
    requests: number;
  }>;
  providers: Array<{
    provider_id: string;
    provider_name: string;
    cost_mode: string;
    requests: number;
    revenue_micro: number;
    metered_cost_micro: number;
    monthly_fee_micro: number;
    total_cost_micro: number;
    unknown_cost_count: number;
    margin_bps: number;
    roi_bps?: number;
    status: string;
  }>;
  cost_mix: Array<{ label: string; cost_micro: number; pct: number }>;
  alerts: MarginRouteAlert[];
}

export interface AdminDashboardWindow {
  requests: number;
  errors: number;
  revenue_micro: number;
  cost_micro: number;
  margin_bps: number;
}

export interface AdminOpenCircuit {
  provider_id: string;
  provider_name: string;
  circuit_open_until: string;
  last_error: string;
}

export interface AdminDashboardResponse {
  health: { status: string; database: string };
  base_currency: string;
  last_24h: AdminDashboardWindow;
  last_7d: AdminDashboardWindow;
  open_circuits: AdminOpenCircuit[];
  margin_guard_blocks_24h: number;
  margin_alerts_count: number;
  active_async_tasks: number;
  active_users_count: number;
  active_subscriptions_count: number;
  recent_alerts: MarginRouteAlert[];
}

export type SessionSource = "explicit" | "fingerprint" | "random";

export interface SessionUsageSummary {
  session_source: SessionSource | "";
  requests: number;
  input_tokens: number;
  cached_input_tokens: number;
  cache_hit_bps: number;
}

export interface AdminUsageItem {
  currency?: string;
  charge_micro_exact?: string;
  session_source?: SessionSource;
  request_id: string;
  user_id: string;
  api_key_id: string;
  model_id: string;
  provider_id: string;
  route_id: string;
  upstream_model: string;
  protocol: string;
  endpoint: string;
  is_stream: boolean;
  input_tokens: number;
  output_tokens: number;
  cached_input_tokens: number;
  cache_write_tokens: number;
  reasoning_tokens: number;
  charge_micro: number;
  funding_source: string;
  wallet_debit_micro: number;
  debt_micro: number;
  allowance_micro: number;
  ttft_ms: number;
  duration_ms: number;
  status_code: number;
  error_code: string;
  created_at: string;
  settled_cost_micro: number;
  profit_micro: number;
}

export interface AdminUsageResponse {
  days: number;
  total: number;
  limit: number;
  offset: number;
  summary: {
    by_session_source: SessionUsageSummary[];
    requests: number;
    errors: number;
    input_tokens: number;
    output_tokens: number;
    charge_micro: number;
    avg_duration_ms: number;
  };
  data: AdminUsageItem[];
}

export interface AdminSupplierAttempt {
  attempt: number;
  route_id: string;
  provider_id: string;
  provider_name: string;
  cost_revision: number;
  currency: string;
  original_micro: number;
  cost_micro: number;
  status: string;
  created_at: string;
}

export interface AdminUsageDetailResponse {
  record: AdminUsageItem;
  attempts: AdminSupplierAttempt[];
  revenue_micro: number;
  settled_cost_micro: number;
  profit_micro: number;
  margin_bps: number;
}

export interface AdminWindowUsage {
  id?: string;
  window_kind: string;
  quota_unit?: "money" | "tokens" | "requests";
  window_start: string;
  window_end: string;
  limit_micro: number;
  used_micro: number;
  held_micro: number;
  remaining_micro: number;
}

export interface AdminSubscriptionRow {
  id: string;
  user_id: string;
  user_email: string;
  plan_id: string;
  plan_revision: number;
  plan_name: string;
  quota_unit?: "money" | "tokens" | "requests";
  stacking_mode?: "queue" | "parallel";
  status: string;
  starts_at: string;
  expires_at: string;
  source: string;
  source_ref: string;
  wallet_opt_in: boolean;
  created_at: string;
  window_total?: AdminWindowUsage;
  window_5h?: AdminWindowUsage;
  window_7d?: AdminWindowUsage;
}

export interface AdminOrderRow {
  id: string;
  user_id: string;
  user_email: string;
  kind: string;
  plan_id?: string | null;
  plan_revision?: number | null;
  currency: string;
  amount_micro: number;
  status: string;
  paymux_order_id?: string | null;
  checkout_url?: string | null;
  created_at: string;
  paid_at?: string | null;
}

export interface AdminUserDetailResponse {
  user: AdminUser;
  balance: { balance_micro: number; held_micro: number; debt_micro: number };
  explicit_override: UserTierOverride | null;
  effective_tier: AdminAccessTier;
  effective_limits: EffectiveUserLimits;
  keys: AdminApiKey[];
  subscriptions: AdminSubscriptionRow[];
  recent_ledger: Array<{
    id: string;
    entry_type: string;
    amount_micro: number;
    balance_after_micro: number;
    currency?: string;
    amount_micro_exact?: string;
    balance_after_micro_exact?: string;
    note: string;
    created_at: string;
  }>;
  recent_usage: AdminUsageItem[];
}

export interface AdminAnnouncement {
  id: string;
  title: string;
  body: string;
  level: "info" | "warning" | "critical";
  pinned: boolean;
  enabled: boolean;
  starts_at?: string | null;
  ends_at?: string | null;
  created_by: string;
  created_at: string;
  updated_at: string;
}

export interface AdminS3Config {
  enabled: boolean;
  endpoint: string;
  region: string;
  bucket: string;
  prefix: string;
  access_key_id: string;
  has_secret: boolean;
  force_path_style: boolean;
  signed_url_ttl_sec?: number;
  retention_days?: number;
  max_stage_bytes?: number;
  schedule_hours?: number;
}

export interface AdminFooterLinks {
  terms_url?: string;
  privacy_url?: string;
  support_url?: string;
  community_url?: string;
}

export interface AdminConsoleConfig {
  registration_enabled?: boolean;
  portal_modules?: Record<string, boolean>;
  footer_links?: AdminFooterLinks;
  redeem_purchase_url?: string;
}

export interface AdminGuardrailEndpoint {
  id: string;
  name: string;
  provider: string;
  url: string;
  model?: string;
  has_api_key?: boolean;
  timeout_ms?: number;
  egress_mode?: "direct" | "proxy_required";
  proxy_id?: string;
  priority: number;
  weight: number;
  block_controversial?: boolean;
  enabled: boolean;
}

export type AdminGuardrailEndpointInput = Omit<AdminGuardrailEndpoint, "has_api_key"> & {
  api_key?: string;
  clear_api_key?: boolean;
};

export interface AdminGuardrailsSettings {
  mode: string;
  failure_policy: string;
  rule_categories?: string[];
  external_endpoints?: AdminGuardrailEndpoint[];
  external_url?: string;
  external_model?: string;
  has_external_api_key?: boolean;
  external_timeout_ms?: number;
  external_provider?: string;
  external_stage?: string;
  check_latest_user_only?: boolean;
  cache_ttl_sec?: number;
  block_controversial?: boolean;
  exempt_tiers?: string[];
  exempt_models?: string[];
}

export type AdminGuardrailsSettingsPatch = Partial<Omit<AdminGuardrailsSettings, "external_endpoints" | "has_external_api_key">> & {
  external_endpoints?: AdminGuardrailEndpointInput[];
  external_api_key?: string;
};

export interface AdminSettingsPayload {
  settings: {
    revision: number;
    base_currency: string;
    margin_floor_bps: number;
    default_retail_ppm?: string;
    sync_fx: boolean;
  };
  guardrails: AdminGuardrailsSettings;
  paymux: { enabled: boolean; endpoint: string; has_secret: boolean; currency_units?: Record<string, number> };
  media_s3?: AdminS3Config;
  backup_s3?: AdminS3Config;
  console_config?: AdminConsoleConfig;
  fx_status: string;
  usd_cny?: { id: string; rate_ppm: number; source: string; quoted_at: string };
}

export interface ProbeResult {
  provider_id?: string;
  ok: boolean;
  status_code?: number;
  latency_ms?: number;
  error?: string;
}

export interface ProxyTestResult {
  ok: boolean;
  status_code: number;
  latency_ms: number;
  error: string;
}

export interface AdminPluginBundle {
  id: string;
  version: string;
  modality: string;
  manifest_json: string;
  source_js: string;
  sha256: string;
  enabled: boolean;
  created_at: string;
  updated_at: string;
}

export interface PluginContractReport {
  passed: boolean;
  manifest: { id: string; version: string; modality: string; async: boolean };
  submit_status: string;
  poll_status?: string;
  cancel_ok?: boolean;
  usage?: Record<string, number>;
  staged_assets: number;
  checks: string[];
  errors?: string[];
}

export interface AdminAsyncTask {
  id: string;
  request_id: string;
  user_id: string;
  api_key_id?: string;
  model_id: string;
  provider_id?: string;
  route_id?: string;
  plugin_id: string;
  modality: string;
  endpoint?: string;
  status: string;
  request_json?: string;
  upstream_task_id?: string;
  result_json?: string;
  error_code?: string;
  error_message?: string;
  poll_attempts: number;
  timeout_at?: string;
  created_at: string;
  updated_at: string;
  completed_at?: string;
}

export interface AdminGuardrailRule {
  id: string;
  name: string;
  kind: "keyword" | "regex";
  pattern: string;
  category: string;
  scope: "pre" | "post" | "both";
  action: "shadow" | "enforce";
  enabled: boolean;
  created_at: string;
}

export interface AdminGuardrailEndpointHealth {
  id: string;
  name: string;
  status: "healthy" | "circuit_open";
  consecutive_failures: number;
  retry_after_sec: number;
  last_error?: string;
}

export interface AdminGuardrailStats {
  endpoints?: AdminGuardrailEndpointHealth[];
  keyword_count: number;
  rules_ready: boolean;
  cache_entries: number;
  cache_hits: number;
  cache_misses: number;
  audit_queue_depth: number;
  audit_queued: number;
  audit_completed: number;
  audit_violations: number;
  audit_failures: number;
  audit_dropped: number;
}

export interface AdminModerationTestResult {
  endpoint_id?: string;
  endpoint_name?: string;
  verdict: "allowed" | "blocked" | "shadow";
  source: string;
  category?: string;
  reason?: string;
  cache_hit: boolean;
  latency_ms: number;
}

export interface AdminBackupRun {
  id: string;
  trigger: string;
  storage_key: string;
  size_bytes: number;
  sha256: string;
  status: string;
  error?: string;
  created_at: string;
  completed_at?: string;
}

export interface AuditLogEntry {
  id: string;
  actor_user_id: string;
  ip: string;
  action: string;
  target: string;
  detail?: unknown;
  created_at: string;
}

export interface AuditLogResponse {
  total: number;
  limit: number;
  offset: number;
  data: AuditLogEntry[];
}

export interface AdminProxy {
  id: string;
  name: string;
  protocol: string;
  host: string;
  port: number;
  username: string;
  has_password: boolean;
  enabled: boolean;
  bound_connection_id?: string;
  bound_connection_name?: string;
}

export interface PriceSimulationResponse {
  base_currency: string;
  retail_revision: number;
  quote?: {
    total_micro: number;
    lines: Array<{ meter: string; quantity: number; amount_micro: number }>;
  };
  simulation?: {
    retail: { total_micro: number };
    cost: { total_micro: number };
    profit_micro: number;
    allowed: boolean;
  };
  routes?: Array<{
    route_id: string;
    status: string;
    override: boolean;
    cost_revision: number;
    simulation?: {
      retail: { total_micro: number };
      cost: { total_micro: number };
      profit_micro: number;
      allowed: boolean;
    };
  }>;
}
