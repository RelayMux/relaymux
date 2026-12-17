import http from "node:http";
import { expect, test, type Page } from "@playwright/test";
import {
  assertCreateCtaFlow,
  assertMintBatchCtaFlow,
  fillAndWaitForQuery,
} from "./m6-ops";

const ADMIN_EMAIL = process.env.RELAYMUX_ADMIN_EMAIL || "admin@relaymux.test";
const ADMIN_PASS = process.env.RELAYMUX_ADMIN_PASSWORD || "AdminPass123!@#";
const BUYER_EMAIL = "customer@relaymux.test";
const BUYER_PASS = "CustomerPass123!@#";
const ANNOUNCEMENT_TITLE = "Gateway Maintenance Window";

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

  // 1. Admin login to obtain HttpOnly session cookie + CSRF token.
  const loginRes = await fetch(`${baseURL}/api/v1/auth/login`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ email: ADMIN_EMAIL, password: ADMIN_PASS }),
  });
  expect(loginRes.status).toBe(200);
  const rawCookie = loginRes.headers.get("set-cookie") ?? "";
  const cookie = rawCookie.split(";")[0];
  const loginData = (await loginRes.json()) as { csrf_token: string };
  const headers = {
    "Content-Type": "application/json",
    Cookie: cookie,
    "X-CSRF-Token": loginData.csrf_token,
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
  const loginRes = await fetch(`${baseURL}/api/v1/auth/login`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ email: ADMIN_EMAIL, password: ADMIN_PASS }),
  });
  expect(loginRes.status).toBe(200);
  const cookie = (loginRes.headers.get("set-cookie") ?? "").split(";")[0];
  const loginData = (await loginRes.json()) as { csrf_token: string };
  const headers = {
    "Content-Type": "application/json",
    Cookie: cookie,
    "X-CSRF-Token": loginData.csrf_token,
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
    await submit.click();
    await expect(submit).toBeHidden({ timeout: 10_000 });
  }
}

