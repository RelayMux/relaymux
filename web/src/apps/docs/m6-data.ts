import { useEffect, useState } from "react";
import type { CatalogPricing } from "@/lib/catalog-pricing";
import { watchCatalogSession } from "@/lib/display-currency-context";
import type { StorefrontKey } from "@/i18n/storefront";
import { toCatalogRow, type CatalogRow, type PublicModel } from "./catalog";
import type {
  DocsAnnouncement,
  DocsFaqItem,
  DocsFooterLinks,
  DocsGatewayEndpoint,
  DocsPortalModules,
  DocsPublicStatus,
  PublicModelMetric,
} from "./m6-types";

export function statusAppearance(status: DocsPublicStatus | null): {
  tone: "healthy" | "warning" | "neutral";
  label: StorefrontKey;
} {
  if (status?.observed_status) {
    if (status.observed_status === "operational") return { tone: "healthy", label: "sfOperational" };
    if (status.observed_status === "outage" || status.observed_status === "degraded") {
      return { tone: "warning", label: status.observed_status === "outage" ? "sfStatusOutage" : "sfDegraded" };
    }
    if (status.observed_status === "maintenance") return { tone: "warning", label: "sfStatusMaintenance" };
    return { tone: "neutral", label: "sfStatusUnknown" };
  }
  if (status?.status === "ok") return { tone: "healthy", label: "sfOperational" };
  if (status?.status === "degraded") return { tone: "warning", label: "sfDegraded" };
  return { tone: "neutral", label: "sfStatusUnknown" };
}

export interface DocsDataState {
  loading: boolean;
  currency: string;
  models: CatalogRow[];
  configReady: boolean;
  registrationEnabled: boolean;
  portalModules: DocsPortalModules;
  faqItems: DocsFaqItem[];
  gatewayEndpoints: DocsGatewayEndpoint[];
  footerLinks: DocsFooterLinks;
  status: DocsPublicStatus | null;
  announcements: DocsAnnouncement[];
  metrics: Record<string, PublicModelMetric>;
}

const EMPTY_DATA: DocsDataState = {
  loading: true,
  currency: "",
  models: [],
  configReady: false,
  registrationEnabled: false,
  portalModules: { plans: false, billing: false, playground: false, keys: false },
  faqItems: [],
  gatewayEndpoints: [],
  footerLinks: {},
  status: null,
  announcements: [],
  metrics: {},
};

async function fetchPublicJson<T>(path: string, signal: AbortSignal): Promise<T> {
  const res = await fetch(path, {
    method: "GET",
    credentials: "omit",
    cache: "no-store",
    signal,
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

function sanitizeFooterLinks(raw: unknown): DocsFooterLinks {
  const record = asRecord(raw);
  const links: DocsFooterLinks = {};
  for (const key of ["terms_url", "privacy_url", "support_url", "community_url"] as const) {
    const value = record?.[key];
    if (typeof value !== "string" || !/^https?:\/\/[^/?#]/i.test(value) || /[\s\\]/u.test(value)) continue;
    try {
      const url = new URL(value);
      if (!url.username && !url.password) links[key] = url.href;
    } catch {
      continue;
    }
  }
  return links;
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
  const [exclusive, setExclusive] = useState<Record<string, CatalogPricing>>({});

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    function update(next: Partial<DocsDataState>) {
      if (!signal.aborted) setState((current) => ({ ...current, ...next }));
    }

    function refreshModels() {
      return fetchPublicJson<{ base_currency?: string; data?: PublicModel[] }>("/api/v1/public/models", signal).then((body) => update({
        loading: false,
        currency: body.base_currency ?? "",
        models: Array.isArray(body.data) ? body.data.map(toCatalogRow) : [],
      })).catch(() => update({ loading: false }));
    }
    void refreshModels();

    let identity: string | null | undefined;
    let pricingRequest: AbortController | undefined;
    let sessionCheck = 0;
    const readIdentity = async (requestSignal: AbortSignal) => {
      const data = await fetch("/api/v1/auth/session", { cache: "no-store", signal: requestSignal });
      if (!data.ok) throw new Error("Session lookup failed");
      const session = await data.json() as { authenticated: boolean; user?: { id: string } };
      return session.authenticated ? session.user?.id ?? null : null;
    };
    async function refreshIdentity() {
      const check = ++sessionCheck;
      let next: string | null;
      try {
        next = await readIdentity(signal);
      } catch {
        next = null;
      }
      if (signal.aborted || check !== sessionCheck || identity === next) return;
      const wasKnown = identity !== undefined;
      identity = next;
      pricingRequest?.abort();
      setExclusive({});
      if (wasKnown) void refreshModels();
      if (!next) return;

      const request = new AbortController();
      pricingRequest = request;
      try {
        const response = await fetch("/api/v1/portal/models", { cache: "no-store", signal: request.signal });
        if (!response.ok) return;
        const body = await response.json() as { data?: Array<{ id: string; exclusive_pricing?: CatalogPricing }> };
        if (await readIdentity(request.signal) !== next) {
          void refreshIdentity();
          return;
        }
        if (!request.signal.aborted) {
          setExclusive(Object.fromEntries((body.data ?? []).flatMap(({ id, exclusive_pricing }) =>
            exclusive_pricing ? [[id, exclusive_pricing]] : [])));
        }
      } catch {
        // The public rates remain usable while the personalized catalog is unavailable.
      }
    }
    void refreshIdentity();
    const stopWatchingSession = watchCatalogSession(() => void refreshIdentity());
    void fetchPublicJson<Record<string, unknown>>("/api/v1/public/console-config", signal)
      .then((body) => {
        const modules = asRecord(body.portal_modules);
        update({
          configReady: true,
          registrationEnabled: body.registration_enabled === true,
          portalModules: {
            plans: modules?.plans !== false,
            billing: modules?.billing !== false,
            playground: modules?.playground !== false,
            keys: modules?.keys !== false,
          },
          faqItems: sanitizeFaqItems(body.faq_items),
          gatewayEndpoints: sanitizeGatewayEndpoints(body.gateway_endpoints),
          footerLinks: sanitizeFooterLinks(body.footer_links),
        });
      })
      .catch(() => update({ configReady: true }));
    void fetchPublicJson<{ data?: unknown }>("/api/v1/public/models/metrics", signal)
      .then((body) => update({ metrics: sanitizeMetrics(body.data) }))
      .catch(() => undefined);

    let timer: number | undefined;
    async function refreshPublicStatus() {
      if (!document.hidden) {
        await Promise.allSettled([
          fetchPublicJson<DocsPublicStatus>("/api/v1/public/status", signal)
            .then((status) => update({ status }))
            .catch(() => update({ status: null })),
          fetchPublicJson<{ data?: DocsAnnouncement[] }>("/api/v1/public/announcements", signal)
            .then((body) => update({ announcements: Array.isArray(body.data) ? body.data : [] })),
        ]);
      }
      if (!signal.aborted) timer = window.setTimeout(() => void refreshPublicStatus(), 30_000);
    }
    void refreshPublicStatus();
    return () => {
      controller.abort();
      pricingRequest?.abort();
      stopWatchingSession();
      window.clearTimeout(timer);
    };
  }, []);

  if (!Object.keys(exclusive).length) return state;
  return { ...state, models: state.models.map((model) => Object.hasOwn(exclusive, model.id)
    ? { ...model, pricing: { ...model.pricing, exclusive_pricing: exclusive[model.id] } }
    : model) };
}
