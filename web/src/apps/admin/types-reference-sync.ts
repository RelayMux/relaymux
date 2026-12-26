export type ReferencePricingMode = "fixed" | "follow_reference";

export type ReferenceBreakerStatus = "normal" | "tripped";

export type ReferenceCatalogScope = "active" | "all";

export type ReferenceBreakerAlertKind =
  | "price_spike"
  | "non_positive_price"
  | "coverage_drop";

export interface ReferenceBreakerAlert {
  kind: ReferenceBreakerAlertKind | string;
  model?: string;
  meter?: string;
  previous?: string;
  candidate?: string;
  message: string;
}

export interface ReferenceVersion {
  id: string;
  source_id: string;
  digest: string;
  source_digest: string;
  parser_version: number;
  observed_at: number;
  entry_count: number;
  previous_id?: string;
  reviewed_at?: number;
  effective_at?: number;
  review_reason?: string;
}

export interface ReferenceSourceState {
  id: string;
  enabled: boolean;
  last_check?: number;
  last_success?: number;
  last_error?: string;
  latest_id?: string;
  previous_id?: string;
  active_version_id?: string;
  pending_version_id?: string;
  breaker_status: ReferenceBreakerStatus | string;
  breaker_reason?: string;
  breaker_alerts?: ReferenceBreakerAlert[];
}

export interface ReferenceSourceSummary {
  id: string;
  url: string;
  official: boolean;
  bindable?: boolean;
  stale: boolean;
  state: ReferenceSourceState;
  versions: ReferenceVersion[];
}

export interface UnifiedReferenceModel {
  reference_model: string;
  vendor: string;
  source_id: string;
  source_label: string;
  version_id?: string;
  input_micro_per_1m: number;
  output_micro_per_1m: number;
  cache_read_micro_per_1m: number;
  cache_write_micro_per_1m: number;
  currency: "USD" | "CNY" | string;
}

export interface ModelReferencePricing {
  model_id: string;
  pricing_mode: ReferencePricingMode | string;
  reference_model?: string;
  reference_source?: string;
  multiplier_ppm: number;
  resolved_source?: string;
  resolved_version_id?: string;
  last_synced_at?: number;
  updated_at?: number;
}

export interface ReferenceCatalogRow {
  model_id?: string;
  display_name?: string;
  modality?: string;
  enabled?: boolean;
  reference_model?: string;
  vendor?: string;
  source_id?: string;
  source_label?: string;
  version_id?: string;
  currency: "USD" | "CNY" | string;
  input_micro_per_1m: number;
  output_micro_per_1m: number;
  cache_read_micro_per_1m: number;
  cache_write_micro_per_1m: number;
  storefront_input_micro_per_1m?: number;
  storefront_output_micro_per_1m?: number;
  storefront_cache_read_micro_per_1m?: number;
  storefront_cache_write_micro_per_1m?: number;
  pricing_mode?: ReferencePricingMode | string;
  multiplier_ppm?: number;
  status: string;
  last_synced_at?: number;
  reference_pricing?: ModelReferencePricing;
}

export interface ReferenceCatalogResponse {
  scope: ReferenceCatalogScope;
  rows: ReferenceCatalogRow[];
  sources: ReferenceSourceSummary[];
  auto_sync_enabled: boolean;
  fallback_active?: boolean;
  fx_rate_ppm?: number;
}

export interface ReferenceMatchResponse {
  model_id: string;
  recommended: UnifiedReferenceModel | null;
  candidates: UnifiedReferenceModel[];
}

export interface ReferenceSyncSourceResult {
  source_id: string;
  changed: boolean;
  applied: boolean;
  tripped: boolean;
  version_id?: string;
  recalculated_models?: number;
  breaker_reason?: string;
  breaker_alerts?: ReferenceBreakerAlert[];
  error?: string;
}

export interface ReferenceSyncAllResponse {
  results: ReferenceSyncSourceResult[];
  recalculated_models: number;
}

export interface ReferenceAutoSyncRequest {
  enabled: boolean;
}

export interface ReferenceBreakerActionRequest {
  version_id: string;
  reason: string;
}
