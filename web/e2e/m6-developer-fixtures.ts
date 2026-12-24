import { randomUUID } from "node:crypto";
import { setTimeout as delay } from "node:timers/promises";
import { expect, test, type Page } from "@playwright/test";

export const ADMIN_EMAIL = process.env.RELAYMUX_ADMIN_EMAIL || "admin@relaymux.test";
export const ADMIN_PASS = process.env.RELAYMUX_ADMIN_PASSWORD || "AdminPass123!@#";
export const USER_PASSWORD = "M6DevPass123!@#";

export const FAKE_MODEL_IDS = {
  llm: "m6-llm-alpha",
  video: "m6-video-beta",
  image: "m6-image-gamma",
} as const;

export const FAKE_MODELS = [
  {
    id: FAKE_MODEL_IDS.llm,
    display_name: "M6 Alpha LLM",
    modality: "llm",
    access_mode: "public",
    billing_mode: "per_token",
    input_micro_per_1m: 12_000_000,
    output_micro_per_1m: 60_000_000,
    cache_read_micro_per_1m: 3_000_000,
    cache_write_micro_per_1m: 0,
    fixed_micro: 0,
    retail_spec_json: "",
  },
  {
    id: FAKE_MODEL_IDS.video,
    display_name: "M6 Beta Video",
    modality: "video",
    access_mode: "public",
    billing_mode: "per_call",
    input_micro_per_1m: 0,
    output_micro_per_1m: 0,
    cache_read_micro_per_1m: 0,
    cache_write_micro_per_1m: 0,
    fixed_micro: 1_800_000,
    retail_spec_json: "",
  },
  {
    id: FAKE_MODEL_IDS.image,
    display_name: "M6 Gamma Image",
    modality: "image",
    access_mode: "public",
    billing_mode: "per_call",
    input_micro_per_1m: 0,
    output_micro_per_1m: 0,
    cache_read_micro_per_1m: 0,
    cache_write_micro_per_1m: 0,
    fixed_micro: 4_500_000,
    retail_spec_json: "",
  },
];

const healthySparkline = Array.from({ length: 24 }, (_, index) => (index < 20 ? null : 9950));
const videoSparkline = Array.from({ length: 24 }, (_, index) => (index < 22 ? null : 9700));

export const FAKE_METRICS = [
  {
    id: FAKE_MODEL_IDS.llm,
    success_rate_bps: 9950,
    avg_latency_ms: 420,
    avg_tps: 42.5,
    sparkline_24h: healthySparkline,
  },
  {
    id: FAKE_MODEL_IDS.video,
    success_rate_bps: 9700,
    avg_latency_ms: 1800,
    avg_tps: 12.5,
    sparkline_24h: videoSparkline,
  },
  {
    id: FAKE_MODEL_IDS.image,
    success_rate_bps: null,
    avg_latency_ms: null,
    avg_tps: null,
    sparkline_24h: [],
  },
];

export interface LoginSession {
  cookie: string;
  csrfToken: string;
}

export interface SeededUser {
  id: string;
  email: string;
  password: string;
}

export interface ConsoleConfigSnapshot {
  registration_enabled: boolean;
  portal_modules: Record<string, boolean>;
  faq_items: Array<{ question: string; answer: string }>;
  gateway_endpoints: Array<{ name: string; description: string; url: string }>;
  footer_links: Partial<Record<"terms_url" | "privacy_url" | "support_url" | "community_url", string>>;
}

export interface AdminResponse<T> {
  status: number;
  data: T;
  raw: string;
}

export function uniqueToken(prefix: string): string {
  return `${prefix}-${Date.now().toString(36)}-${randomUUID().slice(0, 8)}`;
}

function loginRetryDelay(header: string | null, retry: number): number {
  const value = header?.trim() ?? "";
  const delayMs = /^\d+$/.test(value) ? Number(value) * 1000 : Date.parse(value) - Date.now();
  return Number.isFinite(delayMs) ? Math.max(1000, delayMs) : Math.min(5000, 1000 * 2 ** retry);
}

