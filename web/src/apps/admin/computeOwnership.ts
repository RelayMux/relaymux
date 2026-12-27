import type { SignalTone } from "@/components/ui";
import type { AdminProvider, AdminRouteWithProvider, ProviderOwnership } from "./types";
import type { ComputeAccountRef, ComputeArtifact, ComputeConnection, ComputeDeployment, ComputeJob } from "./types-compute";

const NAME_MAX = 63;

export function lifecycleTone(state: string): SignalTone {
  switch (state) {
    case "published":
    case "healthy":
    case "succeeded":
    case "verified":
      return "healthy";
    case "deploying":
    case "deployed":
    case "draining":
    case "running":
    case "needs_reconcile":
      return "warning";
    case "failed":
    case "error":
      return "danger";
    default:
      return "neutral";
  }
}

export function sanitizeResourceName(raw: string): string {
  return raw
    .toLowerCase()
    .replace(/[^a-z0-9-]+/g, "-")
    .replace(/-{2,}/g, "-")
    .replace(/^-+/, "")
    .slice(0, NAME_MAX)
    .replace(/-+$/, "");
}

export function deploymentAppName(conn: ComputeConnection | undefined, slug: string): string {
  const ns = conn?.namespace_prefix ?? "";
  return sanitizeResourceName(ns ? `${ns}-${slug}` : slug);
}

// Slugs are globally unique server-side; prefer the account namespace as the disambiguator.
export function uniqueDeploymentSlug(base: string, conn: ComputeConnection | undefined, deployments: ComputeDeployment[]): string {
  const taken = new Set(deployments.map((d) => d.slug));
  const root = sanitizeResourceName(base);
  if (!root || !taken.has(root)) return root;
  const ns = conn?.namespace_prefix ?? "";
  const stem = ns ? sanitizeResourceName(`${root}-${ns}`) : root;
  if (!taken.has(stem)) return stem;
  for (let i = 2; ; i += 1) {
    const suffix = `-${i}`;
    const candidate = sanitizeResourceName(stem.slice(0, NAME_MAX - suffix.length) + suffix);
    if (!taken.has(candidate)) return candidate;
  }
}

export function connectionOptionLabel(c: ComputeConnection, directLabel: string): string {
  const egress = [c.proxy_name || directLabel, c.last_egress_ip].filter(Boolean).join(" / ");
  return [c.name, c.namespace_prefix, egress].filter(Boolean).join(" · ");
}

export function providerOptionLabel(p: AdminProvider): string {
  const tags = [p.compute_connection_name, p.proxy_name].filter(Boolean);
  return tags.length ? `${p.name} [${tags.join(" · ")}]` : p.name;
}

export function routeOwnership(rp: AdminRouteWithProvider): ProviderOwnership {
  return {
    compute_connection_id: rp.compute_connection_id ?? rp.provider.compute_connection_id,
    compute_connection_name: rp.compute_connection_name ?? rp.provider.compute_connection_name,
    compute_connection_namespace: rp.compute_connection_namespace ?? rp.provider.compute_connection_namespace,
    proxy_name: rp.proxy_name ?? rp.provider.proxy_name,
    is_orphan_modal: rp.is_orphan_modal ?? rp.provider.is_orphan_modal,
    provider_host: rp.provider_host ?? rp.provider.provider_host,
  };
}

export function isManagedComputeHost(baseURL: string): boolean {
  try {
    const host = new URL(baseURL.trim()).hostname.toLowerCase();
    return host.endsWith(".modal.run") || host.endsWith(".modal.com");
  } catch {
    return false;
  }
}

export function ipCollision(job: ComputeJob): { egress_ip: string; accounts: ComputeAccountRef[] } | null {
  try {
    const parsed = JSON.parse(job.result_json || "{}") as {
      ip_collision_warning?: { egress_ip?: string; accounts?: ComputeAccountRef[] };
    };
    const hit = parsed.ip_collision_warning;
    return hit?.accounts?.length ? { egress_ip: hit.egress_ip ?? "", accounts: hit.accounts } : null;
  } catch {
    return null;
  }
}

function compareVersions(a: string, b: string): number {
  const pa = a.split(".").map((n) => Number.parseInt(n, 10) || 0);
  const pb = b.split(".").map((n) => Number.parseInt(n, 10) || 0);
  for (let i = 0; i < Math.max(pa.length, pb.length); i += 1) {
    const diff = (pa[i] ?? 0) - (pb[i] ?? 0);
    if (diff !== 0) return diff;
  }
  return 0;
}

export interface ArtifactGroups {
  latest: ComputeArtifact[];
  supersededBy: Map<string, string>;
}

export type DeploymentJobPhase = "running" | "needs_reconcile" | "idle";

export function latestMutatingJob(deploymentId: string, jobs: ComputeJob[]): ComputeJob | undefined {
  return jobs.find((j) => j.deployment_id === deploymentId && (j.action === "deploy" || j.action === "stop"));
}

export function isJobLeaseActive(job: ComputeJob | undefined, nowMs = Date.now()): boolean {
  if (!job) return false;
  if (job.status === "queued") return true;
  if (job.status !== "running") return false;
  if (!job.lease_until) return true;
  const until = Date.parse(job.lease_until);
  return Number.isNaN(until) || until > nowMs;
}

export function deploymentJobPhase(dep: ComputeDeployment, jobs: ComputeJob[]): DeploymentJobPhase {
  const job = latestMutatingJob(dep.id, jobs);
  if (job?.status === "needs_reconcile") return "needs_reconcile";
  if (job && (job.status === "running" || job.status === "queued")) return "running";
  if (dep.lifecycle_state === "deploying" || dep.lifecycle_state === "draining") {
    return dep.last_error ? "needs_reconcile" : "running";
  }
  return "idle";
}

export function hasActiveComputeWork(deployments: ComputeDeployment[], jobs: ComputeJob[]): boolean {
  if (jobs.some((j) => j.status === "running" || j.status === "queued")) {
    return true;
  }
  return deployments.some((d) => deploymentJobPhase(d, jobs) === "running");
}

export function groupArtifactVersions(artifacts: ComputeArtifact[]): ArtifactGroups {
  const newest = new Map<string, ComputeArtifact>();
  for (const a of artifacts) {
    const cur = newest.get(a.name);
    if (!cur || compareVersions(a.version, cur.version) > 0) newest.set(a.name, a);
  }
  const supersededBy = new Map<string, string>();
  for (const a of artifacts) {
    const top = newest.get(a.name);
    if (top && top.id !== a.id) supersededBy.set(a.id, top.version);
  }
  return { latest: artifacts.filter((a) => !supersededBy.has(a.id)), supersededBy };
}
