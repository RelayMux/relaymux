import { randomUUID } from "node:crypto";
import { createServer } from "node:http";
import { expect, test, type Page } from "@playwright/test";
import { grantClipboardAccess } from "./clipboard";
import {
  apiRequestWithSession, assertNoHorizontalOverflow, attachErrorCollector, deleteAnnouncement,
  getAdminSession, loginForSession, readClipboard, restoreConsoleConfig, seedAnnouncement,
  seedUniqueUser, snapshotConsoleConfig, trackExternalRequests, updateConsoleConfig,
  useSession, type LoginSession,
} from "./m6-developer-fixtures";

const consolePath = "/admin/settings/announcements";
const settingsPath = "/api/v1/admin/settings";

async function api<T>(base: string, session: LoginSession, method: string, path: string, status: number, body?: unknown) {
  const res = await apiRequestWithSession<T>(base, session, method, path, body);
  expect(res.status, `${method} ${path}`).toBe(status);
  return res.data;
}

async function saveSettings(page: Page, name: string) {
  const saved = page.waitForResponse((res) =>
    new URL(res.url()).pathname === settingsPath && res.request().method() === "PUT");
  await page.getByRole("button", { name, exact: true }).click();
  expect((await saved).status()).toBe(200);
}

async function openGroup(page: Page, group: "Models" | "Developers", mobile: boolean) {
  if (mobile) {
    await page.getByRole("button", { name: "Open navigation menu" }).click();
    const drawer = page.getByRole("dialog", { name: "Site navigation" });
    await expect(drawer).toHaveAttribute("data-placement", "right");
    await drawer.locator("summary").filter({ hasText: group }).click();
    return { scope: drawer, item: "link" as const };
  }
  const trigger = page.getByRole("button", { name: group, exact: true });
  if (group === "Models") await trigger.hover();
  else {
    await trigger.focus();
    await trigger.press("ArrowDown");
  }
  const menu = page.getByRole("menu");
  await expect(menu).toBeVisible();
  return { scope: menu, item: "menuitem" as const };
}