export async function loginForSession(
  baseURL: string,
  email: string,
  password: string,
  userAgent: string,
): Promise<LoginSession> {
  const retryDeadline = Date.now() + 65_000;
  for (let retry = 0; ; retry++) {
    const res = await fetch(new URL("/api/v1/auth/login", baseURL), {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "User-Agent": userAgent,
      },
      body: JSON.stringify({ email, password }),
    });
    const raw = await res.text();
    if (res.status === 429 && retry < 3) {
      const waitMs = loginRetryDelay(res.headers.get("Retry-After"), retry);
      if (Date.now() + waitMs <= retryDeadline) {
        // The server can ask for a full one-minute window, longer than the default test timeout.
        const info = test.info();
        if (info.timeout > 0) info.setTimeout(info.timeout + waitMs);
        await delay(waitMs);
        continue;
      }
    }
    if (res.status !== 200) {
      throw new Error(`login failed for ${email} (${userAgent}): ${res.status} ${raw}`);
    }
    const data = JSON.parse(raw) as { csrf_token?: string };
    const cookie = (res.headers.get("set-cookie") ?? "").split(";")[0];
    if (!cookie || !data.csrf_token) {
      throw new Error(`login response missing cookie/csrf for ${email}`);
    }
    return { cookie, csrfToken: data.csrf_token };
  }
}

// Keep revocation tests on explicitly created sessions with their own user agents.
export function adminLogin(baseURL: string, userAgent: string): Promise<LoginSession> {
  return loginForSession(baseURL, ADMIN_EMAIL, ADMIN_PASS, userAgent);
}

const adminSessions = new Map<string, Promise<LoginSession>>();

export async function getAdminSession(baseURL: string): Promise<LoginSession> {
  const origin = new URL(baseURL).origin;
  const previous = adminSessions.get(origin);
  const pending = (async () => {
    const existing = await previous;
    if (existing) {
      const status = await fetch(new URL("/api/v1/auth/me", origin), {
        headers: { Cookie: existing.cookie },
      });
      await status.text();
      if (status.ok) return existing;
      // A previous test may have revoked all other sessions for this administrator.
      expect(status.status, "Validate cached E2E administrator session").toBe(401);
    }
    return adminLogin(origin, "RelayMux Playwright shared admin");
  })();
  adminSessions.set(origin, pending);
  try {
    return await pending;
  } catch (error) {
    if (adminSessions.get(origin) === pending) adminSessions.delete(origin);
    throw error;
  }
}

export async function useSession(page: Page, baseURL: string, session: LoginSession): Promise<void> {
  const separator = session.cookie.indexOf("=");
  await page.context().addCookies([{
    name: session.cookie.slice(0, separator),
    value: session.cookie.slice(separator + 1),
    url: new URL(baseURL).origin,
    httpOnly: true,
    sameSite: "Lax",
  }]);
}

export async function useAdminSession(page: Page, baseURL: string): Promise<Record<string, string>> {
  const session = await getAdminSession(baseURL);
  await useSession(page, baseURL, session);
  return { "X-CSRF-Token": session.csrfToken };
}

