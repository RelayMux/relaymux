import { useEffect, useState } from "react";
import { toCatalogRow, type CatalogRow, type PublicModel, type PublicPlan } from "./catalog";
import type {
  DocsFaqItem,
  DocsGatewayEndpoint,
  PublicModelMetric,
} from "./m6-types";

export interface DocsDataState {
  loading: boolean;
  currency: string;
  models: CatalogRow[];
  plans: PublicPlan[];
  faqItems: DocsFaqItem[];
  gatewayEndpoints: DocsGatewayEndpoint[];
  metrics: Record<string, PublicModelMetric>;
}

const EMPTY_DATA: DocsDataState = {
  loading: true,
  currency: "",
  models: [],
  plans: [],
  faqItems: [],
  gatewayEndpoints: [],
  metrics: {},
};

async function fetchPublicJson<T>(path: string): Promise<T> {
  const res = await fetch(path, {
    method: "GET",
    credentials: "omit",
    cache: "no-store",
    headers: { Accept: "application/json" },
  });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return (await res.json()) as T;
}

function asRecord(value: unknown): Record<string, unknown> | null {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null;
}

function finiteNumberOrNull(value: unknown): number | null {
  return typeof value === "number" && Number.isFinite(value) ? value : null;
}

function sanitizeFaqItems(raw: unknown): DocsFaqItem[] {
  if (!Array.isArray(raw)) return [];
  const items: DocsFaqItem[] = [];
  for (const entry of raw) {
    const rec = asRecord(entry);
    if (!rec || typeof rec.question !== "string" || typeof rec.answer !== "string") continue;
    const question = rec.question.trim();
    const answer = rec.answer.trim();
    if (!question || !answer) continue;
    items.push({ question, answer });
  }
  return items;
}

function sanitizeGatewayEndpoints(raw: unknown): DocsGatewayEndpoint[] {
  if (!Array.isArray(raw)) return [];
  const endpoints: DocsGatewayEndpoint[] = [];
  for (const entry of raw) {
    const rec = asRecord(entry);
    if (!rec || typeof rec.name !== "string" || typeof rec.url !== "string") continue;
    const name = rec.name.trim();
    const url = rec.url.trim();
    if (!name || !/^https?:\/\//i.test(url)) continue;
    const description = typeof rec.description === "string" ? rec.description.trim() : "";
    endpoints.push({ name, description, url });
  }
  return endpoints;
}

function sanitizeSparkline(raw: unknown): Array<number | null> {
  const source = Array.isArray(raw) ? raw : [];
  return Array.from({ length: 24 }, (_, idx) => finiteNumberOrNull(source[idx]));
}

function sanitizeMetrics(raw: unknown): Record<string, PublicModelMetric> {
  const metrics: Record<string, PublicModelMetric> = {};
  if (!Array.isArray(raw)) return metrics;
  for (const entry of raw) {
    const rec = asRecord(entry);
    if (!rec || typeof rec.id !== "string" || !rec.id.trim()) continue;
    metrics[rec.id] = {
      id: rec.id,
      success_rate_bps: finiteNumberOrNull(rec.success_rate_bps),
      avg_latency_ms: finiteNumberOrNull(rec.avg_latency_ms),
      avg_tps: finiteNumberOrNull(rec.avg_tps),
      sparkline_24h: sanitizeSparkline(rec.sparkline_24h),
    };
  }
  return metrics;
}

export function useDocsData(): DocsDataState {
  const [state, setState] = useState<DocsDataState>(EMPTY_DATA);

  useEffect(() => {
    let active = true;

    async function load() {
      const [modelsRes, plansRes, configRes, metricsRes] = await Promise.allSettled([
        fetchPublicJson<{ base_currency?: string; data?: PublicModel[] }>("/api/v1/public/models"),
        fetchPublicJson<{ currency?: string; data?: PublicPlan[] }>("/api/v1/public/plans"),
        fetchPublicJson<Record<string, unknown>>("/api/v1/public/console-config"),
        fetchPublicJson<{ data?: unknown }>("/api/v1/public/models/metrics"),
      ]);
      if (!active) return;
      const modelsBody = modelsRes.status === "fulfilled" ? modelsRes.value : null;
      const plansBody = plansRes.status === "fulfilled" ? plansRes.value : null;
      const configBody = configRes.status === "fulfilled" ? configRes.value : null;
      const metricsBody = metricsRes.status === "fulfilled" ? metricsRes.value : null;
      const models = (Array.isArray(modelsBody?.data) ? modelsBody.data : []).map((model) =>
        toCatalogRow(model),
      );
      const plans = Array.isArray(plansBody?.data) ? plansBody.data : [];
      const currency = modelsBody?.base_currency || plansBody?.currency || "";
      setState({
        loading: false,
        currency,
        models,
        plans,
        faqItems: sanitizeFaqItems(configBody?.faq_items),
        gatewayEndpoints: sanitizeGatewayEndpoints(configBody?.gateway_endpoints),
        metrics: sanitizeMetrics(metricsBody?.data),
      });
    }

    void load();
    return () => {
      active = false;
    };
  }, []);

  return state;
}
