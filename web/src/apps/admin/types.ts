export interface AdminModel {
  id: string;
  display_name: string;
  modality: string;
  access_mode: string;
  routing_strategy: string;
  sticky_enabled: boolean;
  sticky_ttl_sec: number;
  billing_mode: string;
  input_micro_per_1m: number;
  output_micro_per_1m: number;
  cache_read_micro_per_1m: number;
  cache_write_micro_per_1m: number;
  fixed_micro: number;
  min_hold_micro: number;
  retail_revision: number;
  retail_spec_json: string;
  visible_in_storefront: boolean;
  enabled: boolean;
  sort_order: number;
}

export interface AdminProvider {
  id: string;
  name: string;
  protocol_type: string;
  base_url: string;
  has_api_key: boolean;
  extra_headers?: Record<string, string> | null;
  egress_mode: string;
  proxy_id: string | null;
  timeout_ms: number;
  max_concurrency: number;
  health_status: string;
  last_error: string;
  pricing_sync_json: string;
  enabled: boolean;
}

export interface AdminRouteWithProvider {
  route: {
    id: string;
    model_id: string;
    provider_id: string;
    upstream_model: string;
    priority: number;
    weight: number;
    zone: string;
    cost_revision: number;
    cost_spec_json: string;
    plugin_id: string;
    plugin_config_json: string;
    allow_lossy_failover: boolean;
    enabled: boolean;
  };
  provider: AdminProvider;
}

export interface RouteMarginInfo {
  route_id: string;
  status: string;
  override: boolean;
  cost_revision: number;
}

export interface MarginAnalyticsResponse {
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
  cost_mix: Array<{
    label: string;
    cost_micro: number;
    pct: number;
  }>;
  alerts: Array<{
    model_id: string;
    route_id: string;
    provider_name: string;
    status: string;
    allow_lossy_failover: boolean;
  }>;
}

export interface AdminPlan {
  id: string;
  revision: number;
  name: string;
  price_micro: number;
  duration_days: number;
  quota_5h_micro: number | null;
  quota_7d_micro: number | null;
  model_scope: string[];
  enabled: boolean;
  sort_order: number;
}

export interface AdminRedeemBatch {
  id: string;
  kind: string;
  amount_micro?: number;
  plan_id?: string;
  plan_revision?: number;
  code_count: number;
  redeemed_count: number;
  revoked_count: number;
  code_expires_at?: string;
  created_at: string;
}

export interface AdminUser {
  id: string;
  email: string;
  role: string;
  status: string;
  balance_micro: number;
  held_micro: number;
  totp_enabled: boolean;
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

export interface AdminConsoleConfig {
  registration_enabled?: boolean;
  portal_modules?: Record<string, boolean>;
}

export interface AdminSettingsPayload {
  settings: {
    revision: number;
    base_currency: string;
    margin_floor_bps: number;
    sync_fx: boolean;
  };
  guardrails: {
    mode: string;
    failure_policy: string;
    external_url?: string;
    external_model?: string;
    has_external_api_key?: boolean;
    external_timeout_ms?: number;
    exempt_tiers?: string[];
    exempt_models?: string[];
  };
  paymux: {
    enabled: boolean;
    endpoint: string;
    has_secret: boolean;
  };
  media_s3?: AdminS3Config;
  backup_s3?: AdminS3Config;
  console_config?: AdminConsoleConfig;
  fx_status: string;
  usd_cny?: {
    id: string;
    rate_ppm: number;
    source: string;
    quoted_at: string;
  };
}

export interface ProbeResult {
  provider_id?: string;
  ok: boolean;
  status_code?: number;
  latency_ms?: number;
  error?: string;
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
  manifest: {
    id: string;
    version: string;
    modality: string;
    async: boolean;
  };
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
  model_id: string;
  plugin_id: string;
  modality: string;
  status: string;
  error_code?: string;
  error_message?: string;
  poll_attempts: number;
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
  created_at: string;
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
}

export interface AdminAccessTier {
  id: string;
  slug: string;
  name: string;
  allowed_models: string[];
  rpm_limit: number;
  max_concurrency: number;
  max_async_tasks: number;
  is_default: boolean;
  sort_order: number;
}

export interface AdminApiKey {
  id: string;
  user_id: string;
  name: string;
  key_prefix: string;
  allowed_models: string[];
  rpm_limit: number | null;
  max_concurrency: number | null;
  budget_micro: number | null;
  held_micro: number;
  spent_micro: number;
  status: string;
}

export interface AdminBrandConfig {
  host: string;
  brandName: string;
  subtitle: string;
  description: string;
  accentDark: string;
  accentLight: string;
  faviconUrl: string;
  defaultTheme: "dark" | "light";
  apiBaseUrl: string;
  commercialLicense: boolean;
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