export async function apiRequestWithSession<T>(
  baseURL: string,
  session: LoginSession,
  method: string,
  path: string,
  body?: unknown,
): Promise<AdminResponse<T>> {
  const headers: Record<string, string> = { Cookie: session.cookie };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (method !== "GET" && method !== "HEAD") {
    headers["X-CSRF-Token"] = session.csrfToken;
  }
  const res = await fetch(`${baseURL}${path}`, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const raw = await res.text();
  let parsed: unknown = null;
  if (raw) {
    try {
      parsed = JSON.parse(raw);
    } catch {
      parsed = raw;
    }
  }
  return { status: res.status, data: parsed as T, raw };
}

// Specs share a gateway. Match its base currency when pricing a new route.
export async function routeCostCurrency(base: string, admin: LoginSession, initial: "CNY" | "USD") {
  const path = "/api/v1/admin/settings";
  const current = await apiRequestWithSession<{ settings: { revision: number; base_currency: string } }>(
    base, admin, "GET", path,
  );
  expect(current.status).toBe(200);
  const { revision, base_currency } = current.data.settings;
  if (revision) return base_currency;
  const saved = await apiRequestWithSession(base, admin, "PUT", path, {
    revision, base_currency: initial, margin_floor_bps: 0, sync_fx: false,
  });
  expect(saved.status).toBe(200);
  return initial;
}

export async function seedUniqueUser(
  baseURL: string,
  admin: LoginSession,
  tag: string,
): Promise<SeededUser> {
  const email = `${uniqueToken(`m6-dev-${tag}`).toLowerCase()}@relaymux.test`;
  const res = await apiRequestWithSession<{ id?: string }>(
    baseURL,
    admin,
    "POST",
    "/api/v1/admin/users",
    {
      email,
      password: USER_PASSWORD,
      role: "user",
      balance_micro: 25_000_000,
    },
  );
  if (res.status !== 201 || !res.data?.id) {
    throw new Error(`failed to seed user: ${res.status} ${res.raw}`);
  }
  return { id: res.data.id, email, password: USER_PASSWORD };
}

export async function snapshotConsoleConfig(
  baseURL: string,
  admin: LoginSession,
): Promise<ConsoleConfigSnapshot> {
  const res = await apiRequestWithSession<{
    console_config?: Partial<ConsoleConfigSnapshot>;
  }>(baseURL, admin, "GET", "/api/v1/admin/settings");
  if (res.status !== 200) {
    throw new Error(`failed to read admin settings: ${res.status} ${res.raw}`);
  }
  const cfg = res.data.console_config ?? {};
  return {
    registration_enabled: Boolean(cfg.registration_enabled),
    portal_modules:
      cfg.portal_modules && typeof cfg.portal_modules === "object"
        ? { ...cfg.portal_modules }
        : {},
    faq_items: Array.isArray(cfg.faq_items)
      ? cfg.faq_items.map((item) => ({
          question: String(item.question ?? ""),
          answer: String(item.answer ?? ""),
        }))
      : [],
    gateway_endpoints: Array.isArray(cfg.gateway_endpoints)
      ? cfg.gateway_endpoints.map((item) => ({
          name: String(item.name ?? ""),
          description: String(item.description ?? ""),
          url: String(item.url ?? ""),
        }))
      : [],
    footer_links: { ...cfg.footer_links },
  };
}

export async function updateConsoleConfig(
  baseURL: string,
  admin: LoginSession,
  patch: Record<string, unknown>,
): Promise<void> {
  const res = await apiRequestWithSession(
    baseURL,
    admin,
    "PUT",
    "/api/v1/admin/settings",
    { console_config: patch },
  );
  if (res.status !== 200) {
    throw new Error(`failed to update console_config: ${res.status} ${res.raw}`);
  }
}

export async function restoreConsoleConfig(
  baseURL: string,
  snapshot: ConsoleConfigSnapshot,
): Promise<void> {
  const admin = await getAdminSession(baseURL);
  await updateConsoleConfig(baseURL, admin, {
    registration_enabled: snapshot.registration_enabled,
    portal_modules: snapshot.portal_modules,
    faq_items: snapshot.faq_items,
    gateway_endpoints: snapshot.gateway_endpoints,
    footer_links: snapshot.footer_links,
  });
}

export async function seedAnnouncement(
  baseURL: string,
  admin: LoginSession,
  title: string,
  body: string,
): Promise<string> {
  const res = await apiRequestWithSession<{ id?: string }>(
    baseURL,
    admin,
    "POST",
    "/api/v1/admin/announcements",
    { title, body, level: "warning", pinned: true, enabled: true },
  );
  if (res.status !== 201 || !res.data?.id) {
    throw new Error(`failed to seed announcement: ${res.status} ${res.raw}`);
  }
  return res.data.id;
}

export async function deleteAnnouncement(baseURL: string, id: string): Promise<void> {
  const admin = await getAdminSession(baseURL);
  const res = await apiRequestWithSession(
    baseURL,
    admin,
    "DELETE",
    `/api/v1/admin/announcements/${encodeURIComponent(id)}`,
  );
  if (res.status !== 200) {
    throw new Error(`failed to delete announcement: ${res.status} ${res.raw}`);
  }
}

export async function installFakeCatalogRoutes(page: Page): Promise<void> {
  await page.route(
    (url) => url.pathname === "/api/v1/public/models",
    async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ base_currency: "CNY", data: FAKE_MODELS }),
      });
    },
  );
  await page.route(
    (url) => url.pathname === "/api/v1/public/models/metrics",
    async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ data: FAKE_METRICS }),
      });
    },
  );
  await page.route(
    (url) => url.pathname === "/api/v1/public/plans",
    async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ currency: "CNY", data: [] }),
      });
    },
  );
  await page.route(
    (url) => url.pathname === "/api/v1/portal/models",
    async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          base_currency: "CNY",
          tier_name: "M6 Dev Tier",
          data: FAKE_MODELS.map((model, index) => ({
            ...model,
            available: index !== 2,
          })),
        }),
      });
    },
  );
}

