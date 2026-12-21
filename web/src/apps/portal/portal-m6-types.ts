import { useEffect, useState } from "react";
import { apiRequest } from "@/lib/api";
import { DEFAULT_CONSOLE_CONFIG } from "./portal-workspace";
import type { ConsoleConfig } from "./types";

export interface PortalFaqItem {
  question: string;
  answer: string;
}

export interface PortalGatewayEndpoint {
  name: string;
  description: string;
  url: string;
}

export interface PortalConsoleConfig extends ConsoleConfig {
  faq_items: PortalFaqItem[];
  gateway_endpoints: PortalGatewayEndpoint[];
}

export interface PortalConsoleConfigResponse {
  registration_enabled?: boolean;
  online_checkout_enabled?: boolean;
  redeem_purchase_url?: unknown;
  portal_modules?: Partial<Record<keyof ConsoleConfig["portal_modules"], boolean>>;
  faq_items?: unknown;
  gateway_endpoints?: unknown;
}

export const DEFAULT_PORTAL_CONFIG: PortalConsoleConfig = {
  ...DEFAULT_CONSOLE_CONFIG,
  faq_items: [],
  gateway_endpoints: [],
};

const MODULE_KEYS: Array<keyof ConsoleConfig["portal_modules"]> = [
  "overview",
  "models",
  "keys",
  "usage",
  "tasks",
  "billing",
  "plans",
  "playground",
];

function cleanPlainText(value: unknown, maxLength: number): string {
  if (typeof value !== "string") return "";
  let out = "";
  for (const ch of value) {
    const code = ch.codePointAt(0) ?? 0;
    const allowedControl = ch === "\n" || ch === "\r" || ch === "\t";
    const isControl = code < 32 || code === 127 || (code >= 128 && code <= 159);
    if (allowedControl || !isControl) out += ch;
  }
  return out.replace(/[<>]/g, "").trim().slice(0, maxLength);
}

function parseFaqItems(raw: unknown): PortalFaqItem[] {
  if (!Array.isArray(raw)) return [];
  const items: PortalFaqItem[] = [];
  for (const entry of raw) {
    if (items.length >= 30) break;
    if (!entry || typeof entry !== "object") continue;
    const record = entry as Record<string, unknown>;
    const question = cleanPlainText(record.question, 400);
    const answer = cleanPlainText(record.answer, 3000);
    if (question && answer) items.push({ question, answer });
  }
  return items;
}

export function isSafeHttpUrl(raw: string): boolean {
  const authority = /^https?:\/\/([^/?#]+)/i.exec(raw)?.[1];
  if (!authority || authority.includes("@") || /[\p{White_Space}\p{Cc}<>"\\]/u.test(raw)) return false;
  try {
    const url = new URL(raw);
    if (url.protocol !== "http:" && url.protocol !== "https:") return false;
    return Boolean(url.hostname) && !url.username && !url.password;
  } catch {
    return false;
  }
}

function parseGatewayEndpoints(raw: unknown): PortalGatewayEndpoint[] {
  if (!Array.isArray(raw)) return [];
  const items: PortalGatewayEndpoint[] = [];
  for (const entry of raw) {
    if (items.length >= 10) break;
    if (!entry || typeof entry !== "object") continue;
    const record = entry as Record<string, unknown>;
    const name = cleanPlainText(record.name, 100);
    const description = cleanPlainText(record.description, 400);
    const url = cleanPlainText(record.url, 2048);
    if (name && isSafeHttpUrl(url)) items.push({ name, description, url });
  }
  return items;
}

export function mergePortalConsoleConfig(
  raw: PortalConsoleConfigResponse | null | undefined,
): PortalConsoleConfig {
  const modules =
    raw?.portal_modules && typeof raw.portal_modules === "object" ? raw.portal_modules : {};
  const portalModules = { ...DEFAULT_CONSOLE_CONFIG.portal_modules };
  for (const key of MODULE_KEYS) {
    const value = (modules as Record<string, unknown>)[key];
    if (typeof value === "boolean") portalModules[key] = value;
  }
  const purchaseUrl = raw?.redeem_purchase_url;
  return {
    registration_enabled:
      typeof raw?.registration_enabled === "boolean"
        ? raw.registration_enabled
        : DEFAULT_CONSOLE_CONFIG.registration_enabled,
    online_checkout_enabled: raw?.online_checkout_enabled === true,
    redeem_purchase_url: typeof purchaseUrl === "string" && isSafeHttpUrl(purchaseUrl) ? purchaseUrl : "",
    portal_modules: portalModules,
    faq_items: parseFaqItems(raw?.faq_items),
    gateway_endpoints: parseGatewayEndpoints(raw?.gateway_endpoints),
  };
}

export function usePortalConsoleConfig(): PortalConsoleConfig | null {
  const [config, setConfig] = useState<PortalConsoleConfig | null>(null);
  useEffect(() => {
    let active = true;
    apiRequest<PortalConsoleConfigResponse>("/api/v1/public/console-config")
      .then((res) => {
        if (active) setConfig(mergePortalConsoleConfig(res));
      })
      .catch(() => { if (active) setConfig(DEFAULT_PORTAL_CONFIG); });
    return () => {
      active = false;
    };
  }, []);
  return config;
}
