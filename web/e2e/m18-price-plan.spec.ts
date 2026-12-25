import { expect, test } from "@playwright/test";
import {
  assertNoHorizontalOverflow, attachErrorCollector, getAdminSession, loginForSession, seedUniqueUser, uniqueToken, useAdminSession, useSession,
} from "./m6-developer-fixtures";
import { chooseSelectOption } from "./select";

for (const theme of ["light", "dark"]) {
  test("M18 USD proposal and fixed supplier simulation · " + theme, async ({ page, baseURL }) => {
    const headers = await useAdminSession(page, baseURL!);
    const admin = "/api/v1/admin/";
    const id = uniqueToken("m18-plan");
    const post = async (path: string, data: unknown, method = "POST") => {
      const res = await page.request.fetch(admin + path, { headers, data, method });
      expect(res.ok(), await res.text()).toBeTruthy();
      return res.json();
    };
    const { settings } = await (await page.request.get(admin + "settings")).json();
    const currency = settings.base_currency || "CNY";
    if (!settings.revision) await post("settings", { revision: 0, base_currency: currency, margin_floor_bps: 0, sync_fx: false }, "PUT");
    const { id: provider } = await post("providers", {
      name: id, protocol_type: "openai_chat", base_url: "http://127.0.0.1:1/v1", enabled: true,
    });
    const cost = (code: string) => JSON.stringify({ v: 1, currency: code, items: [{ meter: "calls", basis: 1, tiers: [{ price_micro: 1500 }] }] });
    const model = "models/" + id;
    const errors: string[] = [];
    page.on("pageerror", (error) => errors.push(error.message));
    page.on("console", (message) => { if (message.type() === "error") errors.push(message.text()); });
    try {
      await post("models", { id, display_name: id, modality: "llm", billing_mode: "per_call", fixed_micro: 5000, enabled: true, access_mode: "public" });
      await post(model + "/routes", { provider_id: provider, upstream_model: id, enabled: true, cost_spec_json: cost(currency) });
      await post("providers/" + provider + "/reference-contract", {
        revision: 0, contract: { mode: "custom", currency: "USD", custom: cost("USD") },
      }, "PUT");
      await page.goto("/admin/models?theme=" + theme);
      await page.locator("#models-filter-query").fill(id);
      await page.getByRole("row").filter({ has: page.getByText(id, { exact: true }) }).getByTestId("manage-model-routes").click();
      const drawer = page.getByRole("dialog").first();
      await drawer.getByText("USD pricing proposal", { exact: true }).click();
      await chooseSelectOption(page, drawer.getByRole("combobox", { name: "USD retail pricing mode" }), "USD retail price");
      await drawer.getByLabel("Fixed USD price schedule (JSON)").fill('{"v":1,"items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":10000}]}]}');
      await drawer.getByRole("checkbox", { name: "Use the supplier contract" }).check();
      await drawer.getByRole("button", { name: "Run Simulation" }).click();
      await expect(drawer.getByText("USD 0.01", { exact: true })).toBeVisible();
      await expect(drawer.getByText("USD 0.0015 · USD 0.0015")).toBeVisible();
      await drawer.getByLabel("Review reason").fill("USD test proposal");
      await drawer.getByRole("button", { name: "Save proposal" }).click();
      await expect(drawer.getByText("Saved proposal revision · 1")).toBeVisible();
      const current = await (await page.request.get(admin + model + "/reference-plans")).json();
      expect(current.content.retail.items[0].tiers[0].price_micro).toBe(10000);
      const { data } = await (await page.request.get(admin + "models")).json();
      expect(data.find((row: { id: string }) => row.id === id).fixed_micro).toBe(5000);
      expect(await page.evaluate(() => Boolean(Reflect.get(window, "__BRAND__")))).toBeTruthy();
      expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);
      expect(errors).toEqual([]);
    } finally {
      for (const path of [model, "providers/" + provider]) {
        const res = await page.request.delete(admin + path, { headers });
        expect(res.ok() || res.status() === 404).toBeTruthy();
      }
    }
  });

  test(`M18 portal savings and plans follow display currency while payment uses original currency · ${theme}`, async ({ page, baseURL }) => {
    const base = baseURL!;
    const user = await seedUniqueUser(base, await getAdminSession(base), "m18-portal-currency");
    const errors = attachErrorCollector(page);
    const quoteCurrencies: string[] = [];
    await page.route("**/api/v1/public/display-currency", (route) => route.fulfill({ json: {
      currency: "USD", generation: "2",
      fx: { rate_ppm: "7200000", source: "fixture", quoted_at: "2026-12-25T00:00:00Z", stale: false },
    } }));
    await page.route("**/api/v1/portal/overview", async (route) => {
      const response = await route.fetch();
      await route.fulfill({ response, json: { ...await response.json(), base_currency: "USD" } });
    });
    await page.route("**/api/v1/public/console-config", (route) => route.fulfill({ json: { online_checkout_enabled: true } }));
    const share = {
      model_id: "cache-saver", requests: 5, tokens: 900, charge_micro: 2_000_000, spend_share_bps: 6667,
      cache_read_tokens: 50, cache_write_tokens: 100, cache_savings_micro: 2_500_000,
    };
    await page.route((url) => url.pathname === "/api/v1/portal/analytics/models", (route) => route.fulfill({ json: {
      items: [share, { ...share, model_id: "cache-negative", charge_micro: 1_000_000, spend_share_bps: 3333, cache_savings_micro: -1_250_000 }],
      cache_savings_micro: 1_250_000,
    } }));
    await page.route("**/api/v1/portal/subscriptions", (route) => route.fulfill({ json: { data: [{
      id: "sub-fixture", plan_id: "plan-fixture", plan_revision: 1, plan_name: "Currency test plan", price_micro: 20_000_000,
      duration_days: 30, quota_5h_micro: 3_000_000, quota_7d_micro: 9_000_000, status: "active",
      starts_at: "2026-12-25T00:00:00Z", expires_at: "2027-01-24T00:00:00Z", model_scope: ["*"], wallet_opt_in: false,
    }] } }));
    await page.route("**/api/v1/portal/orders", (route) => route.fulfill({ json: { data: [{
      id: "order-fixture", kind: "topup", amount_micro: 123_450_000, currency: "CNY", status: "paid", created_at: "2026-12-25T00:00:00Z",
    }] } }));
    await page.route("**/api/v1/portal/orders/channels", (route) => route.fulfill({ json: { currency_units: { CNY: 10_000 } } }));
    await page.route("**/api/v1/portal/orders/quote", (route) => {
      quoteCurrencies.push(route.request().postDataJSON().currency);
      return route.fulfill({ json: {
        quote_id: "quote-fixture", kind: "topup", currency: "CNY", amount_micro: "72000000",
        settlement: { currency: "USD", amount_micro: "10000000", rate_ppm: "7200000", rate_source: "locked", expires_at: 1_800_000_000 },
      } });
    });

    await useSession(page, base, await loginForSession(base, user.email, user.password, "RelayMux Playwright currency"));
    await page.goto(`/portal/overview?theme=${theme}`, { waitUntil: "domcontentloaded" });
    const toggle = page.getByRole("button", { name: "Switch display currency" });
    await expect(toggle).toHaveAttribute("title", /^USD/);
    const shares = page.getByTestId("portal-model-shares");
    const saver = shares.getByRole("row").filter({ hasText: "cache-saver" });
    const negative = shares.getByRole("row").filter({ hasText: "cache-negative" });
    await expect(shares.getByText("+$1.25", { exact: true })).toBeVisible();
    await expect(saver.getByText("+$2.50", { exact: true })).toBeVisible();
    await expect(negative.getByText("-$1.25", { exact: true })).toBeVisible();
    await toggle.click();
    await expect(shares.getByText("≈ +¥9.00", { exact: true })).toBeVisible();
    await expect(saver.getByText("≈ +¥18.00", { exact: true })).toBeVisible();
    await expect(negative.getByText("≈ −¥9.00", { exact: true })).toBeVisible();
    await assertNoHorizontalOverflow(page);

    await page.goto(`/portal/billing?theme=${theme}`, { waitUntil: "domcontentloaded" });
    await expect(toggle).toHaveAttribute("title", /^CNY/);
    const plan = page.getByRole("row").filter({ hasText: "Currency test plan" });
    const order = page.getByTestId("portal-order-history").getByText("¥123.45", { exact: true });
    await expect(plan.getByText("≈ ¥144.00", { exact: true })).toBeVisible();
    await expect(plan.getByText("≈ ¥21.60 / ≈ ¥64.80", { exact: true })).toBeVisible();
    await expect(order).toBeVisible();
    async function checkPaymentQuote() {
      await page.locator("#portal-topup-input").fill("72");
      await page.getByTestId("portal-topup-submit").click();
      const quote = page.getByRole("dialog", { name: "Confirm payment" });
      await expect(quote.getByText("Amount ¥72", { exact: true })).toBeVisible();
      await expect(quote.getByText("Wallet credit $10", { exact: true })).toBeVisible();
      await assertNoHorizontalOverflow(page);
      await page.keyboard.press("Escape");
      await expect(quote).toBeHidden();
    }
    await checkPaymentQuote();
    await toggle.click();
    await expect(plan.getByText("$20.00", { exact: true })).toBeVisible();
    await expect(plan.getByText("$3.00 / $9.00", { exact: true })).toBeVisible();
    await expect(order).toBeVisible();
    await checkPaymentQuote();
    expect(quoteCurrencies).toEqual(["CNY", "CNY"]);
    expect(errors).toEqual([]);
  });
}
