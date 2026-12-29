import http from "node:http";
import { expect, test, type Locator, type Page } from "@playwright/test";
import { grantClipboardAccess } from "./clipboard";
import { chooseSelectOption } from "./select";
import { ADMIN_EMAIL, ADMIN_PASS, getAdminSession, useAdminSession } from "./m6-developer-fixtures";
import {
  assertCreateCtaFlow,
  assertMintBatchCtaFlow,
  fillAndWaitForQuery,
} from "./m6-ops";

const BUYER_EMAIL = "customer@relaymux.test";
const BUYER_PASS = "CustomerPass123!@#";
const ANNOUNCEMENT_TITLE = "Gateway Maintenance Window";
const LIGHT_PRIMARY = "#7624f4";
const DARK_PRIMARY = "#c8ff00";

async function expectTheme(page: Page, theme: "light" | "dark") {
  await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
  await expect(page.locator("body")).toHaveCSS("background-color",
    theme === "dark" ? "rgb(3, 8, 10)" : "rgb(252, 252, 254)");
  expect(await page.locator("html").evaluate((el) => getComputedStyle(el).getPropertyValue("--primary").trim()))
    .toBe(theme === "dark" ? DARK_PRIMARY : LIGHT_PRIMARY);
}

async function assertPublicStatusPage(page: Page, theme: "light" | "dark") {
  const publicStatus = page.waitForResponse((res) => new URL(res.url()).pathname === "/api/v1/public/status" && res.ok());
  await page.goto(`/status?theme=${theme}`);
  await expectTheme(page, theme);
  expect((await (await publicStatus).json()).models).toEqual(expect.arrayContaining([
    expect.objectContaining({ id: "claude-sonnet-4-6", display_name: "Claude Sonnet 4.6", available: true }),
    expect.objectContaining({ id: "kling-v2-master", display_name: "Kling V2 Master", available: true }),
  ]));
  const main = page.getByRole("main");
  await expect(page.getByTestId("docs-public-status")).toHaveCount(0);
  await expect(main.getByRole("heading", { level: 2 })).toHaveText([
    "Service history", "Service Announcements", "Endpoint Latency Tester",
  ]);
  await expect(main.locator("#announcements").getByText(ANNOUNCEMENT_TITLE)).toBeVisible();
  await expect(main.locator("#latency").getByRole("heading", { name: "Endpoint Latency Tester" })).toBeVisible();
  await assertNoHorizontalOverflow(page);
}

async function assertPortalPlanCardLayout(page: Page): Promise<void> {
  const planCard = page
    .getByTestId("portal-plan-card")
    .filter({ hasText: "Pro Monthly" })
    .first();
  await expect(planCard).toBeVisible();
  await expect(planCard).toContainText("Pro Monthly");
  const layout = await planCard.evaluate((el) => {
    const bodyRect = el.getBoundingClientRect();
    const style = getComputedStyle(el);
    const padding = {
      top: Number.parseFloat(style.paddingTop),
      right: Number.parseFloat(style.paddingRight),
      bottom: Number.parseFloat(style.paddingBottom),
      left: Number.parseFloat(style.paddingLeft),
    };
    const action = el.querySelector<HTMLElement>("button");
    if (!action) {
      throw new Error("Portal plan card is missing its purchase action");
    }
    const actionRect = action.getBoundingClientRect();
    const overlaps = (a: DOMRect, b: DOMRect) =>
      a.left < b.right && a.right > b.left && a.top < b.bottom && a.bottom > b.top;
    let minInset = Math.min(
      actionRect.left - bodyRect.left,
      bodyRect.right - actionRect.right,
      actionRect.top - bodyRect.top,
      bodyRect.bottom - actionRect.bottom,
    );
    let overlapsAction = false;
    for (const node of Array.from(el.querySelectorAll<HTMLElement>("*"))) {
      if (node === action || action.contains(node) || node.contains(action)) continue;
      if (!(node.textContent ?? "").trim()) continue;
      const rect = node.getBoundingClientRect();
      if (rect.width <= 0 || rect.height <= 0) continue;
      minInset = Math.min(
        minInset,
        rect.left - bodyRect.left,
        bodyRect.right - rect.right,
        rect.top - bodyRect.top,
        bodyRect.bottom - rect.bottom,
      );
      if (overlaps(rect, actionRect)) overlapsAction = true;
    }
    return { padding, minInset, overlapsAction };
  });
  expect(layout.padding.top).toBeGreaterThanOrEqual(12);
  expect(layout.padding.right).toBeGreaterThanOrEqual(12);
  expect(layout.padding.bottom).toBeGreaterThanOrEqual(12);
  expect(layout.padding.left).toBeGreaterThanOrEqual(12);
  expect(layout.minInset).toBeGreaterThanOrEqual(12);
  expect(layout.overlapsAction).toBe(false);
}

let seededRedeemCode = "";
let seededOnce = false;

function attachErrorCollector(page: Page) {
  const errors: string[] = [];
  page.on("pageerror", (err) => errors.push(`pageerror: ${err.message}`));
  page.on("console", (msg) => {
    if (msg.type() === "error") {
      errors.push(`console.error: ${msg.text()}`);
    }
  });
  return errors;
}

async function exerciseCatalogFilters(page: Page, catalog: Locator, triggerId: string) {
  const trigger = catalog.getByTestId(triggerId);
  const mobile = await trigger.isVisible();
  if (mobile) await trigger.click();
  const filters = mobile ? page.getByRole("dialog", { name: "Filters" }) : catalog.getByRole("complementary", { name: "Filters" });
  await expect(filters).toBeVisible();
  const inputModes = filters.getByRole("button", { name: "Input modalities" });
  await expect(inputModes).toHaveAttribute("aria-expanded", "true");
  await inputModes.click();
  await expect(inputModes).toHaveAttribute("aria-expanded", "false");
  await inputModes.click();
  const inputFilters = filters.getByRole("region", { name: "Input modalities" });
  await expect(inputFilters.getByRole("checkbox", { name: "Text", exact: true })).toBeVisible();

  const outputVideo = filters.getByRole("region", { name: "Output modalities" })
    .getByRole("checkbox", { name: "Video", exact: true });
  const closeMobileFilters = async () => {
    await page.keyboard.press("Escape");
    await expect(filters).toBeHidden();
    await expect(trigger).toBeFocused();
  };
  await outputVideo.check();
  if (mobile) await closeMobileFilters();
  await expect(catalog.getByRole("tab", { name: "All 1", exact: true })).toBeVisible();
  if (mobile) await trigger.click();
  await outputVideo.uncheck();
  if (mobile) await closeMobileFilters();
  await expect(catalog.getByRole("tab", { name: "All 2", exact: true })).toBeVisible();
}

async function assertNoHorizontalOverflow(page: Page) {
  const metrics = await page.evaluate(() => ({
    scrollWidth: document.documentElement.scrollWidth,
    clientWidth: document.documentElement.clientWidth,
  }));
  expect(
    metrics.scrollWidth,
    `Horizontal overflow detected: scrollWidth=${metrics.scrollWidth} > clientWidth=${metrics.clientWidth}`,
  ).toBeLessThanOrEqual(metrics.clientWidth);
}

async function readMintedKeyValue(page: Page): Promise<string> {
  return page.getByTestId("portal-minted-key-value").evaluate((el) => {
    if (el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement) {
      return el.value.trim();
    }
    return (el.textContent ?? "").trim();
  });
}

async function readClipboardText(page: Page): Promise<string> {
  const text = await page.evaluate(async () => {
    if (!navigator.clipboard?.readText) return "";
    return navigator.clipboard.readText();
  });
  return text.replace(/\r\n/g, "\n");
}

function rawHttpGet(urlStr: string, hostHeader: string): Promise<{ status: number; body: string }> {
  return new Promise((resolve, reject) => {
    const parsed = new URL(urlStr);
    const req = http.request(
      {
        hostname: parsed.hostname,
        port: parsed.port,
        path: parsed.pathname + parsed.search,
        method: "GET",
        headers: { Host: hostHeader },
      },
      (res) => {
        const chunks: Buffer[] = [];
        res.on("data", (c: Buffer) => chunks.push(c));
        res.on("end", () =>
          resolve({
            status: res.statusCode ?? 0,
            body: Buffer.concat(chunks).toString("utf8"),
          }),
        );
      },
    );
    req.on("error", reject);
    req.end();
  });
}

