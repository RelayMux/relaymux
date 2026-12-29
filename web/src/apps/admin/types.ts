import type { ModelReferencePricing } from "./types-reference-sync";

export type ModelMarginStatus = "healthy" | "low_margin" | "lossy" | "cost_unknown" | "no_routes";

export interface ModelMarginSummary {
  status: ModelMarginStatus;
  route_count: number;
  enabled_route_count: number;
  primary_route_id?: string;
  primary_provider_id?: string;
  primary_provider_name?: string;
  primary_upstream_model?: string;
  primary_priority?: number;
  primary_cost_spec_json?: string;
  primary_cost_currency?: string;
  primary_cost_summary?: string;
  min_margin_bps?: number;
  max_margin_bps?: number;
  has_lossy_override: boolean;
}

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
  capabilities_json?: string;
  traffic_policy_json?: string;
  visible_in_storefront: boolean;
  enabled: boolean;
  sort_order: number;
  margin_summary?: ModelMarginSummary;
  reference_pricing?: ModelReferencePricing;
}

export interface ProviderOutboundProfile {
  session_id_header?: string;
  session_id_mode?: "off" | "forward" | "auto_fingerprint" | "auto_random";
  session_body_isolation?: "preserve" | "rewrite" | "strip";
  path_mode?: "auto" | "legacy" | "prefix" | "base_path";
  version_prefix?: string;
  operation_paths?: Record<string, string>;
  stream_include_usage_policy?: "auto" | "always" | "omit";
  reasoning_dialect?: "" | "thinking_object" | "enable_thinking" | "chat_template" | "omit";
  rerank_format?: "" | "cohere" | "dashscope";
  cloud_provider?: "azure" | "aws" | "vertex";
  auth_mode?: "api_key" | "entra" | "bearer" | "sigv4" | "service_account";
  azure?: { api?: "v1" | "deployment"; deployment?: string; api_version?: string };
  aws?: { api?: "converse" | "invoke" | "invoke_model" | "mantle" | "runtime_openai"; region?: string; signing_path?: "standard" | "double" };
  vertex?: { project?: string; location?: string; publisher?: string; scope?: string };
}

export interface ProviderOwnership {
  compute_connection_id?: string | null;
  compute_connection_name?: string;
  compute_connection_namespace?: string;
  proxy_name?: string;
  is_orphan_modal?: boolean;
  provider_host?: string;
}

export interface AdminProvider extends ProviderOwnership {
  id: string;
  name: string;
  protocol_type: string;
  base_url: string;
  has_api_key: boolean;
  has_auth_config?: boolean;
  outbound_profile?: ProviderOutboundProfile;
  extra_headers?: Record<string, string> | null;
  egress_mode: string;
  proxy_id: string | null;
  timeout_ms: number;
  max_concurrency: number;
  rpm_limit?: number;
  tpm_limit?: number;
  max_queue_wait_ms?: number;
  max_queue_depth?: number;
  health_status: string;
  last_error: string;
  pricing_sync_json: string;
  enabled: boolean;
}

export interface AdminRouteWithProvider extends ProviderOwnership {
  provider_name?: string;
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
    monthly_contract_id?: string;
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

export interface ReasoningDisableProbeResult {
  route_id: string;
  provider_id: string;
  provider_name: string;
  upstream_model: string;
  protocol: string;
  dialect: string;
  verdict: "ok" | "ignored" | "rejected" | "error";
  status_code: number;
  latency_ms: number;
  reasoning_tokens: number;
  output_tokens: number;
  has_thinking_block: boolean;
  content_ok: boolean;
  content_preview?: string;
  error?: string;
}

export interface AdminPlan {
  id: string;
  revision: number;
  name: string;
  price_micro: number;
  duration_days: number;
  quota_unit?: "money" | "tokens" | "requests";
  quota_total?: number | null;
  quota_5h_micro: number | null;
  quota_7d_micro: number | null;
  stacking_mode?: "queue" | "parallel";
  model_scope: string[];
  model_weights?: Record<string, number>;
  output_token_weight?: number;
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
  allowed_ips?: string[];
  rpm_limit: number | null;
  max_concurrency: number | null;
  budget_micro: number | null;
  held_micro: number;
  spent_micro: number;
  status: string;
  expires_at?: string | null;
}

export interface UserTierOverride {
  user_id: string;
  tier_id: string;
  rpm_limit_override: number | null;
  max_concurrency_override: number | null;
  max_async_tasks_override: number | null;
  bypass_rate_limits: boolean;
  updated_by?: string;
  updated_at?: string;
}

export interface EffectiveUserLimits {
  tier_id: string;
  tier_slug: string;
  tier_name?: string;
  allowed_models: string[];
  rpm_limit: number;
  max_concurrency: number;
  max_async_tasks: number;
  bypass_rate_limits: boolean;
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
  hideAttribution?: boolean;
}

export * from "./types-ops";
export * from "./types-reference-sync";