for (const theme of ["dark", "light"] as const) {
  test(`M13 storefront, navigation, comparison, and reduced motion · ${theme}`, async ({ page, context, browserName, baseURL }, testInfo) => {
    test.setTimeout(75_000);
    const base = baseURL!;
    const mobile = testInfo.project.name.endsWith("-mobile");
    const admin = await getAdminSession(base);
    const snapshot = await snapshotConsoleConfig(base, admin);
    const prefix = `m13-${randomUUID().slice(0, 8)}`;
    const fixtures = [
      { id: `${prefix}-alpha`, name: "M13 Alpha", modality: "llm" },
      { id: `${prefix}-beta`, name: "M13 Beta", modality: "llm" },
      { id: `${prefix}-video`, name: "M13 Video", modality: "video" },
    ];
    const created: string[] = [];
    const errors = attachErrorCollector(page);
    const external = trackExternalRequests(page);
    const planFetches: string[] = [];
    page.on("request", (req) => {
      if (new URL(req.url()).pathname === "/api/v1/public/plans") planFetches.push(req.url());
    });
    await grantClipboardAccess(context, browserName, base);

    try {
      await updateConsoleConfig(base, admin, {
        registration_enabled: true,
        faq_items: [{ question: "How do I start?", answer: "Choose a published model and create an API key." }],
      });
      for (const [index, model] of fixtures.entries()) {
        await api(base, admin, "POST", "/api/v1/admin/models", 200, {
          id: model.id, modality: model.modality, display_name: model.name,
          billing_mode: "per_call", fixed_micro: 10_000, enabled: true, visible_in_storefront: true,
          sort_order: index - 100_000,
        });
        created.push(model.id);
      }
      const { data: liveModels } = await api<{ data: Array<{ id: string; modality: string }> }>(
        base, admin, "GET", "/api/v1/public/models", 200,
      );
      const modelCount = liveModels.length;
      const llmCount = liveModels.filter((model) => model.modality === "llm").length;

      const statusResponse = page.waitForResponse((res) => new URL(res.url()).pathname === "/api/v1/public/status" && res.ok());
      await page.goto(theme === "dark" ? "/" : "/?theme=light");
      const { observed_status, models: statusModels } = await (await statusResponse).json();
      expect(statusModels).toEqual(expect.arrayContaining([
        expect.objectContaining({ id: fixtures[0].id, display_name: fixtures[0].name, available: false }),
      ]));
      const statusLabels: Record<string, string> = {
        operational: "All systems operational", degraded: "System degraded", outage: "Service outage",
        maintenance: "Scheduled maintenance", unknown: "Status unavailable",
      };
      expect(statusLabels[observed_status]).toBeDefined();
      const home = page.getByTestId("storefront-home");
      const hero = page.getByTestId("storefront-hero");
      const orbit = page.getByTestId("hero-constellation");
      await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
      await expect(hero.getByRole("link", { name: statusLabels[observed_status], exact: true })).toHaveAttribute("href", "/status");
      await expect(home.locator(":scope > section")).toHaveCount(6);
      await expect(hero.locator("dd")).toHaveText([
        modelCount.toLocaleString("en"), "4", String(new Set(liveModels.map((model) => model.modality)).size),
      ]);
      await expect(hero.getByRole("heading", { level: 1 })).toHaveCSS("animation-name", "none");
      await expect(orbit.locator("canvas")).toBeVisible();
      await expect(orbit.locator("svg ellipse")).toHaveCount(4);
      await expect(page.getByTestId("storefront-topbar")).toHaveJSProperty("offsetHeight", 56);

      await page.getByTestId("storefront-use-agent").click();
      for (const part of ["prompt", "mcp", "base"] as const) {
        const copy = page.getByTestId(`storefront-agent-copy-${part}`);
        await copy.click();
        await expect(copy.getByRole("status")).toHaveText("Copied");
        const clipboard = await readClipboard(page);
        if (part === "prompt") {
          expect(clipboard).toContain(`${base}/llms.txt`);
          expect(clipboard).toContain(`${base}/mcp`);
        } else if (part === "mcp") {
          expect(JSON.parse(clipboard).mcpServers.relaymux.url).toBe(`${base}/mcp`);
        } else {
          expect(clipboard).toBe(`${base}/v1`);
        }
      }
      await page.keyboard.press("Escape");
      await expect(page.getByTestId("storefront-agent-copy-prompt")).toBeHidden();

      const preview = home.getByTestId("storefront-model-preview");
      const line = preview.locator(".sf-tab-line");
      await expect(line).toHaveAttribute("data-ready", "");
      const previousX = await line.evaluate((el) => el.style.getPropertyValue("--sf-tab-x"));
      await preview.getByRole("tab", { name: /^Video / }).click();
      await expect.poll(() => line.evaluate((el) => el.style.getPropertyValue("--sf-tab-x"))).not.toBe(previousX);
      const videoCard = preview.getByTestId(`storefront-preview-model-${fixtures[2].id}`);
      await videoCard.getByRole("button", { name: fixtures[2].name }).click();
      await expect(page.getByTestId("docs-model-drawer")).toContainText(fixtures[2].id);
      expect(new URL(page.url()).pathname).toBe("/");
      await page.keyboard.press("Escape");
      await expect(page.getByTestId("docs-model-drawer")).toBeHidden();

      const capabilities = home.getByTestId("storefront-capabilities");
      for (const [label, endpoint] of [
        ["OpenAI Chat", "/v1/chat/completions"], ["Anthropic Messages", "/v1/messages"],
        ["Google Gemini", "/v1beta/models/"], ["Async Video", "/v1/videos"],
      ]) {
        await capabilities.getByRole("tab", { name: label, exact: true }).click();
        await expect(capabilities.getByTestId("storefront-protocol-code")).toContainText(base.replace(/\/v1$/, "") + endpoint);
      }
      const failover = capabilities.getByTestId("storefront-failover-diagram");
      await failover.scrollIntoViewIfNeeded();
      await expect(failover).toBeInViewport();
      await expect(capabilities.getByText("Illustrative simulation", { exact: true })).toBeVisible();
      await expect(capabilities.locator(".sf-failover-line").first()).toHaveCSS("animation-name", "sf-flow-input");
      const quickstart = home.getByTestId("storefront-quickstart");
      await expect(quickstart.locator("ol > li")).toHaveCount(3);
      await quickstart.getByRole("tab", { name: "cURL", exact: true }).click();
      await expect(quickstart.getByTestId("storefront-quickstart-curl")).toContainText("/chat/completions");
      await expect(home.locator("#faq")).toContainText("How do I start?");

      const footer = page.getByTestId("storefront-footer");
      for (const title of ["Product", "Developers", "Resources"]) {
        await expect(footer.getByRole("heading", { name: title, exact: true })).toBeVisible();
      }
      await expect(footer.getByRole("link", { name: statusLabels[observed_status], exact: true })).toHaveAttribute("href", "/status");
      await expect(footer.getByTestId("agpl-attribution")).toBeVisible();
      await expect(footer.getByRole("link", { name: /^(Plans|Pricing)$/i })).toHaveCount(0);
      const top = page.getByTestId("storefront-topbar");
      await expect(top.getByRole("link", { name: /^(Plans|Pricing)$/i })).toHaveCount(0);
      if (!mobile) {
        await expect(top.getByRole("link", { name: "Sign up", exact: true })).toBeVisible();
        await expect(top.getByRole("link", { name: "Status", exact: true })).toHaveAttribute("title", statusLabels[observed_status]);
      }
      await assertNoHorizontalOverflow(page);

      await page.emulateMedia({ reducedMotion: "reduce" });
      await expect(orbit).toHaveAttribute("data-motion", "static");
      await expect(capabilities.locator(".sf-failover-line").first()).toHaveCSS("animation-name", "none");
      await assertNoHorizontalOverflow(page);
      await home.getByTestId("storefront-ecosystem").getByRole("link", { name: "OpenCode", exact: true }).click();
      await expect(page).toHaveURL(/\/docs\?client=opencode#client-config$/);
      await expect(page.getByRole("tab", { name: "OpenCode", exact: true })).toHaveAttribute("aria-selected", "true");

      const modelMenu = await openGroup(page, "Models", mobile);
      if (mobile) {
        await expect(modelMenu.scope.getByRole("link", { name: "Sign up", exact: true })).toBeVisible();
        await expect(modelMenu.scope.getByRole("link", { name: `Status ${statusLabels[observed_status]}`, exact: true })).toHaveAttribute("href", "/status");
      }
      await expect(modelMenu.scope.getByRole(modelMenu.item, { name: /Providers/i })).toHaveCount(0);
      await expect(modelMenu.scope.getByRole(modelMenu.item, { name: `All models ${modelCount.toLocaleString("en")}` })).toBeVisible();
      await modelMenu.scope.getByRole(modelMenu.item, { name: `Text & Reasoning ${llmCount.toLocaleString("en")}` }).click();
      await expect(page).toHaveURL(/\/models\?modality=llm$/);
      await page.getByTestId(`docs-compare-model-${fixtures[0].id}`).click();
      await page.getByTestId(`docs-compare-model-${fixtures[1].id}`).click();
      await expect(page).toHaveURL(/\/models\?modality=llm&compare=1$/);
      await page.getByTestId("docs-compare-bar").getByRole("button", { name: "View comparison" }).click();
      const comparison = page.getByTestId("docs-compare-drawer");
      await expect(comparison.getByRole("columnheader")).toHaveCount(3);
      await expect(comparison.getByRole("columnheader", { name: /M13 Alpha/ })).toBeVisible();
      await expect(comparison.getByRole("columnheader", { name: /M13 Beta/ })).toBeVisible();
      await assertNoHorizontalOverflow(page);
      await page.keyboard.press("Escape");
      await expect(comparison).toBeHidden();

      const devMenu = await openGroup(page, "Developers", mobile);
      if (!mobile) await expect(devMenu.scope.getByRole("menuitem", { name: "Quickstart" })).toBeFocused();
      await devMenu.scope.getByRole(devMenu.item, { name: /Client setup/ }).click();
      await expect(page).toHaveURL(/\/docs#client-config$/);
      await expect(page.getByTestId("docs-client-quick-config")).toBeInViewport();
      const statusMenu = await openGroup(page, "Developers", mobile);
      await statusMenu.scope.getByRole(statusMenu.item, { name: "Endpoint latency", exact: true }).click();
      await expect(page).toHaveURL(/\/status#latency$/);
      await expect(page.getByTestId("docs-public-status")).toHaveCount(0);
      await expect(page.getByRole("main").getByRole("heading", { level: 2 }).first()).toHaveText("Service history");
      await expect(page.locator("#latency")).toBeInViewport();
      await assertNoHorizontalOverflow(page);
      expect(planFetches).toEqual([]);
      expect(errors).toEqual([]);
      expect(external).toEqual([]);
    } finally {
      try {
        for (const id of created) await api(base, admin, "DELETE", "/api/v1/admin/models/" + id, 200);
      } finally {
        await restoreConsoleConfig(base, snapshot);
      }
    }
  });
}

async function startCheckout() {
  const requests: Array<{ order_id: string; amount_micro: number; subject: string }> = [];
  let endpoint = "";
  const server = createServer((req, res) => {
    if (req.method !== "POST" || req.url !== "/v1/checkouts") {
      res.writeHead(404).end();
      return;
    }
    let payload = "";
    req.setEncoding("utf8").on("data", (chunk: string) => { payload += chunk; }).on("end", () => {
      const order = JSON.parse(payload);
      requests.push(order);
      res.writeHead(200, { "Content-Type": "application/json" }).end(JSON.stringify({
        checkout_url: `${endpoint}/checkout/${order.order_id}`,
        provider_ref: "local-checkout-" + order.order_id,
      }));
    });
  });
  await new Promise<void>((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", resolve);
  });
  const address = server.address();
  if (!address || typeof address === "string") throw new Error("Local checkout did not open a TCP port");
  endpoint = `http://127.0.0.1:${address.port}`;
  return {
    endpoint,
    requests,
    close: () => new Promise<void>((resolve, reject) => server.close((err) => err ? reject(err) : resolve())),
  };
}

test("M13 live plans toggle, wallet and voucher, footer links, and shared announcement dismissal", async ({
  page, browser, baseURL,
}, testInfo) => {
  test.setTimeout(95_000);
  const base = baseURL!;
  const admin = await getAdminSession(base);
  const { settings, paymux } = await api<{
    settings: { revision: number; base_currency: string };
    paymux: { enabled: boolean; endpoint: string; has_secret: boolean };
  }>(base, admin, "GET", settingsPath, 200);
  // The shared Playwright database starts with empty payment settings.
  expect(paymux.has_secret).toBe(false);
  const snapshot = await snapshotConsoleConfig(base, admin);
  const checkout = await startCheckout();
  const { viewport, isMobile, hasTouch } = testInfo.project.use;
  const customerContext = await browser.newContext({ baseURL, viewport, isMobile, hasTouch });
  const customer = await customerContext.newPage();
  const adminErrors = attachErrorCollector(page);
  const customerErrors = attachErrorCollector(customer);
  const plan = {
    name: `M13 Plan ${randomUUID().slice(0, 6)}`, price_micro: 8_000_000, duration_days: 30,
    quota_5h_micro: 1_000_000, quota_7d_micro: 5_000_000, model_scope: ["*"], enabled: true,
  };
  let planId = "";
  let announcementId = "";
  let paymuxChanged = false;

  async function setPlans(enabled: boolean) {
    const checkbox = page.getByTestId("console-module-plans");
    await checkbox.setChecked(enabled);
    await saveSettings(page, "Save Console Configuration");
    await expect(checkbox).toHaveAttribute("aria-checked", String(enabled));
  }

  try {
    await api(base, admin, "PUT", settingsPath, 200, {
      ...(!settings.base_currency ? { commerce: { revision: settings.revision, base_currency: "CNY", sync_fx: false } } : {}),
      paymux: { enabled: true, endpoint: checkout.endpoint, secret: randomUUID() },
      console_config: { portal_modules: { plans: true, billing: true, overview: true }, footer_links: {} },
    });
    paymuxChanged = true;
    const seededPlan = await api<{ id: string; revision: number }>(base, admin, "POST", "/api/v1/admin/plans", 201, plan);
    planId = seededPlan.id;
    announcementId = await seedAnnouncement(base, admin, "M13 public notice", "Shared between the public site and Portal");
    const buyer = await seedUniqueUser(base, admin, "m13-plans");
    const session = await loginForSession(base, buyer.email, buyer.password, "M13 Playwright buyer");
    const voucher = await api<{ codes: string[] }>(base, admin, "POST", "/api/v1/admin/redeem-batches", 201, {
      kind: "wallet", code_count: 1, amount_micro: 2_000_000,
    });

    await useSession(page, base, admin);
    await useSession(customer, base, session);
    await customer.goto("/");
    const mobile = testInfo.project.name.endsWith("-mobile");
    if (mobile) {
      await customer.getByRole("button", { name: "Open navigation menu" }).click();
      await expect(customer.getByRole("dialog").getByRole("link", { name: "Dashboard", exact: true })).toBeVisible();
      await customer.keyboard.press("Escape");
    } else {
      await expect(customer.getByTestId("storefront-topbar").getByRole("link", { name: "Dashboard", exact: true })).toBeVisible();
    }
    const notice = customer.getByTestId("storefront-announcement");
    await expect(notice).toHaveJSProperty("offsetHeight", 40);
    await expect(notice).toContainText("M13 public notice");
    await customer.getByTestId("storefront-dismiss-announcement").click();
    await expect(notice).toHaveCount(0);
    await customer.goto("/portal");
    await customer.getByTestId("portal-notification-bell").click();
    const notifications = customer.getByTestId("portal-notification-popover");
    const readNotice = notifications.getByRole("listitem").filter({ hasText: "M13 public notice" });
    await expect(readNotice.getByText("Read", { exact: true })).toBeVisible();
    await customer.keyboard.press("Escape");
    await expect(notifications).toBeHidden();
    await expect(customer.getByTestId("portal-announcements").getByText("M13 public notice")).toHaveCount(0);
    await expect(customer.locator("main").getByText("ACTIVE PLAN", { exact: true })).toBeVisible();
    await customer.goto("/docs/plans?theme=light");
    await expect(customer).toHaveURL(/\/portal\/billing\?theme=light$/);
    await expect(customer.getByTestId("portal-plan-card").filter({ hasText: plan.name })).toBeVisible();
    await expect(customer.getByText("Subscription History", { exact: true })).toBeVisible();

    await page.goto(consolePath);
    await expect(page.getByTestId("console-module-plans")).toBeChecked();
    await setPlans(false);
    const plans = await customer.request.get("/api/v1/public/plans");
    expect(plans.status()).toBe(200);
    expect(await plans.json()).toMatchObject({ plans_enabled: false, data: [] });
    const blocked = await api<{ error: { code: string } }>(base, session, "POST", "/api/v1/portal/orders", 403, {
      kind: "plan", plan_id: planId,
    });
    expect(blocked.error.code).toBe("plans_disabled");
    await customer.goto("/docs/plans?theme=light");
    await expect(customer).toHaveURL(/\/models\?theme=light$/);
    await customer.goto("/portal");
    await expect(customer.locator("main").getByRole("heading", { name: "Overview", exact: true })).toBeVisible();
    await expect(customer.locator("main").getByText("ACTIVE PLAN", { exact: true })).toHaveCount(0);
    await expect(customer.getByText("No active plan", { exact: true })).toHaveCount(0);
    await customer.goto("/portal/billing");
    await expect(customer.getByTestId("portal-topup-submit")).toBeVisible();
    await expect(customer.getByTestId("portal-plan-card")).toHaveCount(0);
    await expect(customer.getByText("Subscription History", { exact: true })).toHaveCount(0);
    const baseCurrency = settings.base_currency || "CNY";
    const wallet = async () => (await (await customer.request.get("/api/v1/portal/overview")).json()).balance_micro_exact;
    const originalBalance = await wallet();
    await customer.route("**/api/v1/public/display-currency", async (route) => {
      const response = await route.fetch();
      const identity = await response.json();
      await route.fulfill({ response, json: { ...identity, fx: {
        rate_ppm: "7200000", quoted_at: "2025-01-01T00:00:00Z", source: "fixture", stale: true,
      } } });
    });
    await customer.reload();
    const toggle = customer.getByRole("button", { name: "Switch display currency" });
    await expect(toggle).toHaveAttribute("title", /fixture.*Stale exchange rate/);
    await customer.locator("#portal-topup-input").fill("12");
    await toggle.click();
    await expect(toggle).toHaveAttribute("title", new RegExp(baseCurrency === "CNY" ? "^USD" : "^CNY"));
    await expect(customer.locator("#portal-topup-input")).toHaveValue("12");
    await expect(customer.getByTestId("portal-online-topup")).toContainText(baseCurrency);
    expect(await wallet()).toEqual(originalBalance);
    await customer.getByTestId("portal-topup-submit").click();
    await expect(customer.getByTestId("portal-billing-status")).toContainText("Order created");
    expect(checkout.requests).toMatchObject([{ currency: baseCurrency, amount_micro: 12_000_000, subject: "Account Wallet Top-up" }]);
    expect(await wallet()).toEqual(originalBalance);
    await toggle.click();
    await customer.unroute("**/api/v1/public/display-currency");
    await api(base, admin, "PUT", settingsPath, 200, { paymux: { currency_units: { [baseCurrency]: 10_000 } } });
    await customer.reload();
    await expect(customer.getByRole("button", { name: baseCurrency, exact: true })).toBeVisible();
    await customer.locator("#portal-topup-input").fill("12.34");
    await customer.getByTestId("portal-topup-submit").click();
    const confirmation = customer.getByRole("dialog");
    await expect(confirmation).toContainText("12.34");
    await expect(confirmation).toContainText("Wallet credit");
    await expect(confirmation).toContainText("Quote expires");
    expect(checkout.requests).toHaveLength(1);
    await confirmation.getByRole("button", { name: "Confirm payment" }).click();
    await expect(customer.getByTestId("portal-billing-status")).toContainText("Order created");
    expect(checkout.requests[1]).toMatchObject({ currency: baseCurrency, amount_micro: 12_340_000 });
    expect(await wallet()).toEqual(originalBalance);
    await customer.locator("#portal-redeem-input").fill(voucher.codes[0]);
    await customer.getByTestId("portal-redeem-btn").click();
    await expect(customer.getByTestId("portal-billing-status")).toContainText("Redeemed into wallet");

    const orderHistory = customer.getByTestId("portal-order-history");
    await expect(orderHistory.getByRole("link", { name: "Open Checkout" })).toHaveCount(2);
    for (const entry of checkout.requests) {
      const link = orderHistory.getByRole("link", { name: "Open Checkout" }).and(customer.locator('a[href$="/' + entry.order_id + '"]'));
      await expect(link).toBeVisible();
    }
    await api(base, admin, "PUT", settingsPath, 200, { paymux: { enabled: false } });
    await customer.reload();
    await expect(orderHistory.getByRole("row").filter({ hasText: "Top-up" })).toHaveCount(2);
    await expect(orderHistory.getByRole("link", { name: "Open Checkout" })).toHaveCount(0);
    await expect(customer.getByTestId("portal-online-topup")).toHaveCount(0);

    await api(base, admin, "POST", "/api/v1/admin/users/" + buyer.id + "/subscriptions", 201, { plan_id: planId });
    await customer.reload();
    await expect(customer.locator("main").getByText(/Expires/).first()).toBeVisible();
    await expect(customer.locator("main").getByText(/5H/).first()).toBeVisible();
    await expect(customer.getByTestId("portal-plan-card")).toHaveCount(0);
    await setPlans(true);
    await customer.reload();
    await expect(customer.getByTestId("portal-plan-card").filter({ hasText: plan.name })).toBeVisible();
    await expect(customer.getByText("Subscription History", { exact: true })).toBeVisible();
    await assertNoHorizontalOverflow(customer);

    const links = [
      ["Terms of Service", "terms"], ["Privacy Policy", "privacy"], ["Support", "support"], ["Community", "community"],
    ] as const;
    for (const [name, id] of links) await page.getByLabel(name + " URL", { exact: true }).fill(`${base}/health?ref=${id}`);
    await saveSettings(page, "Save Footer Links");
    await customer.goto("/");
    const footer = customer.getByTestId("storefront-footer");
    for (const [name, id] of links) {
      const link = footer.getByRole("link", { name, exact: true });
      const href = `${base}/health?ref=${id}`;
      await expect(link).toHaveAttribute("href", href);
      expect((await customer.request.get(href)).status()).toBe(200);
      await page.getByLabel(name + " URL", { exact: true }).clear();
    }
    await saveSettings(page, "Save Footer Links");
    const publicConfig = customer.waitForResponse((res) =>
      new URL(res.url()).pathname === "/api/v1/public/console-config" && res.ok());
    await customer.reload();
    expect((await (await publicConfig).json()).footer_links).toEqual({});
    await expect(footer.getByTestId("agpl-attribution")).toBeVisible();
    for (const [name] of links) await expect(footer.getByRole("link", { name, exact: true })).toHaveCount(0);
    await assertNoHorizontalOverflow(customer);
    await assertNoHorizontalOverflow(page);
    expect([...adminErrors, ...customerErrors]).toEqual([]);

    await api(base, admin, "PUT", "/api/v1/admin/plans/" + planId, 200, {
      ...plan, revision: seededPlan.revision, enabled: false,
    });
    planId = "";
  } finally {
    await Promise.allSettled([
      checkout.close(),
      customerContext.close(),
      restoreConsoleConfig(base, snapshot),
      ...(announcementId ? [deleteAnnouncement(base, announcementId)] : []),
      ...(paymuxChanged ? [api(base, admin, "PUT", settingsPath, 200, {
        paymux: { enabled: paymux.enabled, endpoint: paymux.endpoint, secret: "", currency_units: {} },
      })] : []),
      ...(planId ? [api(base, admin, "PUT", "/api/v1/admin/plans/" + planId, 200, {
        ...plan, revision: 1, enabled: false,
      })] : []),
    ]).then((results) => {
      const failures = results.flatMap((result) => result.status === "rejected" ? [result.reason] : []);
      if (failures.length) throw new AggregateError(failures, "M13 fixture cleanup failed");
    });
  }
});