async function seedLiveBackend(baseURL: string) {
  if (seededOnce) return;

  // 1. Use the shared administrator session for fixture setup.
  const { cookie, csrfToken } = await getAdminSession(baseURL);
  const headers = {
    "Content-Type": "application/json",
    Cookie: cookie,
    "X-CSRF-Token": csrfToken,
  };

  async function adminPost(path: string, method: "POST" | "PUT", body: unknown) {
    const res = await fetch(`${baseURL}${path}`, {
      method,
      headers,
      body: JSON.stringify(body),
    });
    const text = await res.text();
    return { status: res.status, json: text ? JSON.parse(text) : null };
  }

  // 2. Configure base currency (CNY) + 0 bps floor.
  const settingsGet = await fetch(`${baseURL}/api/v1/admin/settings`, { headers: { Cookie: cookie } });
  const settingsData = (await settingsGet.json()) as { settings: { revision: number } };
  if (settingsData.settings.revision === 0) {
    const saved = await adminPost("/api/v1/admin/settings", "PUT", {
      revision: 0,
      base_currency: "CNY",
      margin_floor_bps: 0,
      sync_fx: false,
    });
    expect(saved.status).toBe(200);
  }

  // 3. Create live providers (names never allowed in portal DOM!).
  const provSafe = await adminPost("/api/v1/admin/providers", "POST", {
    name: "CN-Relay-Alpha",
    protocol_type: "openai_chat",
    base_url: "https://relay.example.test/v1",
    api_key: "sk-vendor-safe",
    egress_mode: "direct",
    enabled: true,
  });
  const provMonthly = await adminPost("/api/v1/admin/providers", "POST", {
    name: "CPA-Claude-Pool",
    protocol_type: "anthropic",
    base_url: "https://pool.example.test",
    api_key: "sk-vendor-pool",
    egress_mode: "direct",
    enabled: true,
  });

  const providersList = (await (await fetch(`${baseURL}/api/v1/admin/providers`, { headers: { Cookie: cookie } })).json()) as {
    data: Array<{ id: string; name: string }>;
  };
  const safeProvId = provSafe.json?.id ?? providersList.data.find((p) => p.name === "CN-Relay-Alpha")?.id;
  const poolProvId = provMonthly.json?.id ?? providersList.data.find((p) => p.name === "CPA-Claude-Pool")?.id;
  expect(safeProvId).toBeTruthy();
  expect(poolProvId).toBeTruthy();

  // 4. Create live LLM and Video storefront models.
  await adminPost("/api/v1/admin/models", "POST", {
    id: "claude-sonnet-4-6",
    display_name: "Claude Sonnet 4.6",
    modality: "llm",
    access_mode: "public",
    routing_strategy: "failover",
    sticky_enabled: true,
    billing_mode: "per_token",
    input_micro_per_1m: 12_000_000,
    output_micro_per_1m: 60_000_000,
    visible_in_storefront: true,
    enabled: true,
  });
  await adminPost("/api/v1/admin/models", "POST", {
    id: "kling-v2-master",
    display_name: "Kling V2 Master",
    modality: "video",
    access_mode: "public",
    routing_strategy: "failover",
    billing_mode: "per_call",
    fixed_micro: 1_800_000,
    visible_in_storefront: true,
    enabled: true,
  });

  // 5. Attach routes (1 safe metered + 1 monthly pool + 1 audited lossy override).
  await adminPost("/api/v1/admin/models/claude-sonnet-4-6/routes", "POST", {
    provider_id: safeProvId,
    upstream_model: "claude-sonnet-4-6",
    priority: 10,
    weight: 70,
    zone: "cn",
    cost_spec_json: JSON.stringify({
      v: 1,
      currency: "CNY",
      items: [
        { meter: "input_tokens", basis: 1_000_000, tiers: [{ price_micro: 7_800_000 }] },
        { meter: "output_tokens", basis: 1_000_000, tiers: [{ price_micro: 39_000_000 }] },
      ],
    }),
    enabled: true,
  });
  await adminPost("/api/v1/admin/models/claude-sonnet-4-6/routes", "POST", {
    provider_id: poolProvId,
    upstream_model: "claude-sonnet-4-6-lossy",
    priority: 20,
    weight: 30,
    zone: "global",
    allow_lossy_failover: true,
    cost_spec_json: JSON.stringify({
      v: 1,
      currency: "CNY",
      items: [
        { meter: "input_tokens", basis: 1_000_000, tiers: [{ price_micro: 21_000_000 }] },
        { meter: "output_tokens", basis: 1_000_000, tiers: [{ price_micro: 80_000_000 }] },
      ],
    }),
    enabled: true,
  });
  await adminPost("/api/v1/admin/models/kling-v2-master/routes", "POST", {
    provider_id: poolProvId,
    upstream_model: "kling-v2-master",
    priority: 10,
    weight: 100,
    zone: "cn",
    cost_spec_json: JSON.stringify({
      v: 1,
      currency: "CNY",
      monthly_fee_micro: 4_800_000_000,
    }),
    enabled: true,
  });

  // 6. Create subscription plan, customer user with balance, grant plan, and mint wallet voucher.
  const planRes = await adminPost("/api/v1/admin/plans", "POST", {
    name: "Pro Monthly",
    price_micro: 99_000_000,
    duration_days: 30,
    quota_5h_micro: 20_000_000,
    quota_7d_micro: 100_000_000,
    model_scope: ["*"],
    enabled: true,
  });
  const planId = planRes.json?.id;

  const userRes = await adminPost("/api/v1/admin/users", "POST", {
    email: BUYER_EMAIL,
    password: BUYER_PASS,
    role: "user",
    balance_micro: 42_850_000,
  });
  expect([201, 409], "Create or reuse the smoke customer").toContain(userRes.status);
  if (userRes.status === 201 && planId) {
    await adminPost(`/api/v1/admin/users/${userRes.json.id}/subscriptions`, "POST", {
      plan_id: planId,
    });
  }

  const batchRes = await adminPost("/api/v1/admin/redeem-batches", "POST", {
    kind: "wallet",
    amount_micro: 5_000_000,
    code_count: 1,
  });
  if (batchRes.status === 201 && batchRes.json?.codes?.[0]) {
    seededRedeemCode = batchRes.json.codes[0];
  }

  // 7. Seed a pinned active announcement idempotently (Admin -> DB -> Docs/Portal).
  const annListRes = await fetch(`${baseURL}/api/v1/admin/announcements`, {
    headers: { Cookie: cookie },
  });
  expect(annListRes.status).toBe(200);
  const annList = (await annListRes.json()) as { data?: Array<{ title: string }> };
  if (!(annList.data ?? []).some((a) => a.title === ANNOUNCEMENT_TITLE)) {
    const created = await adminPost("/api/v1/admin/announcements", "POST", {
      title: ANNOUNCEMENT_TITLE,
      body: "Scheduled gateway maintenance Sunday 02:00-04:00 UTC. In-flight requests drain safely.",
      level: "warning",
      pinned: true,
      enabled: true,
    });
    expect(created.status).toBe(201);
  }

  seededOnce = true;
}

/**
 * Seeds fresh M6-2 admin-operations fixtures for each Dark test run so
 * admin-key-toggle and purge-invalid always have live rows to operate on.
 */
async function seedDarkOpsFixtures(baseURL: string): Promise<{ adminKeyName: string }> {
  const { cookie, csrfToken } = await getAdminSession(baseURL);
  const headers = {
    "Content-Type": "application/json",
    Cookie: cookie,
    "X-CSRF-Token": csrfToken,
  };

  const usersRes = await fetch(`${baseURL}/api/v1/admin/users`, { headers: { Cookie: cookie } });
  expect(usersRes.status).toBe(200);
  const usersData = (await usersRes.json()) as { data?: Array<{ id: string; email: string }> };
  const buyerId = usersData.data?.find((user) => user.email === BUYER_EMAIL)?.id;
  expect(buyerId).toBeTruthy();

  const adminKeyName = `seed-admin-key-${Date.now()}`;
  const keyRes = await fetch(`${baseURL}/api/v1/admin/keys`, {
    method: "POST",
    headers,
    body: JSON.stringify({ user_id: buyerId, name: adminKeyName, allowed_models: ["*"] }),
  });
  expect(keyRes.status).toBe(201);

  const expiredRes = await fetch(`${baseURL}/api/v1/admin/redeem-batches`, {
    method: "POST",
    headers,
    body: JSON.stringify({
      kind: "wallet",
      amount_micro: 1_500_000,
      code_count: 1,
      code_expires_at: new Date(Date.now() - 24 * 60 * 60 * 1000).toISOString(),
    }),
  });
  expect(expiredRes.status).toBe(201);
  return { adminKeyName };
}

async function signInViaUI(page: Page, email: string, password: string) {
  const submit = page.getByTestId("auth-submit");
  if (await submit.isVisible()) {
    await page.locator("#auth-email").fill(email);
    await page.locator("#auth-password").fill(password);
    const login = page.waitForResponse((response) =>
      new URL(response.url()).pathname === "/api/v1/auth/login" && response.request().method() === "POST",
    );
    await submit.click();
    expect((await login).status(), `Sign in as ${email}`).toBe(200);
    await expect(submit).toBeHidden({ timeout: 10_000 });
  }
}

