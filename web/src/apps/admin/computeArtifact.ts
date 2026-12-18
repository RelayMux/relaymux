import type { ComputeArtifact } from "./types-compute";

interface ArtifactSpec {
  model_id?: string;
  gpu?: string;
  cpu?: number;
  memory_mib?: number;
  gpu_snapshot?: boolean;
  scaledown_window_sec?: number;
  endpoint_protocol?: string;
  access_mode?: string;
  commercial_use_allowed?: boolean;
  starter?: boolean;
}

export function artifactSpec(artifact?: ComputeArtifact): ArtifactSpec {
  if (!artifact) return {};
  return JSON.parse(artifact.runtime_spec_json) as ArtifactSpec;
}

export function deploymentSlug(artifact?: ComputeArtifact) {
  return artifact?.id.replace(/^art-modal-/, "").replace(/-v\d+$/, "") ?? "";
}
