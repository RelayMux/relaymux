import type { PublicModelProfile } from "@/components/ui/model-catalog-data";
import type { CatalogPriceModel } from "@/lib/catalog-pricing";
export interface PortalWindowUsage {
  quota_unit?: "money" | "tokens" | "requests";
  window_kind: string;
  window_start: string;
  window_end: string;
  limit_micro: number;
  used_micro: number;
  held_micro: number;
  remaining_micro: number;
}

export interface PortalPlan {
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
}

export interface PortalRemainingSub {
  subscription: { expires_at: string };
  plan?: { id?: string; name?: string; quota_unit?: "money" | "tokens" | "requests" };
  window_total?: PortalWindowUsage | null;
  window_5h?: PortalWindowUsage | null;
  window_7d?: PortalWindowUsage | null;
}

export interface PortalActiveSub extends PortalRemainingSub {
  subscription: {
    id: string;
    plan_id: string;
    plan_revision: number;
    status: string;
    starts_at: string;
    expires_at: string;
    wallet_opt_in: boolean;
  };
  plan: PortalPlan;
}

export interface PortalOverview {
  user: {
    id: string;
    email: string;
    role: string;
    totp_enabled: boolean;
  };
  base_currency: string;
  balance_micro: number;
  balance_micro_exact?: string;
  held_micro: number;
  debt_micro: number;
  today_spend_micro: number;
  seven_day_spend_micro: number;
  daily_usage: Array<{
    date: string;
    llm_micro: number;
    multimodal_micro: number;
  }>;
  active_subscription: PortalActiveSub | null;
  active_subscriptions?: PortalActiveSub[];
}

export interface PortalApiKey {
  id: string;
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
  copyable?: boolean;
  expires_at?: string | null;
  last_used_at: string | null;
  created_at: string;
}

export interface PortalKeyStatusResult {
  id: string;
  status: string;
}

export interface PortalModelShareItem {
  model_id: string;
  requests: number;
  tokens: number;
  charge_micro: number;
  request_share_bps: number;
  token_share_bps: number;
  spend_share_bps: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
  cache_savings_micro: number;
}

export interface PortalModelAnalyticsResponse {
  items: PortalModelShareItem[];
  cache_savings_micro: number;
}

export interface PortalUsageRow {
  currency?: string;
  charge_micro_exact?: string;
  request_id: string;
  api_key_id: string;
  model_id: string;
  protocol: string;
  endpoint: string;
  is_stream: boolean;
  input_tokens: number;
  output_tokens: number;
  cached_input_tokens: number;
  cache_write_tokens?: number;
  reasoning_tokens?: number;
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
}

export interface PortalUsageSummary {
  requests: number;
  input_tokens: number;
  output_tokens: number;
  charge_micro: number;
  errors: number;
}

export interface PortalUsageResponse {
  days: number;
  total: number;
  limit: number;
  offset: number;
  summary: PortalUsageSummary;
  data: PortalUsageRow[];
}

export interface PortalOrder {
  id: string;
  kind: string;
  plan_id?: string;
  amount_micro: number;
  currency: string;
  status: string;
  checkout_url?: string;
  created_at: string;
  paid_at?: string;
}

export interface PortalPublicModel extends PublicModelProfile, Pick<CatalogPriceModel,
  "site_pricing" | "official_reference" | "exclusive_pricing"> {
  output_micro_per_1m: number;
  retail_spec_json?: string;
}

export interface PortalModelItem extends PortalPublicModel {
  available: boolean;
}

export interface ConsoleConfig {
  registration_enabled: boolean;
  online_checkout_enabled: boolean;
  redeem_purchase_url: string;
  portal_modules: {
    overview: boolean;
    models: boolean;
    keys: boolean;
    usage: boolean;
    tasks: boolean;
    billing: boolean;
    plans: boolean;
    playground: boolean;
  };
}

export interface PublicAnnouncement {
  id: string;
  title: string;
  body: string;
  level: "info" | "warning" | "critical";
  pinned: boolean;
  starts_at?: string | null;
  ends_at?: string | null;
  created_at: string;
  updated_at?: string;
}

export interface PortalMediaItem {
  id: string;
  content_type: string;
  size_bytes: number;
  url: string;
  expires_at: string;
}

export interface PortalTaskView {
  id: string;
  status: string;
  model: string;
  modality: string;
  result?: Record<string, unknown> | string | null;
  error_code?: string;
  error_message?: string;
  created_at: string;
  updated_at: string;
  completed_at?: string;
  duration_ms: number;
  media: PortalMediaItem[];
}

export interface PortalSubscriptionHistoryItem {
  id: string;
  plan_id: string;
  plan_revision: number;
  plan_name: string;
  price_micro: number;
  duration_days: number;
  quota_unit?: "money" | "tokens" | "requests";
  quota_total?: number | null;
  quota_5h_micro?: number | null;
  quota_7d_micro?: number | null;
  stacking_mode?: "queue" | "parallel";
  model_scope: string[];
  status: string;
  starts_at: string;
  expires_at: string;
  wallet_opt_in: boolean;
  window_total?: PortalWindowUsage;
  window_5h?: PortalWindowUsage;
  window_7d?: PortalWindowUsage;
}