for (const theme of ["light", "dark"]) {
  test(`M9.2 prepared asset receipt UI with a simulated CPU result · ${theme}`, async ({ page, baseURL }) => {
    const errors = attachErrorCollector(page);
    await useAdminSession(page, baseURL!);
    for (const part of ["status", "connections", "workloads"]) {
      await page.route("**/api/v1/admin/compute/" + part, async (route) => {
        const response = await route.fetch();
        const json = await response.json();
        if (part === "status") json.enabled = true;
        if (part === "connections") {
          json.data = [{ id: "offline-connection", driver: "modal", name: "CPU fixture", enabled: true }];
        }
        if (part === "workloads") json.preparation_configured = true;
        await route.fulfill({ response, json });
      });
    }
    await page.route("**/api/v1/admin/compute/workloads/preflight", async (route) => {
      expect(route.request().postDataJSON()).not.toHaveProperty("volume");
      expect(route.request().postDataJSON()).toMatchObject({ snapshot_mode: "gpu", idle_seconds: 180 });
      await route.fulfill({
        json: {
          target: { prepared: { volume: "test-volume", archive: "b".repeat(64), weight_bytes: 6938081905 } },
          blueprint: "a".repeat(64),
          runtime: "c".repeat(64),
          build: "d".repeat(64),
          registered: false,
        },
      });
    });
    await page.goto(`/admin/compute?theme=${theme}`);
    await page.getByText("Workloads", { exact: true }).click();
    await chooseSelectOption(page, page.locator("#wl-account"), /CPU fixture/);
    await chooseSelectOption(page, page.locator("#wl-snapshot"), /GPU Snapshot/);
    await expect(page.getByText(/Verification lasts 15 minutes.*offline-connection/)).toBeVisible();
    await page.getByRole("button", { name: "Check compatibility" }).click();
    await expect(page.getByText(/Verified volume.*test-volume.*6.46 GiB/)).toBeVisible();
    await assertNoHorizontalOverflow(page);
    await page.getByTestId("locale-toggle").click();
    await page.getByText("工作负载", { exact: true }).click();
    await expect(page.getByText(/校验结果有效期 15 分钟/)).toBeVisible();
    await assertNoHorizontalOverflow(page);
    expect(errors).toEqual([]);
  });

  test(`M9.2.5 resumes an unconfirmed trial without dispatch · ${theme}`, async ({ page, baseURL }) => {
    await useAdminSession(page, baseURL!);
    const base = "**/api/v1/admin/compute/";
    for (const part of ["status", "workloads"]) {
      await page.route(base + part, async (route) => {
        const response = await route.fetch();
        const json = await response.json();
        if (part === "status") json.enabled = true;
        if (part === "workloads") json.builds.fixture = { Target: { Mode: "serverless" }, Blueprint: {} };
        await route.fulfill({ response, json });
      });
    }
    await page.route(base + "deployments", (route) => route.fulfill({ json: { data: [{
      id: "offline", slug: "fixture", revision: 1, lifecycle_state: "deployed", health_status: "control_ready",
      artifact_id: "fixture", driver: "modal", app_name: "example",
    }] } }));
    await page.route(base + "jobs?limit=50", (route) => route.fulfill({ json: { data: [{
      id: "job1", deployment_id: "offline", status: "needs_reconcile", action: "health_check",
      idempotency_key: "trial-original",
    }] } }));
    let lookups = 0;
    await page.route(base + "deployments/offline/trial", (route) => {
      expect(route.request().postDataJSON()).toMatchObject({ lookup: true, job_id: "job1" });
      expect(route.request().postDataJSON()).not.toHaveProperty("inputs");
      lookups += 1;
      return route.fulfill({ json: { text: "Recovered trial output" } });
    });
    await page.goto(`/admin/compute?theme=${theme}`);
    await page.getByRole("tab", { name: "Deployments", exact: true }).click();
    await page.getByRole("button", { name: "Trial", exact: true }).first().click();
    await expect(page.locator("#trial-body")).toBeDisabled();
    await page.getByRole("button", { name: "Check trial" }).click();
    await expect(page.getByText("Recovered trial output")).toBeVisible();
    expect(lookups).toBe(1);
  });

  test(`M9.2 disabled compute and workflow editor stay usable offline · ${theme}`, async ({ page, baseURL }) => {
    const errors = attachErrorCollector(page);
    await useAdminSession(page, baseURL!);
    await page.goto(`/admin/compute?theme=${theme}`);
    await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
    await expect(page.getByText("Compute Disabled", { exact: true })).toBeVisible();
    await page.getByText("Workloads", { exact: true }).click();
    await expect(page.locator("#wl-output")).toHaveValue("7");
    await expect(page.locator("#wl-graph")).toHaveValue(/KSampler/);
    await page.getByText("Copy resize workflow", { exact: true }).click();
    await expect(page.locator("#wl-graph")).toHaveValue(/ImageScale/);
    await expect(page.getByRole("button", { name: "Check compatibility" })).toBeDisabled();
    await assertNoHorizontalOverflow(page);
    await page.getByText("Jobs & Artifacts", { exact: true }).click();
    await expect(page.getByText("ACE-Step 1.5 Text-to-Music", { exact: true })).toBeVisible();
    await assertNoHorizontalOverflow(page);
    await page.getByTestId("locale-toggle").click();
    await expect(page.locator("html")).toHaveAttribute("lang", "zh-CN");
    await expect(page.getByText("算力已禁用", { exact: true })).toBeVisible();
    await page.getByText("工作负载", { exact: true }).click();
    await expect(page.getByText("复制 SDXL Turbo", { exact: true })).toBeVisible();
    await assertNoHorizontalOverflow(page);
    await page.getByRole("tab", { name: "平台连接", exact: true }).click();
    await page.getByText("模型部署", { exact: true }).click();
    await page.reload();
    await page.getByText("任务与制品", { exact: true }).click();
    await expect(page.getByText("ACE-Step 1.5 Text-to-Music", { exact: true })).toBeVisible();
    await assertNoHorizontalOverflow(page);
    expect(errors).toEqual([]);
  });
}

