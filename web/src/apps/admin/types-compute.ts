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

export interface ComputeConnection {
  id: string;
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

export interface ComputeArtifact {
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

export interface ComputeDeployment {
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
  created_at: string;
  updated_at: string;
  completed_at?: string | null;
}