export function sseBody(
  chunks: string[],
  usage?: { prompt_tokens: number; completion_tokens: number; total_tokens: number },
): string {
  const parts = chunks.map(
    (content) => `data: ${JSON.stringify({ choices: [{ delta: { content } }] })}\n\n`,
  );
  if (usage) {
    parts.push(`data: ${JSON.stringify({ choices: [], usage })}\n\n`);
  }
  parts.push("data: [DONE]\n\n");
  return parts.join("");
}

export function attachErrorCollector(page: Page): string[] {
  const errors: string[] = [];
  page.on("pageerror", (err) => errors.push(`pageerror: ${err.message}`));
  page.on("console", (msg) => {
    if (msg.type() === "error") {
      errors.push(`console.error: ${msg.text()}`);
    }
  });
  return errors;
}

export async function assertNoHorizontalOverflow(page: Page): Promise<void> {
  const metrics = await page.evaluate(() => ({
    scrollWidth: document.documentElement.scrollWidth,
    clientWidth: document.documentElement.clientWidth,
  }));
  expect(
    metrics.scrollWidth,
    `Horizontal overflow detected: scrollWidth=${metrics.scrollWidth} > clientWidth=${metrics.clientWidth}`,
  ).toBeLessThanOrEqual(metrics.clientWidth);
}

export function trackExternalRequests(page: Page): string[] {
  const external: string[] = [];
  page.on("request", (request) => {
    try {
      const url = new URL(request.url());
      if (
        (url.protocol === "http:" || url.protocol === "https:") &&
        url.hostname !== "127.0.0.1" &&
        url.hostname !== "localhost"
      ) {
        external.push(request.url());
      }
    } catch {
      // Ignore malformed/non-HTTP request URLs.
    }
  });
  return external;
}

export function collectHealthProbeRequests(page: Page): Array<{
  method: string;
  url: string;
  headers: Record<string, string>;
}> {
  const requests: Array<{ method: string; url: string; headers: Record<string, string> }> = [];
  page.on("request", (request) => {
    try {
      if (new URL(request.url()).pathname !== "/health") return;
      void request.allHeaders().then((headers) => {
        requests.push({ method: request.method(), url: request.url(), headers });
      });
    } catch {
      // Ignore malformed request URLs.
    }
  });
  return requests;
}

export function headerValue(headers: Record<string, string>, name: string): string {
  const target = name.toLowerCase();
  for (const [key, value] of Object.entries(headers)) {
    if (key.toLowerCase() === target) return value;
  }
  return "";
}

export async function signInViaUI(page: Page, email: string, password: string): Promise<void> {
  const submit = page.getByTestId("auth-submit");
  await expect(submit).toBeVisible({ timeout: 15_000 });
  await page.locator("#auth-email").fill(email);
  await page.locator("#auth-password").fill(password);
  await submit.click();
  await expect(submit).toBeHidden({ timeout: 15_000 });
}

export async function readClipboard(page: Page): Promise<string> {
  const text = await page.evaluate(() => navigator.clipboard.readText());
  return text.replace(/\r\n/g, "\n");
}
