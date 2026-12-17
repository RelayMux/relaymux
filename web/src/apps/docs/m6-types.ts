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

export type CatalogView = "table" | "cards";

export type PriceUnit = "1m" | "1k";

export type LatencyState =
  | { status: "idle" }
  | { status: "pending" }
  | { status: "success"; ms: number; httpStatus: number }
  | { status: "error"; reason: "timeout" | "network" };
