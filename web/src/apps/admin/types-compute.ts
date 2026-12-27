export interface ComputeCapability {
  driver: string;
  verify_connection: boolean;
  deploy: boolean;
  observe: boolean;
  health_check: boolean;
  stop: boolean;
  supports_rolling_update: boolean;
  requires_runner: boolean;
  runner_available: boolean;
}

export interface ComputeStatusResponse {
  enabled: boolean;
  capabilities: ComputeCapability[];
}

export interface ComputeAccountRef {
  id: string;
  name: string;
}

export interface ComputeConnection {
  billing?: ComputeBillingSnapshot;
  id: string;
  workspace_id?: string;
  environment_name?: string;
  namespace_prefix?: string;
  last_egress_ip?: string;
  proxy_name?: string;
  proxy_protocol?: string;
  deployment_count?: number;
  provider_count?: number;
  ip_collision_accounts?: ComputeAccountRef[];
  proxy_conflict_with?: ComputeAccountRef[];
  name: string;
  driver: string;
  has_credentials: boolean;
  egress_mode: string;
  proxy_id?: string | null;
  metadata_json: string;
  status: string;
  last_verified_at?: string | null;
  last_error: string;
  enabled: boolean;
  created_at: string;
  updated_at: string;
}

export interface WorkloadBuild {
  Blueprint: {
    Name: string;
    Version: string;
    Policy: {
      model_id: string;
      endpoint_protocol: string;
      access_mode: string;
      commercial_use_allowed: boolean;
    };
    Workflow: Flow | null;
    Weights: Record<string, string>;
  };
  Target: {
    ConnectionID: string;
    GPU: string;
    Region: string;
    Mode: string;
    image: string;
    prepared?: { volume: string; archive: string; image_runtime?: string; weight_bytes: number };
  };
  Runtime: {
    Engine: string;
    Version: string;
    Dependencies: Record<string, string>;
    Nodes?: Record<string, string>;
  };
}
export interface Flow {
  graph: Record<string, unknown>;
  fields: Record<
    string,
    { node: string; param: string; type: string; min: number; max: number; default?: number | string }
  >;
  output: string;
}
export interface WorkloadInventory {
  starter: Flow;
  checkpoints: Record<string, string>;
  runtimes: WorkloadBuild["Runtime"][];
  ready: Record<string, boolean>;
  preparation_configured?: boolean;
  preparation_required?: boolean;
  leases: Array<{
    ID: string;
    RemoteID: string;
    State: string;
    PendingAction: string;
    CostMicro: number;
    VolumeID: string;
    Target: WorkloadBuild["Target"];
  }>;
  builds: Record<string, WorkloadBuild>;
}

export interface ComputeArtifact {
  build?: WorkloadBuild;
  id: string;
  name: string;
  version: string;
  driver: string;
  modality: string;
  protocol_plugin_id: string;
  runtime_spec_json: string;
  artifact_sha256: string;
  enabled: boolean;
  created_at: string;
  updated_at: string;
}

export type ScaledownSyncStatus = "inherited" | "synced" | "pending" | "mismatch" | "failed";

export interface ComputeDeployment {
  scaledown_window_override?: number | null;
  scaledown_window_observed?: number | null;
  scaledown_sync_status?: ScaledownSyncStatus;
  scaledown_sync_error?: string;
  scaledown_synced_at?: string | null;
  artifact_default_scaledown_window?: number;
  effective_scaledown_window?: number;
  scaledown_source?: "inherited" | "override";
  scaledown_supports_hot_update?: boolean;
  billing?: ComputeBillingAllocation;
  lease_id?: string;
  resource_namespace?: string;
  connection_name?: string;
  connection_namespace?: string;
  connection_egress_mode?: string;
  proxy_name?: string;
  id: string;
  slug: string;
  connection_id: string;
  artifact_id: string;
  driver: string;
  revision: number;
  app_name: string;
  remote_app_id: string;
  base_url: string;
  has_inference_secret: boolean;
  lifecycle_state: string;
  drain_deadline_at?: string | null;
  health_status: string;
  last_health_at?: string | null;
  published_provider_id?: string | null;
  published_model_id?: string | null;
  published_route_id?: string | null;
  last_error: string;
  created_at: string;
  updated_at: string;
}

export interface ComputeRevision {
  id: string;
  deployment_id: string;
  revision: number;
  artifact_id: string;
  app_name: string;
  remote_app_id: string;
  base_url: string;
  provider_id?: string | null;
  route_id?: string | null;
  state: string;
  created_at: string;
  stopped_at?: string | null;
}

export interface ComputeJob {
  id: string;
  deployment_id?: string | null;
  connection_id: string;
  revision: number;
  action: string;
  idempotency_key: string;
  status: string;
  attempts: number;
  remote_ref: string;
  sanitized_log: string;
  result_json: string;
  error_message: string;
  lease_until?: string | null;
  created_at: string;
  updated_at: string;
  completed_at?: string | null;
}

export interface ModalEnvironment {
  name: string;
  bound_connection_id?: string;
  bound_connection_name?: string;
}

export interface ModalTargetDiscovery {
  workspace_id: string;
  workspace_name: string;
  environments: ModalEnvironment[];
}

export type PublishCurrency = "USD" | "CNY";

export interface PublishRetailItem {
  meter: string;
  basis: number;
  when?: Record<string, string>;
  min?: number;
  max?: number;
  step?: number;
  incremental?: boolean;
  tiers: { through: string; price_micro: string }[];
}

export interface PublishRoutePreview {
  id: string;
  provider_name: string;
  priority: number;
  weight: number;
  enabled: boolean;
  drain_state: string;
  cost_spec_json: string;
  cost_compatible: boolean;
}

export interface ComputePublishPreview {
  match_kind: "deployment_bound" | "artifact_exact" | "incompatible_exact" | "none";
  target_model_id: string;
  matched_model: { id: string; display_name: string; modality: string; access_mode: string;
    billing_mode: string; visible_in_storefront: boolean; enabled: boolean } | null;
  compatible_models: { id: string; display_name: string }[];
  existing_routes: PublishRoutePreview[];
  base_currency: PublishCurrency;
  fx_rate_ppm: number;
  margin_floor_bps: number;
  artifact_policy: { model_id: string; endpoint_protocol: string; access_mode: string;
    commercial_use_allowed: boolean | null };
  model_fingerprint: string;
  retail_items: PublishRetailItem[];
  retail_specs?: Record<string, string>[];
  min_hold_micro: string;
  price_plan_revision: number;
}

export interface ComputeBillingAllocation {
  detail_status: "available" | "no_permission" | "unavailable" | "error";
  metered_micro?: string;
}

export interface ComputeBillingSnapshot {
  driver: string;
  billing_account_id?: string;
  period: string;
  is_current_period: boolean;
  settled: boolean;
  sync_state: "pending" | "synced" | "failed";
  detail_status: ComputeBillingAllocation["detail_status"];
  last_synced_at?: string;
  last_attempt_at?: string;
  last_error?: string;
  summary: {
    currency: "USD";
    amount_basis: "metered" | "adjusted";
    metered_micro: string;
    adjustments_micro: string;
    adjusted_micro: string;
    breakdown_micro?: { kind: string; micro: string }[];
  } | null;
  resources?: { resource_kind: string; environment?: string; resource_id?: string; metered_micro: string }[];
}

export interface ComputeBillingOverview {
  accounts: ComputeBillingSnapshot[];
  leases: Record<string, ComputeBillingAllocation>;
}