test.describe("RelayMux M2 live three-viewport light/dark E2E checks", () => {
  test("backend /health and multi-host SSR white-label brand injection", async ({ baseURL }) => {
    await seedLiveBackend(baseURL!);

    const healthRes = await fetch(`${baseURL}/health`);
    expect(healthRes.status).toBe(200);
    const health = (await healthRes.json()) as { status: string; database: string };
    expect(health.status).toBe("ok");
    expect(health.database).toBe("sqlite");

    for (const hostHeader of [new URL(baseURL!).host, "fallback.example.test"]) {
      const fallback = await rawHttpGet(`${baseURL}/docs`, hostHeader);
      expect(fallback.status).toBe(200);
      expect(fallback.body).not.toContain('<style id="brand-tokens">');
      expect(fallback.body).toContain(`"accentDark":"${DARK_PRIMARY.toUpperCase()}"`);
      expect(fallback.body).toContain(`"accentLight":"${LIGHT_PRIMARY.toUpperCase()}"`);
    }

    const branded = await rawHttpGet(`${baseURL}/docs`, "kestrel.example.test");
    expect(branded.status).toBe(200);
    expect(branded.body).toContain("<title>Kestrel AI — Enterprise Inference Cloud</title>");
    expect(branded.body).toContain('"hideAttribution":true');
    const tokens = branded.body.match(/<style id="brand-tokens">([\s\S]*?)<\/style>/i)?.[1];
    expect(tokens).toBeDefined();
    expect(tokens).toContain('html[data-theme="dark"]{--primary:#3B82A6;--primary-fg:#03080A;}');
    expect(tokens).toContain('html[data-theme="light"]{--primary:#1F5A7A;--primary-fg:#FCFCFE;}');
    expect(branded.body.indexOf('<style id="brand-tokens">')).toBeLessThan(branded.body.indexOf("</head>"));

    // M3 Live catalog-derived AI discovery (/llms.txt, /openapi.json, read-only /mcp) + White-Label Firewall.
    const llmsRes = await fetch(`${baseURL}/llms.txt`);
    expect(llmsRes.status).toBe(200);
    const llmsBody = await llmsRes.text();
    expect(llmsBody).toContain("claude-sonnet-4-6");
    expect(llmsBody).toContain("kling-v2-master");
    expect(llmsBody.toLowerCase()).not.toContain("upstream");
    expect(llmsBody.toLowerCase()).not.toContain("provider");

    const openapiRes = await fetch(`${baseURL}/openapi.json`);
    expect(openapiRes.status).toBe(200);
    const openapiText = await openapiRes.text();
    expect(openapiText).toContain("/v1/videos");
    expect(openapiText).toContain("/v1/media/{id}");
    expect(openapiText).toContain("kling-v2-master");

    const mcpRes = await fetch(`${baseURL}/mcp`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        jsonrpc: "2.0",
        id: 1,
        method: "tools/call",
        params: { name: "list_models", arguments: { modality: "video" } },
      }),
    });
    expect(mcpRes.status).toBe(200);
    const mcpText = await mcpRes.text();
    expect(mcpText).toContain("kling-v2-master");
    expect(mcpText).not.toContain("CPA-Claude-Pool");
  });

  test("first visit uses Dark on every surface and switching to Light persists", async ({ page }) => {
    const errors = attachErrorCollector(page);
    for (const path of ["/", "/docs", "/portal", "/admin"]) {
      await page.goto(path);
      await expect(page.getByTestId("theme-toggle")).toBeVisible();
      expect(await page.evaluate(() => localStorage.getItem("relaymux-theme"))).toBeNull();
      await expectTheme(page, "dark");
      await assertNoHorizontalOverflow(page);
    }

    await page.getByTestId("theme-toggle").click();
    await expectTheme(page, "light");
    expect(await page.evaluate(() => localStorage.getItem("relaymux-theme"))).toBe("light");
    await page.reload();
    await expectTheme(page, "light");
    await page.goto("/docs");
    await expectTheme(page, "light");
    await page.goto("/docs?theme=dark");
    await expectTheme(page, "dark");
    expect(await page.evaluate(() => localStorage.getItem("relaymux-theme"))).toBe("light");
    await assertNoHorizontalOverflow(page);
    expect(errors).toEqual([]);
  });

  test("named-host theme and accent apply before application scripts load", async ({ page }) => {
    await page.route("**/assets/*.js", (route) => route.abort());
    await page.route("**/docs*", async (route) => {
      if (!route.request().isNavigationRequest()) return route.continue();
      const result = await rawHttpGet(route.request().url(), "kestrel.example.test");
      await route.fulfill({ status: result.status, contentType: "text/html; charset=utf-8", body: result.body });
    });
    for (const [search, theme, primary, foreground] of [
      ["", "light", "#1f5a7a", "#fcfcfe"],
      ["?theme=dark", "dark", "#3b82a6", "#03080a"],
    ]) {
      await page.goto(`/docs${search}`);
      await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
      const colors = await page.locator("html").evaluate((el) =>
        ["--primary", "--primary-fg"].map((name) => getComputedStyle(el).getPropertyValue(name).trim().toLowerCase()),
      );
      expect(colors).toEqual([primary, foreground]);
      await expect(page.getByTestId("theme-toggle")).toHaveCount(0);
    }
  });

  test("Light mode live surface verification (/models, /docs, /portal, /admin)", async ({ page, context, browserName, baseURL }) => {
    test.setTimeout(180_000);
    await seedLiveBackend(baseURL!);
    await grantClipboardAccess(context, browserName, baseURL!);
    const errors = attachErrorCollector(page);

    // 1. Live model catalog.
    await page.goto("/models?theme=light", { waitUntil: "networkidle" });
    await expectTheme(page, "light");
    await expect(page.locator("style#brand-tokens")).toHaveCount(0);
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Models");
    await expect(page.getByTestId("agpl-attribution")).toBeVisible();

    const catalog = page.locator("#catalog-table");
    const modeTabs = catalog.getByRole("tablist", { name: "Filter by modality" });
    await expect(modeTabs.getByRole("tab", { name: "All 2", exact: true })).toHaveAttribute("aria-selected", "true");
    await expect(catalog.getByTestId("docs-view-cards")).toHaveAttribute("aria-pressed", "true");
    const cards = catalog.getByTestId("docs-model-cards");
    await expect(cards.getByRole("article")).toHaveCount(2);
    await expect(cards.getByTestId("docs-model-card-kling-v2-master")).toContainText("T → Vid");
    await modeTabs.getByRole("tab", { name: "Video 1", exact: true }).click();
    await expect(cards.getByRole("article")).toHaveCount(1);
    await expect(cards.getByRole("article").first()).toContainText("kling-v2-master");
    await modeTabs.getByRole("tab", { name: "All 2", exact: true }).click();

    await exerciseCatalogFilters(page, catalog, "docs-view-filters");
    await page.keyboard.press("Control+k");
    const commandInput = page.getByTestId("command-palette-input");
    await expect(commandInput).toBeFocused();
    await commandInput.fill("kling-v2-master");
    await commandInput.press("Enter");
    const modelDialog = page.getByRole("dialog", { name: "kling-v2-master", exact: true });
    await expect(modelDialog).toBeVisible();
    await expect(modelDialog.getByRole("tab", { name: "cURL" })).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(modelDialog).toBeHidden();

    await catalog.getByTestId("docs-view-table").click();
    await expect(page).toHaveURL(/[?&]view=table(?:&|$)/);
    await page.reload({ waitUntil: "networkidle" });
    await expect(catalog.locator("tbody tr")).toHaveCount(2);
    const rootFontSize = await page.evaluate(() => getComputedStyle(document.documentElement).fontSize);
    expect(rootFontSize).toBe("16px");
    const bodyFontSize = await page.evaluate(() => getComputedStyle(document.body).fontSize);
    expect(bodyFontSize).toBe("14px");
    await expect(page.getByTestId("theme-toggle")).toBeVisible();
    await expect(catalog.locator("thead th").first()).toBeVisible();
    await expect(catalog.locator("tbody td").first()).toBeVisible();

    // M6-1: Real Docs DataTable column visibility, sort, reset filters, and page-size controls.
    const columnsToggle = catalog.getByTestId("table-columns-toggle");
    await expect(columnsToggle).toBeVisible();
    const columnsMenu = page.getByTestId("table-columns-menu");
    const openColumns = async () => {
      await columnsToggle.press("ArrowDown", { timeout: 5_000 });
      await expect(columnsMenu).toBeVisible();
    };
    const closeColumns = async () => {
      await page.keyboard.press("Escape");
      await expect(columnsMenu).toBeHidden();
      await expect(columnsToggle).toBeFocused();
    };
    const toggleColumn = async (name: string | RegExp) => {
      await openColumns();
      const control = columnsMenu.getByRole("checkbox", { name, exact: typeof name === "string" });
      await control.click({ timeout: 5_000 });
      // Reopen for each column so the next click uses the updated toolbar position.
      if (await columnsMenu.isVisible()) await closeColumns();
    };
    await openColumns();
    const capItem = columnsMenu.getByRole("checkbox", { name: "Capabilities", exact: true });
    await expect(capItem).toBeChecked();
    await closeColumns();
    await toggleColumn("Capabilities");
    await openColumns();
    await expect(capItem).not.toBeChecked();
    await closeColumns();
    await expect(catalog.locator("thead th", { hasText: "Capabilities" })).toHaveCount(0);
    await toggleColumn("Capabilities");
    await openColumns();
    await expect(capItem).toBeChecked();
    await closeColumns();
    await expect(catalog.locator("thead th", { hasText: "Capabilities" })).toBeVisible();
    for (const name of ["Endpoint", "Modality", "Capabilities", "Latency"]) {
      await toggleColumn(name);
    }
    await toggleColumn(/Price/);
    await openColumns();
    const modelIdItem = columnsMenu.getByRole("checkbox", { name: "Model ID", exact: true });
    await expect(modelIdItem).toBeDisabled();
    await closeColumns();
    for (const name of ["Endpoint", "Modality", "Capabilities", "Latency"]) {
      await toggleColumn(name);
    }
    await toggleColumn(/Price/);
    await openColumns();
    await expect(modelIdItem).toBeEnabled();
    await closeColumns();
    await openColumns();
    const heading = page.getByRole("main").getByRole("heading", {
      name: /^(Models|模型)$/,
    });
    await heading.click();
    await expect(columnsMenu).toBeHidden();

    const filterInput = catalog.getByPlaceholder("Filter models...");
    await filterInput.fill("kling");
    await expect(catalog.locator("tbody tr")).toHaveCount(1);
    await expect(catalog.locator("tbody tr").first()).toContainText("kling-v2-master");
    const resetFilters = catalog.getByTestId("table-reset-filters");
    await expect(resetFilters).toBeEnabled();
    await resetFilters.click();
    await expect(filterInput).toHaveValue("");
    await expect(catalog.locator("tbody tr")).toHaveCount(2);

    const modelIdHeader = catalog.locator("thead th").filter({ hasText: "Model ID" });
    const modelIdSort = modelIdHeader.getByRole("button");
    await expect(modelIdHeader).toHaveAttribute("aria-sort", "none");
    await modelIdSort.click();
    await expect(modelIdHeader).toHaveAttribute("aria-sort", "ascending");
    await modelIdSort.click();
    await expect(modelIdHeader).toHaveAttribute("aria-sort", "descending");
    await expect(catalog.locator("tbody tr").first()).toContainText("kling-v2-master");
    await modelIdSort.click();
    await expect(modelIdHeader).toHaveAttribute("aria-sort", "none");

    const pageSizeSelect = catalog.getByTestId("table-page-size");
    await expect(pageSizeSelect).toHaveAttribute("role", "combobox");
    await expect(pageSizeSelect).toContainText("20");
    await chooseSelectOption(page, pageSizeSelect, "50");
    await expect(pageSizeSelect).toContainText("50");
    await expect(catalog.locator("tbody tr")).toHaveCount(2);
    await expect(catalog.getByRole("button", { name: "Previous page" })).toBeDisabled();
    await expect(catalog.getByRole("button", { name: "Next page" })).toBeDisabled();
    await chooseSelectOption(page, pageSizeSelect, "20");
    await expect(pageSizeSelect).toContainText("20");

    // M6-1: Locale toggles <html lang>, persists in localStorage across reload, and toggles back.
    await expect(page.locator("html")).toHaveAttribute("lang", "en");
    await expect(heading).toHaveText("Models");
    const enLetterSpacing = await heading.evaluate((el) => getComputedStyle(el).letterSpacing);
    expect(parseFloat(enLetterSpacing)).toBeLessThan(0);
    await page.getByTestId("locale-toggle").click();
    await expect(page.locator("html")).toHaveAttribute("lang", "zh-CN");
    const cjkFontStack = await page.evaluate(() => getComputedStyle(document.body).fontFamily);
    expect(cjkFontStack).toContain("PingFang SC");
    expect(cjkFontStack.toLowerCase()).toContain("noto sans");
    const zhLetterSpacing = await heading.evaluate((el) => getComputedStyle(el).letterSpacing);
    expect(zhLetterSpacing === "normal" || parseFloat(zhLetterSpacing) === 0).toBe(true);
    await expect(heading).toHaveText("模型");
    await expect
      .poll(() => page.evaluate(() => window.localStorage.getItem("relaymux_locale")))
      .toBe("zh-CN");
    await page.reload({ waitUntil: "networkidle" });
    await expect(page.locator("html")).toHaveAttribute("lang", "zh-CN");
    await expect
      .poll(() => page.evaluate(() => window.localStorage.getItem("relaymux_locale")))
      .toBe("zh-CN");
    await page.getByTestId("locale-toggle").click();
    await expect(page.locator("html")).toHaveAttribute("lang", "en");
    await expect
      .poll(() => page.evaluate(() => window.localStorage.getItem("relaymux_locale")))
      .toBe("en");
    await expect(heading).toHaveText("Models");

    await page.goto("/?theme=light");
    await expect(page.getByTestId("storefront-hero").getByRole("link", { name: "Get API Key", exact: true }))
      .toHaveCSS("background-color", "rgb(118, 36, 244)");

    // M5-3: Multi-protocol Quickstart & MCP discovery.
    await page.goto("/docs/quickstart?theme=light", { waitUntil: "networkidle" });
    await expect(page.getByTestId("docs-mcp-discovery")).toBeVisible();
    await expect(page.getByText("POST /mcp").first()).toBeVisible();
    await expect(page.getByRole("tab", { name: "OpenAI Chat" })).toBeVisible();
    await page.getByRole("tab", { name: "Anthropic Messages" }).click();
    await expect(page.locator("#request-inspector")).toContainText("/messages");
    await expect(page.locator("#request-inspector")).toContainText("x-api-key");
    await page.getByRole("tab", { name: "Google Gemini" }).click();
    await expect(page.locator("#request-inspector")).toContainText("v1beta/models");
    await expect(page.locator("#request-inspector")).toContainText("x-goog-api-key");
    await assertNoHorizontalOverflow(page);

    // M5-3: Public model status, announcements, and the published plans API.
    await assertPublicStatusPage(page, "light");
    const publishedPlans = await page.request.get("/api/v1/public/plans");
    expect(publishedPlans.ok()).toBe(true);
    expect(await publishedPlans.json()).toMatchObject({
      plans_enabled: true,
      data: expect.arrayContaining([expect.objectContaining({ name: "Pro Monthly" })]),
    });

    // 2. Live Customer Portal login, 2-group navigation, modules & voucher redeem.
    await page.goto("/portal?theme=light", { waitUntil: "networkidle" });
    const portalModelShareResponsePromise = page.waitForResponse(
      (res) => {
        const url = new URL(res.url());
        return (
          res.request().method() === "GET" &&
          url.pathname === "/api/v1/portal/analytics/models"
        );
      },
      { timeout: 15_000 },
    );
    await signInViaUI(page, BUYER_EMAIL, BUYER_PASS);
    await expect(page.getByTestId("portal-wallet-balance")).toBeVisible();
    await expect(page.getByTestId("portal-announcements")).toContainText(ANNOUNCEMENT_TITLE);
    await expect(page.locator("main").getByText("Pro Monthly").first()).toBeVisible();
    await assertNoHorizontalOverflow(page);

    // M6-2: Portal model shares panel renders from owner-scoped analytics.
    const portalModelShareResponse = await portalModelShareResponsePromise;
    expect(portalModelShareResponse.status()).toBe(200);
    await expect(page.getByTestId("portal-model-shares")).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId("portal-model-shares").getByRole("alert")).toHaveCount(0);

    // M6-1: Portal InteractiveTrendChart legend toggles, mode switch, tooltip, and reduced motion.
    const spendChart = page.getByTestId("portal-spend-chart");
    await expect(spendChart).toBeVisible();
    const spendCanvas = spendChart.locator("canvas").first();
    await expect(spendCanvas).toBeVisible();
    const spendCanvasBox = await spendCanvas.boundingBox();
    expect(spendCanvasBox).not.toBeNull();
    expect(spendCanvasBox!.width).toBeGreaterThan(0);
    expect(spendCanvasBox!.height).toBeGreaterThan(0);
    const llmLegend = spendChart.getByRole("button", { name: "LLM Spend", exact: true });
    const multimodalLegend = spendChart.getByRole("button", { name: "Multimodal Spend", exact: true });
    await expect(llmLegend).toHaveAttribute("aria-pressed", "true");
    await expect(multimodalLegend).toHaveAttribute("aria-pressed", "true");
    await multimodalLegend.click();
    await expect(multimodalLegend).toHaveAttribute("aria-pressed", "false");
    await multimodalLegend.click();
    await expect(multimodalLegend).toHaveAttribute("aria-pressed", "true");
    const lineMode = spendChart.getByRole("button", { name: "Line", exact: true });
    const barMode = spendChart.getByRole("button", { name: "Bar", exact: true });
    const stackedMode = spendChart.getByRole("button", { name: "Stacked", exact: true });
    await expect(stackedMode).toHaveAttribute("aria-pressed", "true");
    await lineMode.click();
    await expect(lineMode).toHaveAttribute("aria-pressed", "true");
    await barMode.click();
    await expect(barMode).toHaveAttribute("aria-pressed", "true");
    await stackedMode.click();
    await expect(stackedMode).toHaveAttribute("aria-pressed", "true");
    const chartGroup = spendChart.getByRole("group", { name: "Interactive trend chart" });
    await chartGroup.focus();
    const tooltip = spendChart.getByRole("status");
    await expect(tooltip).toBeVisible();
    await expect(tooltip).toContainText("LLM Spend");
    await expect(tooltip).toContainText("Multimodal Spend");
    await chartGroup.press("Escape");
    await expect(tooltip).toBeHidden();

    const desktopSidebar = page.getByTestId("desktop-sidebar");
    const viewEnter = page.locator("main .rm-view-enter, main .rm-shell-view").first();
    const normalViewAnimation = await viewEnter.evaluate((el) => getComputedStyle(el).animationDuration);
    expect(parseFloat(normalViewAnimation)).toBeGreaterThan(0.05);
    await page.emulateMedia({ reducedMotion: "reduce" });
    const reducedViewAnimation = await viewEnter.evaluate((el) => getComputedStyle(el).animationDuration);
    expect(parseFloat(reducedViewAnimation)).toBeLessThan(0.001);
    if (await desktopSidebar.isVisible()) {
      const reducedSidebarTransition = await desktopSidebar.evaluate(
        (el) => getComputedStyle(el).transitionDuration,
      );
      expect(parseFloat(reducedSidebarTransition)).toBeLessThan(0.001);
    }
    await page.emulateMedia({ reducedMotion: "no-preference" });

    // Desktop sidebar collapses to a narrow rail and persists across reload.
    if (await desktopSidebar.isVisible()) {
      const collapseToggle = page.getByTestId("sidebar-collapse-toggle");
      await expect(collapseToggle).toBeVisible();
      const expandedWidth = await desktopSidebar.evaluate((el) =>
        Math.round(el.getBoundingClientRect().width),
      );
      expect(expandedWidth).toBeGreaterThan(120);
      await expect(collapseToggle).toHaveAttribute("aria-pressed", "false");
      await collapseToggle.click();
      await expect(collapseToggle).toHaveAttribute("aria-pressed", "true");
      await expect(desktopSidebar).toHaveAttribute("data-collapsed", "true");
      await expect
        .poll(() => desktopSidebar.evaluate((el) => Math.round(el.getBoundingClientRect().width)))
        .toBeLessThan(expandedWidth);
      await expect
        .poll(() => page.evaluate(() => window.localStorage.getItem("relaymux_sidebar_collapsed")))
        .toBe("1");
      await expect(page.getByTestId("shell-attribution")).toBeVisible();
      await expect(page.getByTestId("shell-attribution")).toContainText("Powered by RelayMux");
      const accountToggle = page.getByTestId("account-menu-toggle");
      await expect(accountToggle).toBeVisible();
      await accountToggle.click();
      const accountMenu = page.getByTestId("account-menu");
      await expect(accountMenu).toBeVisible();
      await expect(accountMenu).toContainText(BUYER_EMAIL);
      await expect(accountMenu.getByRole("button", { name: "Sign out" })).toBeVisible();
      await page.keyboard.press("Escape");
      await expect(accountMenu).toBeHidden();
      await expect(accountToggle).toBeFocused();
      await page.setViewportSize({ width: 1440, height: 420 });
      const compactAccountBox = await page.getByTestId("account-menu-toggle").boundingBox();
      expect(compactAccountBox!.y + compactAccountBox!.height).toBeLessThanOrEqual(420);
      await page.setViewportSize({ width: 1440, height: 900 });
      await page.reload({ waitUntil: "networkidle" });
      await expect(page.getByTestId("desktop-sidebar")).toBeVisible();
      await expect(page.getByTestId("sidebar-collapse-toggle")).toHaveAttribute("aria-pressed", "true");
      await expect(desktopSidebar).toHaveAttribute("data-collapsed", "true");
      await expect
        .poll(() =>
          page.getByTestId("desktop-sidebar").evaluate((el) => Math.round(el.getBoundingClientRect().width)),
        )
        .toBeLessThan(expandedWidth);
      await expect
        .poll(() => page.evaluate(() => window.localStorage.getItem("relaymux_sidebar_collapsed")))
        .toBe("1");
      await page.getByTestId("sidebar-collapse-toggle").click();
      await expect(page.getByTestId("sidebar-collapse-toggle")).toHaveAttribute("aria-pressed", "false");
      await expect(desktopSidebar).toHaveAttribute("data-collapsed", "false");
      await expect
        .poll(() =>
          page.getByTestId("desktop-sidebar").evaluate((el) => Math.round(el.getBoundingClientRect().width)),
        )
        .toBeGreaterThanOrEqual(expandedWidth);
      await expect
        .poll(() => page.evaluate(() => window.localStorage.getItem("relaymux_sidebar_collapsed")))
        .toBe("0");
      await expect(page.getByTestId("portal-wallet-balance")).toBeVisible();
    }

    const mobileTrigger = page.getByTestId("mobile-menu-trigger");
    if (await mobileTrigger.isVisible()) {
      await mobileTrigger.click();
    }
    const healthRow = page.locator('[data-testid="shell-health-status"]:visible');
    await expect(healthRow).toBeVisible();
    await expect(healthRow).toContainText("System Operational");
    await page.getByRole("menuitem", { name: "API Keys", exact: true }).click();
    if (await mobileTrigger.isVisible()) {
      await expect(page.getByRole("dialog")).toBeHidden();
    }
    const openCreateKey = page.getByTestId("portal-open-create-key");
    await expect(openCreateKey).toBeVisible({ timeout: 15_000 });
    await openCreateKey.click();
    await expect(page.getByRole("dialog")).toBeVisible({ timeout: 10_000 });
    await expect(page.locator("#portal-key-name")).toBeVisible();
    await page.locator("#portal-key-name").fill("e2e-live-key");
    await page.getByTestId("portal-create-key-btn").click();
    const mintedDialog = page.getByRole("dialog");
    await expect(mintedDialog).toBeVisible({ timeout: 10_000 });
    await expect(page.getByTestId("minted-key-secret")).toBeVisible();
    const mintedValue = page.getByTestId("portal-minted-key-value");
    await expect(mintedValue).toBeVisible();
    const mintedSecret = await readMintedKeyValue(page);
    expect(mintedSecret.length).toBeGreaterThan(12);
    expect(mintedSecret.startsWith("sk-rm-")).toBe(true);
    // The one-time key dialog is modal: underlying page controls stay inert until Done.
    await expect(page.getByRole("button", { name: "Create Key", exact: true })).toHaveCount(0);
    await assertNoHorizontalOverflow(page);

    // M6 follow-up: copy reports success and writes to the real clipboard only after it resolves.
    const copyMintedButton = page.getByTestId("portal-copy-key");
    await expect(copyMintedButton).toContainText("Copy API key");
    await expect(mintedDialog.getByRole("status")).not.toContainText(/copied/i);
    await copyMintedButton.click();
    await expect(copyMintedButton).toContainText("Copied");
    await expect(mintedDialog.getByRole("status")).toContainText("API key copied to clipboard.");
    await expect.poll(async () => (await readClipboardText(page)) === mintedSecret).toBe(true);
    // Never print the secret; only assert clipboard/value equivalence in memory.
    await page.getByTestId("portal-minted-key-done").click();
    await expect(mintedDialog).toBeHidden({ timeout: 10_000 });
    await expect(page.getByTestId("portal-minted-key-value")).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Create Key", exact: true })).toBeVisible();
    await assertNoHorizontalOverflow(page);

    // M5-1: edit minted key via PUT /portal/keys/{id}.
    await page.getByTestId("portal-edit-key-btn").first().click();
    await page.locator("#portal-edit-key-name").fill("e2e-renamed-key");
    await page.getByTestId("portal-save-key-btn").click();
    await expect(page.getByText("e2e-renamed-key").first()).toBeVisible();

    // M6-2: pause freshly minted key, edit while paused, then resume.
    const activeKeyRow = page.locator("tbody tr").filter({ hasText: "e2e-renamed-key" }).first();
    await expect(activeKeyRow).toBeVisible({ timeout: 10_000 });
    await activeKeyRow.getByTestId("portal-key-toggle").click();
    await expect(activeKeyRow).toContainText(/disabled/i, { timeout: 10_000 });
    await activeKeyRow.getByTestId("portal-edit-key-btn").click();
    const pausedKeyName = `e2e-paused-key-${Date.now()}`;
    await page.locator("#portal-edit-key-name").fill(pausedKeyName);
    await page.getByTestId("portal-save-key-btn").click();
    const pausedKeyRow = page.locator("tbody tr").filter({ hasText: pausedKeyName }).first();
    await expect(pausedKeyRow).toBeVisible({ timeout: 10_000 });
    await expect(pausedKeyRow).toContainText(/disabled/i);
    await pausedKeyRow.getByTestId("portal-key-toggle").click();
    await expect(pausedKeyRow).toContainText(/active/i, { timeout: 10_000 });

    async function openPortalSection(label: string) {
      if (await mobileTrigger.isVisible()) {
        await mobileTrigger.click();
      }
      await page.getByRole("menuitem", { name: label, exact: true }).click();
      if (await mobileTrigger.isVisible()) {
        await expect(page.getByRole("dialog")).toBeHidden();
      }
      await assertNoHorizontalOverflow(page);
    }

    // M5-3: Models & Pricing with tier visibility badges.
    await openPortalSection("Models & Pricing");
    await expect(page.getByTestId("portal-models-section")).toBeVisible();
    await expect(page.getByTestId("portal-models-section")).toContainText("Access Tier");
    const market = page.getByTestId("portal-models-section");
    await expect(market.getByText("Available").first()).toBeVisible();
    await expect(market.getByRole("tab", { name: "All 2", exact: true })).toHaveAttribute("aria-selected", "true");
    await market.getByRole("tab", { name: "Video 1", exact: true }).click();
    await expect(market.getByRole("article")).toHaveCount(1);
    await expect(market.getByRole("article")).toContainText("T → Vid");
    await exerciseCatalogFilters(page, market, "portal-market-filters");
    await market.getByRole("tab", { name: "All 2", exact: true }).click();
    await market.getByTestId("portal-market-table").click();
    await expect(market.getByRole("row").filter({ hasText: "kling-v2-master" })).toBeVisible();
    await market.getByTestId("portal-market-cards").click();
    await expect(market.getByRole("article")).toHaveCount(2);
    await assertNoHorizontalOverflow(page);

    // M5-1/M5-3: Cmd+K navigates to Usage Logs and survives reload.
    await page.getByTestId("command-palette-trigger").click();
    await expect(page.getByTestId("command-palette")).toBeVisible();
    await page.getByTestId("command-palette-input").fill("usage");
    await page.getByTestId("command-palette-input").press("Enter");
    await expect(page.getByTestId("command-palette")).toBeHidden();
    await expect(page).toHaveURL(/\/portal\/usage(?:\?|$)/);
    await expect(page.locator("main").getByText("Usage Logs").first()).toBeVisible();
    await expect(page.getByTestId("portal-usage-section")).toBeVisible();
    await expect(page.getByTestId("portal-usage-section").getByText("Requests").first()).toBeVisible();
    await expect(page.getByTestId("portal-usage-section").getByText("Input / Output Tokens").first()).toBeVisible();
    await page.reload({ waitUntil: "networkidle" });
    await expect(page).toHaveURL(/\/portal\/usage(?:\?|$)/);
    await expect(page.locator("main").getByText("Usage Logs").first()).toBeVisible();
    await expect(page.getByTestId("portal-usage-section")).toBeVisible();
    await assertNoHorizontalOverflow(page);

    // M5: Custom date-range filter on Portal Usage Logs (from/to without days).
    const today = new Date().toISOString().slice(0, 10);
    const portalUsageCalendarToggle = page.getByTestId("portal-usage-calendar-toggle");
    await expect(portalUsageCalendarToggle).toBeVisible();
    await portalUsageCalendarToggle.click();
    await expect(page.getByTestId("portal-usage-date-from")).toBeVisible();
    await expect(page.getByTestId("portal-usage-date-to")).toBeVisible();
    await page.getByTestId("portal-usage-date-from").fill(today);
    const portalDateResponse = page.waitForResponse((res) => {
      const url = new URL(res.url());
      return url.pathname === "/api/v1/portal/usage" && url.searchParams.get("from") === today && url.searchParams.get("to") === today;
    });
    await page.getByTestId("portal-usage-date-to").fill(today);
    await portalDateResponse;
    await expect(page.getByTestId("portal-usage-section").getByRole("alert")).toBeHidden();
    await assertNoHorizontalOverflow(page);
    await page.getByTestId("portal-usage-section").getByRole("button", { name: "Clear date range", exact: true }).click();
    await expect(page.getByTestId("portal-usage-date-from")).toHaveValue("");

    // M5-3: Async Tasks & Media gallery, memory-only Playground, Account & Security.
    await openPortalSection("Async Tasks & Media");
    await expect(page.getByTestId("portal-tasks-section")).toBeVisible();
    await assertNoHorizontalOverflow(page);

    // M6-2: Portal task list task_id + from/to query filters.
    await fillAndWaitForQuery(
      page,
      "portal-task-id",
      "/api/v1/portal/tasks",
      "tsk_m6_e2e_missing",
      { task_id: "tsk_m6_e2e_missing" },
    );
    const portalTaskDay = new Date().toISOString().slice(0, 10);
    await fillAndWaitForQuery(
      page,
      "portal-task-from",
      "/api/v1/portal/tasks",
      portalTaskDay,
      { from: portalTaskDay },
    );
    await fillAndWaitForQuery(
      page,
      "portal-task-to",
      "/api/v1/portal/tasks",
      portalTaskDay,
      { from: portalTaskDay, to: portalTaskDay },
    );
    await expect(page.getByTestId("portal-tasks-section").getByRole("alert")).toBeHidden();
    await assertNoHorizontalOverflow(page);

    await openPortalSection("Playground");
    await expect(page.getByTestId("portal-playground")).toBeVisible();
    await expect(page.getByTestId("playground-memory-note")).toContainText("Memory-only key");
    const probeKey = "sk-rm-e2e-memory-only";
    await page.getByTestId("playground-api-key").fill(probeKey);
    const storedState = await page.evaluate(
      () => JSON.stringify(window.localStorage) + JSON.stringify(window.sessionStorage),
    );
    expect(storedState).not.toContain(probeKey);
    await assertNoHorizontalOverflow(page);

    await openPortalSection("Account & Security");
    await expect(page.getByTestId("portal-account-section")).toBeVisible();
    await expect(page.getByTestId("portal-account-section")).toContainText(BUYER_EMAIL);
    await assertNoHorizontalOverflow(page);

    await openPortalSection("Billing & Subscriptions");
    await expect(page.locator("main").getByText("Subscription History").first()).toBeVisible();
    await assertPortalPlanCardLayout(page);
    if (seededRedeemCode) {
      await page.locator("#portal-redeem-input").fill(seededRedeemCode);
      await page.getByTestId("portal-redeem-btn").click();
      await expect(page.getByTestId("portal-billing-status")).toBeVisible();
      seededRedeemCode = "";
    }
    await assertNoHorizontalOverflow(page);

    expect(errors).toEqual([]);
  });

  test("Dark mode live verification & white-label isolation (/portal, /admin)", async ({
    page,
    baseURL,
  }) => {
    test.setTimeout(180_000);
    await seedLiveBackend(baseURL!);
    const { adminKeyName } = await seedDarkOpsFixtures(baseURL!);
    const errors = attachErrorCollector(page);

    await assertPublicStatusPage(page, "dark");

    // 1. Portal in Dark mode: zero supplier/procurement leakage in rendered DOM.
    await page.goto("/portal?theme=dark", { waitUntil: "networkidle" });
    await expectTheme(page, "dark");
    await expect(page.locator("style#brand-tokens")).toHaveCount(0);
    await signInViaUI(page, BUYER_EMAIL, BUYER_PASS);
    await expect(page.locator("main").getByText("Pro Monthly").first()).toBeVisible();
    await expect(page.getByTestId("portal-announcements")).toContainText(ANNOUNCEMENT_TITLE);
    await expect(page.getByRole("button", { name: "Create Key", exact: true }).first())
      .toHaveCSS("background-color", "rgb(200, 255, 0)");
    await assertNoHorizontalOverflow(page);

    const portalText = await page.locator("body").innerText();
    for (const leaked of ["CPA-Claude-Pool", "CN-Relay-Alpha", "Upstream Cost", "Margin Guard"]) {
      expect(portalText).not.toContain(leaked);
    }

    // Theme toggle switches Dark -> Light immediately.
    await page.getByTestId("theme-toggle").click();
    await expectTheme(page, "light");

    // Sign out customer before signing into Admin.
    expect((await page.request.post("/api/v1/auth/logout")).status()).toBe(200);

    // 2. Admin in Dark mode: Dashboard landing, 5-group nav, all 11 sections, plugin test & zero overflow.
    await page.goto("/admin?theme=dark", { waitUntil: "networkidle" });
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
    await signInViaUI(page, ADMIN_EMAIL, ADMIN_PASS);
    await expect(page.getByTestId("admin-dashboard")).toBeVisible();
    await assertNoHorizontalOverflow(page);

    const mobileTrigger = page.getByTestId("mobile-menu-trigger");
    // Live /health indicator renders alongside the admin sidebar footer (or inside mobile drawer).
    if (await mobileTrigger.isVisible()) {
      await mobileTrigger.click();
    }
    const healthRow = page.locator('[data-testid="shell-health-status"]:visible');
    await expect(healthRow).toBeVisible();
    await expect(healthRow).toContainText("System Operational");
    if (await mobileTrigger.isVisible()) {
      await page.getByRole("button", { name: "Close menu" }).click();
    }

    // Cmd+K opens command palette and navigates to /admin/providers.
    await page.getByTestId("command-palette-trigger").click();
    await expect(page.getByTestId("command-palette")).toBeVisible();
    await page.getByTestId("command-palette-input").fill("providers");
    await page.getByTestId("command-palette-input").press("Enter");
    await expect(page.getByTestId("command-palette")).toBeHidden();
    await expect(page).toHaveURL(/\/admin\/providers(?:\?|$)/);
    await expect(page.getByText("Isolated Egress Proxy Pool")).toBeVisible();

    async function openAdminSection(label: string) {
      if (await mobileTrigger.isVisible()) {
        await mobileTrigger.click();
      }
      await page.getByRole("menuitem", { name: label, exact: true }).click();
      if (await mobileTrigger.isVisible()) {
        await expect(page.getByRole("dialog")).toBeHidden();
      }
      await assertNoHorizontalOverflow(page);
    }

    // M6-2: Usage Analytics is a first-class Admin route at /admin/telemetry.
    const telemetryResponsePromise = page.waitForResponse(
      (res) => {
        const url = new URL(res.url());
        return res.request().method() === "GET" && url.pathname === "/api/v1/admin/analytics/models";
      },
      { timeout: 15_000 },
    );
    await openAdminSection("Usage Analytics");
    await expect(page).toHaveURL(/\/admin\/telemetry(?:\?|$)/);
    const telemetryResponse = await telemetryResponsePromise;
    expect(telemetryResponse.status()).toBe(200);
    await expect(page.getByTestId("admin-model-telemetry")).toBeVisible();
    await expect(page.locator("main").getByText("Usage Analytics").first()).toBeVisible();
    await expect(page.getByTestId("telemetry-date-from")).toBeVisible();
    await expect(page.getByTestId("telemetry-date-to")).toBeVisible();

    await openAdminSection("Models & Routes");
    await assertCreateCtaFlow(page, "create-model");
    await page.getByTestId("manage-model-routes").first().click();
    const routesDrawer = page.getByRole("dialog", { name: "claude-sonnet-4-6", exact: true });
    await expect(routesDrawer).toBeVisible();
    await expect(routesDrawer.getByText("Lossy Override")).toBeVisible();
    await routesDrawer.getByTestId("open-simulator-btn").click();
    await expect(page.getByTestId("price-simulator-panel")).toBeVisible();
    await page.getByTestId("run-simulation-btn").click();
    await expect(page.getByTestId("simulation-result")).toBeVisible();
    const attachRoute = routesDrawer.getByTestId("create-route");
    await attachRoute.click();
    const routeEditor = page.getByRole("dialog", { name: "Attach Provider Route to claude-sonnet-4-6" });
    await expect(routeEditor).toBeVisible();
    await expect(routesDrawer).toHaveCount(0);
    await routeEditor.getByRole("button", { name: "Close drawer" }).click();
    await expect(attachRoute).toBeFocused();
    await routesDrawer.getByRole("button", { name: "Close drawer" }).click();
    await expect(page.getByRole("dialog")).toBeHidden();
    await assertNoHorizontalOverflow(page);

    await openAdminSection("Providers & Egress");
    await expect(page.getByText("Isolated Egress Proxy Pool")).toBeVisible();
    await assertCreateCtaFlow(page, "create-provider");
    await assertCreateCtaFlow(page, "create-proxy");

    await openAdminSection("Users & Tiers");
    await expect(page.locator("tbody tr").first()).toBeVisible();
    const buyerRow = page.locator("tbody tr").filter({ hasText: BUYER_EMAIL }).first();
    const nextPage = page.getByRole("button", { name: "Next page" });
    while ((await buyerRow.count()) === 0 && (await nextPage.isVisible()) && (await nextPage.isEnabled())) {
      await nextPage.click();
    }
    await expect(buyerRow).toBeVisible();
    await buyerRow.getByText(BUYER_EMAIL).click();
    const userDrawer = page.getByRole("dialog");
    await expect(userDrawer).toBeVisible();
    await expect(userDrawer).toContainText(BUYER_EMAIL);
    for (const expected of ["Tier Override vs Effective Limits", "Effective Tier & Limits", "Balance", "Held"]) {
      await expect(userDrawer).toContainText(expected);
    }
    await assertNoHorizontalOverflow(page);
    await userDrawer.getByRole("button", { name: "Close drawer" }).click();
    await expect(page.getByRole("dialog")).toBeHidden();
    await assertCreateCtaFlow(page, "create-user");
    await page.getByRole("tab", { name: "Access Tiers & Keys" }).click();
    await expect(page.getByText("Global Virtual API Keys").first()).toBeVisible();
    await assertNoHorizontalOverflow(page);

    // M6-2: Admin create-tier dialog and global key pause -> resume.
    await assertCreateCtaFlow(page, "create-tier");
    const seededAdminKeyRow = page.locator("tbody tr").filter({ hasText: adminKeyName }).first();
    await expect(seededAdminKeyRow).toBeVisible({ timeout: 15_000 });
    await expect(seededAdminKeyRow).toContainText(/active/i);
    const waitForKeyStatus = () =>
      page.waitForResponse(
        (res) => {
          const url = new URL(res.url());
          return (
            res.request().method() === "PUT" &&
            url.pathname.startsWith("/api/v1/admin/keys/") &&
            url.pathname.endsWith("/status")
          );
        },
        { timeout: 15_000 },
      );
    const pauseKeyResponse = waitForKeyStatus();
    await seededAdminKeyRow.getByTestId("admin-key-toggle").click();
    expect((await pauseKeyResponse).status()).toBe(200);
    await expect(seededAdminKeyRow).toContainText(/disabled/i, { timeout: 10_000 });
    const resumeKeyResponse = waitForKeyStatus();
    await seededAdminKeyRow.getByTestId("admin-key-toggle").click();
    expect((await resumeKeyResponse).status()).toBe(200);
    await expect(seededAdminKeyRow).toContainText(/active/i, { timeout: 10_000 });
    await assertNoHorizontalOverflow(page);

    await openAdminSection("Billing Ops");
    await expect(page.getByRole("tab", { name: "Plans", exact: true })).toBeVisible();
    await assertCreateCtaFlow(page, "create-plan");
    await page.getByRole("tab", { name: "Subscriptions", exact: true }).click();
    await expect(page.getByTestId("billing-subs-panel")).toBeVisible();
    await page.getByRole("tab", { name: "Orders", exact: true }).click();
    await expect(page.getByTestId("billing-orders-panel")).toBeVisible();
    await page.getByRole("tab", { name: "Redeem", exact: true }).click();
    await expect(page.getByText("Mint Redemption Code Batch").first()).toBeVisible();

    // M6-2: Mint batch CTA opens its drawer, redeem rows load, and purge revokes expired codes.
    await assertMintBatchCtaFlow(page);
    const redeemRows = page.getByTestId("redeem-code-rows");
    await expect(redeemRows).toBeVisible({ timeout: 15_000 });
    await expect(redeemRows.locator("tbody tr").first()).toBeVisible({ timeout: 15_000 });
    await redeemRows.getByTestId("purge-invalid").click();
    const purgeDialog = page.getByRole("dialog");
    await expect(purgeDialog).toBeVisible();
    await expect(purgeDialog).toContainText("Purge Invalid Redeem Codes");
    const purgeResponsePromise = page.waitForResponse(
      (res) => {
        const url = new URL(res.url());
        return (
          res.request().method() === "POST" &&
          url.pathname === "/api/v1/admin/redeem-codes/purge-invalid"
        );
      },
      { timeout: 15_000 },
    );
    await purgeDialog.getByTestId("purge-invalid-confirm").click();
    const purgeResponse = await purgeResponsePromise;
    expect(purgeResponse.status()).toBe(200);
    const purgeBody = (await purgeResponse.json()) as { revoked: number };
    expect(purgeBody.revoked).toBeGreaterThanOrEqual(1);
    await expect(purgeDialog).toBeHidden({ timeout: 10_000 });
    await expect(redeemRows.getByRole("status")).toContainText(/revoked \d+ expired unused code/i);
    await expect(
      redeemRows.locator("tbody tr").filter({ hasText: /revoked/i }).first(),
    ).toBeVisible({ timeout: 15_000 });
    await assertNoHorizontalOverflow(page);

    await openAdminSection("Margin Analytics");
    await expect(page.getByText("Provider Settlement", { exact: true }).first()).toBeVisible();
    await expect(page.getByText("CPA-Claude-Pool").first()).toBeVisible();
    await assertNoHorizontalOverflow(page);

    await openAdminSection("Request Logs");
    await expect(page.getByTestId("admin-request-logs")).toBeVisible();
    await expect(page.locator("main").getByText("Request Logs").first()).toBeVisible();
    await assertNoHorizontalOverflow(page);

    // M5: Custom date-range filter on Admin Request Logs (from/to without days).
    const today = new Date().toISOString().slice(0, 10);
    await expect(page.getByTestId("logs-date-from")).toBeVisible();
    await expect(page.getByTestId("logs-date-to")).toBeVisible();
    await page.getByTestId("logs-date-from").fill(today);
    const logsDateResponse = page.waitForResponse((res) => {
      const url = new URL(res.url());
      return url.pathname === "/api/v1/admin/usage" && url.searchParams.get("from") === today && url.searchParams.get("to") === today;
    });
    await page.getByTestId("logs-date-to").fill(today);
    await logsDateResponse;
    await expect(page.getByTestId("admin-request-logs").getByRole("alert")).toBeHidden();
    await expect(page.getByTestId("admin-request-logs").getByRole("button", { name: "Refresh", exact: true })).toBeEnabled();
    await assertNoHorizontalOverflow(page);
    await page.getByTestId("admin-request-logs").getByRole("button", { name: "Clear date range", exact: true }).click();
    await expect(page.getByTestId("logs-date-from")).toHaveValue("");
    await expect(page.getByTestId("logs-date-to")).toHaveValue("");

    await openAdminSection("Adapters & Tasks");
    await expect(page.getByText("Multimodal Adapters", { exact: true }).first()).toBeVisible();
    await expect(page.getByText("fal-video").first()).toBeVisible();
    await page.getByTestId("test-plugin-fal-video").click();
    await expect(page.getByTestId("plugin-test-report")).toBeVisible();
    await expect(page.getByText("CONTRACT PASS")).toBeVisible();

    // M6-2: Admin task list task_id + from/to query filters.
    await fillAndWaitForQuery(
      page,
      "admin-task-id",
      "/api/v1/admin/tasks",
      "tsk_m6_e2e_missing_admin",
      { task_id: "tsk_m6_e2e_missing_admin" },
    );
    const adminTaskDay = new Date().toISOString().slice(0, 10);
    await fillAndWaitForQuery(
      page,
      "admin-task-from",
      "/api/v1/admin/tasks",
      adminTaskDay,
      { from: adminTaskDay },
    );
    await fillAndWaitForQuery(
      page,
      "admin-task-to",
      "/api/v1/admin/tasks",
      adminTaskDay,
      { from: adminTaskDay, to: adminTaskDay },
    );
    await expect(page.locator("main").getByRole("alert")).toHaveCount(0);
    await assertNoHorizontalOverflow(page);

    await openAdminSection("Guardrails");
    await expect(page.getByText("Content Guardrails Keyword Ruleset", { exact: true }).first()).toBeVisible();
    await assertCreateCtaFlow(page, "create-rule");
    await assertNoHorizontalOverflow(page);

    await openAdminSection("Runtime Ops");
    await expect(page).toHaveURL(/\/admin\/ops\/runtime(?:\?|$)/);
    await expect(page.getByTestId("admin-runtime-ops")).toBeVisible();
    await expect(page.getByTestId("runtime-db-pool-card")).toBeVisible();
    await assertNoHorizontalOverflow(page);

    await openAdminSection("Maintenance & Audit");
    await expect(page.getByText("S3 Backup Runs (SHA-256 Verified)", { exact: true }).first()).toBeVisible();
    await page.getByRole("tab", { name: "Audit Logs", exact: true }).click();
    await expect(page).toHaveURL(/\/admin\/ops\/audit(?:\?|$)/);
    await expect(page.getByTestId("admin-audit-logs")).toBeVisible();
    await assertNoHorizontalOverflow(page);

    await openAdminSection("Settings");
    await page.getByRole("tab", { name: "Announcements & Modules" }).click();
    await expect(page.getByTestId("announcements-panel")).toBeVisible();
    await expect(page.getByTestId("announcements-panel")).toContainText(ANNOUNCEMENT_TITLE);
    await assertCreateCtaFlow(page, "create-announcement");
    await assertNoHorizontalOverflow(page);

    // 3. Portal -> Admin pure route shortcut through the current shell account menu while signed in as Admin.
    await page.goto("/portal?theme=dark", { waitUntil: "networkidle" });
    await expect(page.getByTestId("portal-wallet-balance")).toBeVisible();
    const portalMenuTrigger = page.getByTestId("mobile-menu-trigger");
    const isMobilePortal = await portalMenuTrigger.isVisible();
    await (isMobilePortal ? portalMenuTrigger : page.getByTestId("account-menu-toggle")).click();
    const accountActions = isMobilePortal ? page.getByRole("dialog") : page.getByTestId("account-menu");
    const adminShortcut = accountActions.getByTestId("portal-admin-shortcut");
    await expect(adminShortcut).toBeVisible();
    await adminShortcut.click();
    await expect.poll(() => new URL(page.url()).pathname).toMatch(/^\/admin(\/dashboard)?$/);
    await expect(page.getByTestId("admin-dashboard")).toBeVisible();
    await assertNoHorizontalOverflow(page);

    expect(errors).toEqual([]);
  });

  test("default host custom accents preview, apply immediately, persist in SSR, and reset cleanly", async ({
    page,
    baseURL,
  }) => {
    await seedLiveBackend(baseURL!);
    const errors = attachErrorCollector(page);
    const { cookie, csrfToken } = await getAdminSession(baseURL!);

    try {
      await useAdminSession(page, baseURL!);
      await page.goto("/admin/settings/brand?theme=light", { waitUntil: "networkidle" });
      await expectTheme(page, "light");
      await expect(page.getByRole("button", { name: "default", exact: true })).toBeVisible();
      await expect(page.locator("#brand-host")).toHaveValue("default");
      const stockPrimary = await page.locator("html").evaluate((el) =>
        getComputedStyle(el).getPropertyValue("--primary").trim().toLowerCase());

      await page.locator("#brand-accent-dark").fill("#10b981");
      await page.locator("#brand-accent-light").fill("#e11d48");

      const previewPrimary = await page
        .getByTestId("brand-preview")
        .evaluate((el) => getComputedStyle(el).getPropertyValue("--primary").trim().toLowerCase());
      expect(previewPrimary).toBe("#10b981");

      const saveBtn = page.getByRole("button", { name: "Save Brand", exact: true });
      await saveBtn.click();
      await expect(page.getByRole("status")).toContainText("default");

      // Saved default accents apply immediately without reloading.
      await expect(page.locator("style#brand-tokens")).toHaveCount(1);
      await expect
        .poll(() =>
          page.locator("html").evaluate((el) => getComputedStyle(el).getPropertyValue("--primary").trim().toLowerCase()),
        )
        .toBe("#e11d48");
      await expect(saveBtn).toHaveCSS("background-color", "rgb(225, 29, 72)");

      // Go SSR persists custom default-host tokens on initial HTML load.
      const ssrDocs = await rawHttpGet(`${baseURL}/docs`, new URL(baseURL!).host);
      expect(ssrDocs.status).toBe(200);
      expect(ssrDocs.body).toContain(
        '<style id="brand-tokens">html[data-theme="dark"]{--primary:#10B981;--primary-fg:#03080A;}html[data-theme="light"]{--primary:#E11D48;--primary-fg:#FCFCFE;}</style>',
      );

      await page.goto("/docs?theme=dark", { waitUntil: "networkidle" });
      const darkPrimary = await page
        .locator("html")
        .evaluate((el) => getComputedStyle(el).getPropertyValue("--primary").trim().toLowerCase());
      expect(darkPrimary).toBe("#10b981");

      // Clearing accents on default restores stock Volt/Grape immediately and removes brand-tokens.
      await page.goto("/admin/settings/brand?theme=light", { waitUntil: "networkidle" });
      await expect(page.locator("#brand-accent-light")).toHaveValue(/^#e11d48$/i);
      await page.locator("#brand-accent-dark").fill("");
      await page.locator("#brand-accent-light").fill("");
      await page.getByRole("button", { name: "Save Brand", exact: true }).click();
      await expect(page.getByRole("status")).toContainText("default");
      await expect(page.locator("style#brand-tokens")).toHaveCount(0);
      await expect.poll(() => page.locator("html").evaluate((el) =>
        getComputedStyle(el).getPropertyValue("--primary").trim().toLowerCase())).toBe(stockPrimary);
      const resetDocs = await rawHttpGet(`${baseURL}/docs`, new URL(baseURL!).host);
      expect(resetDocs.status).toBe(200);
      expect(resetDocs.body).not.toContain('id="brand-tokens"');
      await expectTheme(page, "light");
      expect(errors).toEqual([]);
    } finally {
      await fetch(`${baseURL}/api/v1/admin/brands`, {
        method: "PUT",
        headers: {
          "Content-Type": "application/json",
          Cookie: cookie,
          "X-CSRF-Token": csrfToken,
        },
        body: JSON.stringify({
          host: "default",
          brandName: "RelayMux",
          subtitle: "Model-First AI Gateway",
          description:
            "Unified OpenAI, Anthropic, Gemini, and asynchronous multimodal endpoints under one API key.",
          accentDark: "",
          accentLight: "",
          defaultTheme: "dark",
          faviconUrl: "",
          apiBaseUrl: "",
          commercialLicense: false,
        }),
      });
    }
  });
});
