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
  if (artifact.build) {
    return { ...artifact.build.Blueprint.Policy, gpu: artifact.build.Target.GPU, scaledown_window_sec: 180 };
  }
  return JSON.parse(artifact.runtime_spec_json) as ArtifactSpec;
}

export function deploymentSlug(artifact?: ComputeArtifact) {
  if (artifact?.build) return artifact.name.toLowerCase().replace(/[^a-z0-9-]/g, "-").slice(0, 28) + "-" + artifact.id.slice(-8);
  return artifact?.id.replace(/^art-modal-/, "").replace(/-v\d+$/, "") ?? "";
}
