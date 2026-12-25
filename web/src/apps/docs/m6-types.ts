import type { AnnouncementIdentity } from "@/lib/announcement-dismiss";

export interface PublicModelMetric {
  id: string;
  success_rate_bps: number | null;
  avg_latency_ms: number | null;
  avg_tps: number | null;
  sparkline_24h: Array<number | null>;
}

export interface DocsFaqItem {
  question: string;
  answer: string;
}

export interface DocsGatewayEndpoint {
  name: string;
  description: string;
  url: string;
}

export interface DocsFooterLinks {
  terms_url?: string;
  privacy_url?: string;
  support_url?: string;
  community_url?: string;
}

export interface DocsPortalModules {
  plans: boolean;
  billing: boolean;
  playground: boolean;
  keys: boolean;
}

export interface DocsPublicStatus {
  status: "ok" | "degraded";
  observed_status?: "operational" | "degraded" | "outage" | "unknown" | "maintenance";
  version?: string;
  checked_at?: string;
  models?: Array<{ id: string; display_name?: string; modality: string; available: boolean }>;
}

export interface DocsAnnouncement extends AnnouncementIdentity {
  level: "info" | "warning" | "critical";
  pinned: boolean;
  created_at: string;
}

export type { PriceUnit } from "@/lib/catalog-pricing";

export type LatencyState =
  | { status: "idle" }
  | { status: "pending" }
  | { status: "success"; ms: number; httpStatus: number }
  | { status: "error"; reason: "timeout" | "network" };