test.describe("RelayMux M2 live three-viewport light/dark E2E checks", () => {
  test("backend /health and multi-host SSR white-label brand injection", async ({ baseURL }) => {
    await seedLiveBackend(baseURL!);

    const healthRes = await fetch(`${baseURL}/health`);
    expect(healthRes.status).toBe(200);
    const health = (await healthRes.json()) as { status: string; database: string };
    expect(health.status).toBe("ok");
    expect(health.database).toBe("sqlite");

    const branded = await rawHttpGet(`${baseURL}/docs`, "kestrel.example.test");
    expect(branded.status).toBe(200);
    expect(branded.body).toContain("<title>Kestrel AI — Enterprise Inference Cloud</title>");
    expect(branded.body).toContain("--brand-accent:#3B82A6;");
    expect(branded.body).toContain("--brand-accent:#1F5A7A;");
    expect(branded.body).toContain('"hideAttribution":true');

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

  test("Light mode live surface verification (/docs, /portal, /admin)", async ({ page, context, baseURL }) => {
    test.setTimeout(180_000);
    await seedLiveBackend(baseURL!);
    await context.grantPermissions(["clipboard-read", "clipboard-write"], { origin: baseURL! });
    const errors = attachErrorCollector(page);

    // 1. Live Docs catalog fetched from /api/v1/public/models & /api/v1/public/plans.
    await page.goto("/docs?theme=light", { waitUntil: "networkidle" });
    await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
    await expect(page.locator("style#brand-tokens")).toHaveCount(1);
    const canvasBg = await page.evaluate(() => getComputedStyle(document.body).backgroundColor);
    expect(canvasBg).toBe("rgb(243, 245, 248)");
    await expect(page.getByText("Developer Documentation & Model Catalog")).toBeVisible();
    await expect(page.getByTestId("agpl-attribution")).toBeVisible();
    await expect(page.getByText("claude-sonnet-4-6").first()).toBeVisible();
    await page.getByRole("tab", { name: "Video" }).click();
    await expect(page.getByText("kling-v2-master").first()).toBeVisible();
    await expect(page.getByRole("tab", { name: "Embedding" })).toBeVisible();
    await assertNoHorizontalOverflow(page);

    // M6-1: Actual rendered dimensions (root 16px, 14px body, 36px controls, >=48px rows, 20/24px padding).
    const catalog = page.locator("#catalog-table");
    await catalog.getByRole("tab", { name: "All", exact: true }).click();
    await expect(catalog.locator("tbody tr")).toHaveCount(2);
    const rootFontSize = await page.evaluate(() => getComputedStyle(document.documentElement).fontSize);
    expect(rootFontSize).toBe("16px");
    const bodyFontSize = await page.evaluate(() => getComputedStyle(document.body).fontSize);
    expect(bodyFontSize).toBe("14px");
    const openConsoleBox = await page.getByRole("button", { name: "Open Console" }).boundingBox();
    expect(Math.round(openConsoleBox!.height)).toBe(36);
    const themeToggleBox = await page.getByTestId("theme-toggle").boundingBox();
    expect(Math.round(themeToggleBox!.height)).toBe(36);
    expect(Math.round(themeToggleBox!.width)).toBe(36);
    const docsMainPaddingTop = await page.locator("main").evaluate((el) => getComputedStyle(el).paddingTop);
    expect(docsMainPaddingTop).toBe("24px");
    const docsPanelPaddingTop = await catalog
      .locator(":scope > div")
      .first()
      .evaluate((el) => getComputedStyle(el).paddingTop);
    expect(docsPanelPaddingTop).toBe("20px");
    const firstRowBox = await catalog.locator("tbody tr").first().boundingBox();
    expect(firstRowBox!.height).toBeGreaterThanOrEqual(48);
    const headerFontSize = await catalog
      .locator("thead th")
      .first()
      .evaluate((el) => getComputedStyle(el).fontSize);
    expect(headerFontSize).toBe("12px");
    const cellFontSize = await catalog
      .locator("tbody td")
      .first()
      .evaluate((el) => getComputedStyle(el).fontSize);
    expect(cellFontSize).toBe("14px");

    // M6-1: Real Docs DataTable column visibility, sort, reset filters, and page-size controls.
    const columnsToggle = catalog.getByTestId("table-columns-toggle");
    await expect(columnsToggle).toBeVisible();
    await columnsToggle.click();
    const columnsMenu = page.getByRole("menu", { name: "Columns" });
    await expect(columnsMenu).toBeVisible();
    const capItem = columnsMenu.getByRole("menuitemcheckbox", { name: "Capabilities", exact: true });
    await expect(capItem).toHaveAttribute("aria-checked", "true");
    await capItem.click();
    await expect(capItem).toHaveAttribute("aria-checked", "false");
    await expect(catalog.locator("thead th", { hasText: "Capabilities" })).toHaveCount(0);
    await capItem.click();
    await expect(capItem).toHaveAttribute("aria-checked", "true");
    await expect(catalog.locator("thead th", { hasText: "Capabilities" })).toBeVisible();
    for (const name of ["Endpoint", "Modality", /^Price/, "Capabilities"]) {
      await columnsMenu.getByRole("menuitemcheckbox", { name }).click();
    }
    const modelIdItem = columnsMenu.getByRole("menuitemcheckbox", { name: "Model ID", exact: true });
    await expect(modelIdItem).toBeDisabled();
    for (const name of ["Endpoint", "Modality", /^Price/, "Capabilities"]) {
      await columnsMenu.getByRole("menuitemcheckbox", { name }).click();
    }
    await expect(modelIdItem).toBeEnabled();
    await page.keyboard.press("Escape");
    await expect(columnsMenu).toBeHidden();
    await expect(columnsToggle).toBeFocused();
    await columnsToggle.click();
    await expect(columnsMenu).toBeVisible();
    await page.locator("main h1").click();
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
    await expect(pageSizeSelect).toHaveValue("20");
    await pageSizeSelect.selectOption("50");
    await expect(pageSizeSelect).toHaveValue("50");
    await expect(catalog.locator("tbody tr")).toHaveCount(2);
    await expect(catalog.getByTestId("pagination-prev")).toBeDisabled();
    await expect(catalog.getByTestId("pagination-next")).toBeDisabled();
    await pageSizeSelect.selectOption("20");

    // M6-1: Locale toggles <html lang>, persists in localStorage across reload, and toggles back.
    await expect(page.locator("html")).toHaveAttribute("lang", "en");
    const heading = page.locator("main h1");
    const enLetterSpacing = await heading.evaluate((el) => getComputedStyle(el).letterSpacing);
    expect(parseFloat(enLetterSpacing)).toBeLessThan(0);
    await page.getByTestId("locale-toggle").click();
    await expect(page.locator("html")).toHaveAttribute("lang", "zh-CN");
    const cjkFontStack = await page.evaluate(() => getComputedStyle(document.body).fontFamily);
    expect(cjkFontStack).toContain("PingFang SC");
    expect(cjkFontStack).toContain("Noto Sans SC");
    const zhLetterSpacing = await heading.evaluate((el) => getComputedStyle(el).letterSpacing);
    expect(zhLetterSpacing === "normal" || parseFloat(zhLetterSpacing) === 0).toBe(true);
    expect(await heading.innerText()).toMatch(/[\u4e00-\u9fff]/);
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
    await expect(page.getByText("Developer Documentation & Model Catalog")).toBeVisible();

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

    // M5-3: Public status strip, announcements, and plan comparison.
    await page.goto("/docs/plans?theme=light", { waitUntil: "networkidle" });
    await expect(page.getByTestId("docs-public-status")).toBeVisible();
    await expect(page.getByTestId("docs-public-status")).toContainText("claude-sonnet-4-6");
    await expect(page.getByTestId("docs-public-status")).toContainText("kling-v2-master");
    await expect(page.locator("main").getByText(ANNOUNCEMENT_TITLE).first()).toBeVisible();
    await expect(page.locator("main").getByText("Pro Monthly").first()).toBeVisible();
    await assertNoHorizontalOverflow(page);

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

    const viewEnter = page.locator("main .rm-view-enter").first();
    const normalViewAnimation = await viewEnter.evaluate((el) => getComputedStyle(el).animationDuration);
    expect(parseFloat(normalViewAnimation)).toBeGreaterThan(0.05);
    await page.emulateMedia({ reducedMotion: "reduce" });
    const reducedViewAnimation = await viewEnter.evaluate((el) => getComputedStyle(el).animationDuration);
    expect(parseFloat(reducedViewAnimation)).toBeLessThan(0.001);
    const reducedSidebarTransition = await page
      .getByTestId("desktop-sidebar")
      .evaluate((el) => getComputedStyle(el).transitionDuration);
    expect(parseFloat(reducedSidebarTransition)).toBeLessThan(0.001);
    await page.emulateMedia({ reducedMotion: "no-preference" });

    // M6-1: Desktop sidebar collapses 220px <-> 60px and persists across reload.
    const desktopSidebar = page.getByTestId("desktop-sidebar");
    if (await desktopSidebar.isVisible()) {
      const collapseToggle = page.getByTestId("sidebar-collapse-toggle");
      await expect(collapseToggle).toBeVisible();
      await expect
        .poll(() => desktopSidebar.evaluate((el) => Math.round(el.getBoundingClientRect().width)))
        .toBe(220);
      await collapseToggle.click();
      await expect
        .poll(() => desktopSidebar.evaluate((el) => Math.round(el.getBoundingClientRect().width)))
        .toBe(60);
      await expect
        .poll(() => page.evaluate(() => window.localStorage.getItem("relaymux_sidebar_collapsed")))
        .toBe("1");
      await expect(page.getByTestId("shell-attribution")).toBeVisible();
      await expect(page.getByTestId("shell-attribution")).toContainText("Powered by RelayMux");
      const accountToggle = page.getByTestId("sidebar-account-menu-toggle");
      await expect(accountToggle).toBeVisible();
      await accountToggle.click();
      const accountMenu = page.getByTestId("sidebar-account-menu");
      await expect(accountMenu).toBeVisible();
      await expect(accountMenu).toContainText(BUYER_EMAIL);
      await expect(accountMenu.getByRole("button", { name: "Sign out" })).toBeVisible();
      await page.keyboard.press("Escape");
      await expect(accountMenu).toBeHidden();
      await expect(accountToggle).toBeFocused();
      await page.setViewportSize({ width: 1440, height: 420 });
      const compactAccountBox = await page.getByTestId("sidebar-account-menu-toggle").boundingBox();
      expect(compactAccountBox!.y + compactAccountBox!.height).toBeLessThanOrEqual(420);
      await page.setViewportSize({ width: 1440, height: 900 });
      await page.reload({ waitUntil: "networkidle" });
      await expect(page.getByTestId("desktop-sidebar")).toBeVisible();
      await expect
        .poll(() =>
          page.getByTestId("desktop-sidebar").evaluate((el) => Math.round(el.getBoundingClientRect().width)),
        )
        .toBe(60);
      await expect
        .poll(() => page.evaluate(() => window.localStorage.getItem("relaymux_sidebar_collapsed")))
        .toBe("1");
      await page.getByTestId("sidebar-collapse-toggle").click();
      await expect
        .poll(() =>
          page.getByTestId("desktop-sidebar").evaluate((el) => Math.round(el.getBoundingClientRect().width)),
        )
        .toBe(220);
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
    await page.getByRole("button", { name: "API Keys", exact: true }).click();
    if (await mobileTrigger.isVisible()) {
      await expect(page.getByRole("dialog")).toBeHidden();
    }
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
    await expect(page.getByRole("button", { name: "Create API Key", exact: true })).toHaveCount(0);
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
    await expect(page.getByRole("button", { name: "Create API Key", exact: true })).toBeVisible();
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
      await page.getByRole("button", { name: label, exact: true }).click();
      if (await mobileTrigger.isVisible()) {
        await expect(page.getByRole("dialog")).toBeHidden();
      }
      await assertNoHorizontalOverflow(page);
    }

    // M5-3: Models & Pricing with tier visibility badges.
    await openPortalSection("Models & Pricing");
    await expect(page.getByTestId("portal-models-section")).toBeVisible();
    await expect(page.getByTestId("portal-models-section")).toContainText("Access Tier");
    await expect(page.getByTestId("portal-models-section").getByText("Available").first()).toBeVisible();
    await assertNoHorizontalOverflow(page);

    // M5-1/M5-3: Cmd+K navigates to Usage Logs and survives reload.
    await page.getByTestId("command-palette-trigger").click();
    await expect(page.getByTestId("command-palette")).toBeVisible();
    await page.getByTestId("command-palette-input").fill("usage");
    await page.getByTestId("command-palette-input").press("Enter");
    await expect(page.getByTestId("command-palette")).toBeHidden();
    expect(new URL(page.url()).pathname).toBe("/portal/usage");
    await expect(page.locator("main").getByText("Usage Logs").first()).toBeVisible();
    await expect(page.getByTestId("portal-usage-section")).toBeVisible();
    await expect(page.getByTestId("portal-usage-section").getByText("Requests").first()).toBeVisible();
    await expect(page.getByTestId("portal-usage-section").getByText("Input / Output Tokens").first()).toBeVisible();
    await page.reload({ waitUntil: "networkidle" });
    expect(new URL(page.url()).pathname).toBe("/portal/usage");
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
    await page.getByTestId("portal-usage-section").getByRole("button", { name: "Clear" }).click();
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

    if (seededRedeemCode) {
      await openPortalSection("Billing & Subscriptions");
      await expect(page.locator("main").getByText("Subscription History").first()).toBeVisible();
      await page.locator("#portal-redeem-input").fill(seededRedeemCode);
      await page.getByTestId("portal-redeem-btn").click();
      await expect(page.getByTestId("portal-billing-status")).toBeVisible();
      seededRedeemCode = "";
      await assertNoHorizontalOverflow(page);
    }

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

    // 1. Portal in Dark mode: zero supplier/procurement leakage in rendered DOM.
    await page.goto("/portal?theme=dark", { waitUntil: "networkidle" });
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
    const darkBg = await page.evaluate(() => getComputedStyle(document.body).backgroundColor);
    expect(darkBg).toBe("rgb(17, 19, 24)");
    await signInViaUI(page, BUYER_EMAIL, BUYER_PASS);
    await expect(page.locator("main").getByText("Pro Monthly").first()).toBeVisible();
    await expect(page.getByTestId("portal-announcements")).toContainText(ANNOUNCEMENT_TITLE);
    await assertNoHorizontalOverflow(page);

    const portalText = await page.locator("body").innerText();
    for (const leaked of ["CPA-Claude-Pool", "CN-Relay-Alpha", "Upstream Cost", "Margin Guard"]) {
      expect(portalText).not.toContain(leaked);
    }

    // Theme toggle switches Dark -> Light immediately.
    await page.getByTestId("theme-toggle").click();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "light");

    // Sign out customer before signing into Admin.
    await page.evaluate(() => fetch("/api/v1/auth/logout", { method: "POST", credentials: "include" }));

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
    expect(new URL(page.url()).pathname).toBe("/admin/providers");
    await expect(page.getByText("Isolated Egress Proxy Pool")).toBeVisible();

    async function openAdminSection(label: string) {
      if (await mobileTrigger.isVisible()) {
        await mobileTrigger.click();
      }
      await page.getByRole("button", { name: label }).click();
      if (await mobileTrigger.isVisible()) {
        await expect(page.getByRole("dialog")).toBeHidden();
      }
      await assertNoHorizontalOverflow(page);
    }

    // M6-2: Model Telemetry is a first-class Admin route at /admin/telemetry.
    const telemetryResponsePromise = page.waitForResponse(
      (res) => {
        const url = new URL(res.url());
        return res.request().method() === "GET" && url.pathname === "/api/v1/admin/analytics/models";
      },
      { timeout: 15_000 },
    );
    await openAdminSection("Model Telemetry");
    expect(new URL(page.url()).pathname).toBe("/admin/telemetry");
    const telemetryResponse = await telemetryResponsePromise;
    expect(telemetryResponse.status()).toBe(200);
    await expect(page.getByTestId("admin-model-telemetry")).toBeVisible();
    await expect(page.locator("main").getByText("Model Telemetry").first()).toBeVisible();
    await expect(page.getByTestId("telemetry-date-from")).toBeVisible();
    await expect(page.getByTestId("telemetry-date-to")).toBeVisible();

    await openAdminSection("Models & Routes");
    await expect(page.getByText("Lossy Override")).toBeVisible();
    await page.getByTestId("open-simulator-btn").click();
    await expect(page.getByTestId("price-simulator-panel")).toBeVisible();
    await page.getByTestId("run-simulation-btn").click();
    await expect(page.getByTestId("simulation-result")).toBeVisible();
    await assertCreateCtaFlow(page, "create-model");
    await assertCreateCtaFlow(page, "create-route");
    await assertNoHorizontalOverflow(page);

    await openAdminSection("Providers & Egress");
    await expect(page.getByText("Isolated Egress Proxy Pool")).toBeVisible();
    await assertCreateCtaFlow(page, "create-provider");
    await assertCreateCtaFlow(page, "create-proxy");

    await openAdminSection("Users & Tiers");
    const buyerRow = page.locator("tbody tr").filter({ hasText: BUYER_EMAIL }).first();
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
    await assertNoHorizontalOverflow(page);
    await page.getByTestId("admin-request-logs").getByRole("button", { name: "Clear" }).click();
    await expect(page.getByTestId("logs-date-from")).toHaveValue("");

    await openAdminSection("Plugins & Tasks");
    await expect(page.getByText("Goja Multimodal Plugin Bundles", { exact: true }).first()).toBeVisible();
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
    await expect(page.getByText("Content Guardrails RE2 Ruleset", { exact: true }).first()).toBeVisible();
    await assertCreateCtaFlow(page, "create-rule");
    await assertNoHorizontalOverflow(page);

    await openAdminSection("Ops & Audit");
    await expect(page.getByText("S3 Backup Runs (SHA-256 Verified)", { exact: true }).first()).toBeVisible();
    await assertNoHorizontalOverflow(page);

    await openAdminSection("Settings");
    await page.getByRole("tab", { name: "Announcements & Modules" }).click();
    await expect(page.getByTestId("announcements-panel")).toBeVisible();
    await expect(page.getByTestId("announcements-panel")).toContainText(ANNOUNCEMENT_TITLE);
    await assertCreateCtaFlow(page, "create-announcement");
    await assertNoHorizontalOverflow(page);

    // 3. Portal -> Admin pure route shortcut while signed in as Admin.
    await page.goto("/portal?theme=dark", { waitUntil: "networkidle" });
    await expect(page.getByTestId("portal-wallet-balance")).toBeVisible();
    const portalMobileTrigger = page.getByTestId("mobile-menu-trigger");
    if (await portalMobileTrigger.isVisible()) {
      await portalMobileTrigger.click();
    }
    const adminShortcut = page.locator('[data-testid="portal-admin-shortcut"]:visible');
    await expect(adminShortcut).toBeVisible();
    await adminShortcut.click();
    await expect.poll(() => new URL(page.url()).pathname).toMatch(/^\/admin(\/dashboard)?$/);
    await expect(page.getByTestId("admin-dashboard")).toBeVisible();
    await assertNoHorizontalOverflow(page);

    expect(errors).toEqual([]);
  });
});
