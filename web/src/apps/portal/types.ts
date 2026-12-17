export interface PortalWindowUsage {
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
  quota_5h_micro: number | null;
  quota_7d_micro: number | null;
  model_scope: string[];
}

export interface PortalActiveSub {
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
  window_5h?: PortalWindowUsage;
  window_7d?: PortalWindowUsage;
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
}

export interface PortalApiKey {
  id: string;
  name: string;
  key_prefix: string;
  allowed_models: string[];
  rpm_limit: number | null;
  max_concurrency: number | null;
  budget_micro: number | null;
  held_micro: number;
  spent_micro: number;
  status: string;
  expires_at?: string | null;
  last_used_at: string | null;
  created_at: string;
}

export interface PortalUsageRow {
  request_id: string;
  api_key_id: string;
  model_id: string;
  protocol: string;
  endpoint: string;
  is_stream: boolean;
  input_tokens: number;
  output_tokens: number;
  cached_input_tokens: number;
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

export interface PortalPublicModel {
  id: string;
  display_name: string;
  modality: string;
  billing_mode: string;
  input_micro_per_1m: number;
  output_micro_per_1m: number;
  fixed_micro: number;
  retail_spec_json?: string;
}
