import { expect, test, type Locator, type Page } from "@playwright/test";
import {
  assertNoHorizontalOverflow, getAdminSession, loginForSession, seedUniqueUser, useSession,
} from "./m6-developer-fixtures";

const input = (price: string) => ({ meter: "input_tokens", basis: "1000000", tiers: [{ through: "0", price_micro: price }] });
const output = (price: string) => ({ ...input(price), meter: "output_tokens" });
const official = {
  currency: "USD", source_name: "OpenAI", source_url: "https://developers.openai.com/api/docs/pricing",
  updated_at: "2026-12-20T00:00:00Z", items: [input("20000"), output("100000")],
};
const featured = {
  id: "catalog-featured", display_name: "Catalog Featured", modality: "llm", access_mode: "public", billing_mode: "per_token",
  input_micro_per_1m: 60_000, output_micro_per_1m: 300_000, fixed_micro: 0, retail_spec_json: "",
  site_pricing: { currency: "CNY", items: [input("60000"), output("300000")] }, official_reference: official,
};
const partial = { ...featured, id: "catalog-partial", display_name: "Catalog Partial", official_reference: { ...official, items: [official.items[0]] } };
const audio = {
  id: "catalog-audio", display_name: "Catalog Audio", modality: "audio", access_mode: "public", billing_mode: "items",
  input_micro_per_1m: 0, output_micro_per_1m: 0, fixed_micro: 0, retail_spec_json: "",
  site_pricing: { currency: "CNY", items: [{ meter: "audio_ms", basis: "1000", tiers: [{ through: "0", price_micro: "60000" }] }] },
};

function meter(scope: Locator, name: string) {
  return scope.locator(`[data-price-meter="${name}"]`);
}

async function assertRates(scope: Locator, inputSite: string, inputOfficial: string, outputSite: string, outputOfficial: string) {
  await expect(meter(scope, "input_tokens").getByTestId("catalog-site-amount")).toContainText(inputSite);
  await expect(meter(scope, "input_tokens").getByTestId("catalog-official-amount")).toContainText(inputOfficial);
  await expect(meter(scope, "output_tokens").getByTestId("catalog-site-amount")).toContainText(outputSite);
  await expect(meter(scope, "output_tokens").getByTestId("catalog-official-amount")).toContainText(outputOfficial);
}

function mockDisplayFX(page: Page, rate_ppm: string) {
  return page.route("**/api/v1/public/display-currency", (route) => route.fulfill({
    json: { currency: "CNY", fx: { rate_ppm, source: "Fixture FX", quoted_at: "2026-12-20", stale: false } },
  }));
}

function exactRates(scope: Locator) {
  return scope.locator('[data-testid="catalog-site-amount"], [data-testid="catalog-official-amount"]');
}

for (const { theme, lang, site, reference, exclusive, second, switchCurrency, close, compare } of [
  {
    theme: "light", lang: "en", site: "Site price", reference: "Official reference", exclusive: "Your rate", second: "per second",
    switchCurrency: "Switch display currency", close: "Close drawer", compare: "View comparison",
  },
  {
    theme: "dark", lang: "zh-CN", site: "本站售价", reference: "官方参考价", exclusive: "你的专属价", second: "每秒",
    switchCurrency: "切换显示币种", close: "关闭抽屉", compare: "查看对比",
  },
]) {
  test(`catalog price comparisons and account changes · ${theme}`, async ({ page, baseURL }) => {
    test.setTimeout(90_000);
    const base = baseURL!;
    const admin = await getAdminSession(base);
    const first = await seedUniqueUser(base, admin, "iter3-first");
    const secondUser = await seedUniqueUser(base, admin, "iter3-second");
    const firstSession = await loginForSession(base, first.email, first.password, "Pricing fixture A");
    const secondSession = await loginForSession(base, secondUser.email, secondUser.password, "Pricing fixture B");

    // The Go integration tests seed real verified bindings. These deterministic
    // prices exercise the browser against both real authenticated sessions.
    await page.route("**/api/v1/public/models", (route) => route.fulfill({
      json: { base_currency: "CNY", data: [featured, partial, audio] },
    }));
    await mockDisplayFX(page, "6000000");
    await page.route("**/api/v1/portal/models", async (route) => {
      const authenticated = await route.fetch();
      if (!authenticated.ok()) {
        await route.fulfill({ response: authenticated });
        return;
      }
      // WebKit strips HttpOnly Cookie headers from route.request().allHeaders(),
      // so inspect the browser context cookie jar after verifying real auth above.
      const cookies = await page.context().cookies(base);
      const price = cookies.some((c) => `${c.name}=${c.value}` === firstSession.cookie) ? "30000" : "45000";
      const personalized = { ...featured, exclusive_pricing: { currency: "CNY", items: [input(price)] } };
      await route.fulfill({ json: { base_currency: "CNY", tier_name: "Standard", data: [personalized, partial, audio].map((model) => ({ ...model, available: true })) } });
    });

    await page.addInitScript((locale) => localStorage.setItem("relaymux_locale", locale), lang);
    await page.goto(`/models?theme=${theme}`);
    await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
    const card = page.getByTestId("docs-model-card-catalog-featured");
    await assertRates(card, "¥0.06", "¥0.12", "¥0.30", "¥0.60");
    await expect(card.getByText(site, { exact: false })).toHaveCount(2);
    await expect(card.getByText(reference, { exact: false })).toHaveCount(2);

    const partialCard = page.getByTestId("docs-model-card-catalog-partial");
    await expect(meter(partialCard, "input_tokens").getByTestId("catalog-official-amount")).toContainText("¥0.12");
    await expect(meter(partialCard, "output_tokens").getByTestId("catalog-site-amount")).toContainText("¥0.30");
    await expect(meter(partialCard, "output_tokens").getByTestId("catalog-official-amount")).toHaveCount(0);
    const audioCard = page.getByTestId("docs-model-card-catalog-audio");
    await expect(audioCard.getByTestId("catalog-prices")).toContainText(second);
    await expect(audioCard.getByTestId("catalog-site-amount")).toHaveText("¥0.06");
    await expect(audioCard.getByTestId("catalog-official-amount")).toHaveCount(0);
    await expect(audioCard.locator("s, del")).toHaveCount(0);

    await page.getByTestId("docs-unit-1k").click();
    await assertRates(card, "¥0.00006", "¥0.00012", "¥0.00030", "¥0.00060");
    await card.getByTestId("docs-model-detail-catalog-featured").click();
    const drawer = page.getByTestId("docs-model-drawer");
    await assertRates(drawer, "¥0.00006", "¥0.00012", "¥0.00030", "¥0.00060");
    await expect(drawer.getByTestId("catalog-reference-source").getByRole("link", { name: "OpenAI" })).toHaveAttribute("href", official.source_url);
    await expect(drawer.locator("time")).toHaveAttribute("datetime", official.updated_at);
    await page.getByRole("button", { name: close }).click();

    await page.getByTestId("docs-view-table").click();
    const siteRow = page.getByRole("row").filter({ hasText: featured.id });
    await assertRates(siteRow, "¥0.00006", "¥0.00012", "¥0.00030", "¥0.00060");
    await page.getByTestId("docs-compare-model-catalog-featured").click();
    await page.getByTestId("docs-compare-model-catalog-partial").click();
    await page.getByTestId("docs-compare-bar").getByRole("button", { name: compare, exact: true }).click();
    const comparison = page.getByTestId("docs-compare-drawer").getByTestId("catalog-prices");
    await expect(comparison).toHaveCount(2);
    await assertRates(comparison.first(), "¥0.00006", "¥0.00012", "¥0.00030", "¥0.00060");
    await page.getByRole("button", { name: close }).click();

    const currencyButton = page.getByTestId("storefront-topbar").getByRole("button", { name: switchCurrency, exact: true });
    await currencyButton.click();
    await expect(exactRates(siteRow)).toHaveText(["≈ $0.00001", "$0.00002", "≈ $0.00005", "$0.00010"]);
    await currencyButton.click();
    await expect(exactRates(siteRow)).toHaveText(["¥0.00006", "≈ ¥0.00012", "¥0.00030", "≈ ¥0.00060"]);
    await page.getByTestId("docs-unit-1m").click();
    await expect(exactRates(siteRow)).toHaveText(["¥0.06", "≈ ¥0.12", "¥0.30", "≈ ¥0.60"]);

    await useSession(page, base, firstSession);
    await page.evaluate(() => window.dispatchEvent(new Event("focus")));
    await expect(meter(siteRow, "input_tokens")).toContainText(exclusive);
    await expect(meter(siteRow, "output_tokens")).toContainText(site);
    await assertRates(siteRow, "¥0.03", "¥0.12", "¥0.30", "¥0.60");
    await useSession(page, base, secondSession);
    await page.evaluate(() => window.dispatchEvent(new Event("focus")));
    await assertRates(siteRow, "¥0.045", "¥0.12", "¥0.30", "¥0.60");

    await page.goto(`/portal/models?theme=${theme}`);
    const portalCard = page.getByTestId("portal-model-card-catalog-featured");
    await assertRates(portalCard, "¥0.045", "¥0.12", "¥0.30", "¥0.60");
    await portalCard.getByTestId("portal-model-detail").click();
    const portalDrawer = page.getByTestId("portal-model-detail-drawer");
    await assertRates(portalDrawer, "¥0.045", "¥0.12", "¥0.30", "¥0.60");
    await expect(portalDrawer.getByTestId("catalog-reference-source")).toContainText("OpenAI");
    await page.getByRole("button", { name: close }).click();
    await page.getByTestId("portal-market-table").click();
    const portalRow = page.getByRole("row").filter({ hasText: featured.id });
    await assertRates(portalRow, "¥0.045", "¥0.12", "¥0.30", "¥0.60");
    await useSession(page, base, firstSession);
    await page.evaluate(() => window.dispatchEvent(new Event("focus")));
    await assertRates(portalCard, "¥0.03", "¥0.12", "¥0.30", "¥0.60");
    await assertNoHorizontalOverflow(page);

    await page.goto(`/models?theme=${theme}`);
    await assertRates(card, "¥0.03", "¥0.12", "¥0.30", "¥0.60");
    const logout = await page.request.post("/api/v1/auth/logout", { headers: { "X-CSRF-Token": firstSession.csrfToken } });
    expect(logout.ok()).toBeTruthy();
    await page.evaluate(() => window.dispatchEvent(new Event("focus")));
    await assertRates(card, "¥0.06", "¥0.12", "¥0.30", "¥0.60");
    await expect(card.getByText(exclusive, { exact: false })).toHaveCount(0);
  });

  test(`catalog formats repeating FX rates · ${theme}`, async ({ page }) => {
    const higher = {
      ...featured, id: "catalog-higher", display_name: "Catalog Higher", input_micro_per_1m: 12_000_000,
      site_pricing: { currency: "CNY", items: [input("12000000"), output("300000")] },
    };
    await page.route("**/api/v1/public/models", (route) => route.fulfill({
      json: { base_currency: "CNY", data: [featured, higher] },
    }));
    await mockDisplayFX(page, "7200000");
    await page.addInitScript((locale) => localStorage.setItem("relaymux_locale", locale), lang);
    await page.goto(`/models?theme=${theme}&view=table`);

    const row = page.getByRole("row").filter({ hasText: featured.id });
    const higherRow = page.getByRole("row").filter({ hasText: higher.id });
    const currencyButton = page.getByTestId("storefront-topbar").getByRole("button", { name: switchCurrency, exact: true });
    await expect(exactRates(row)).toHaveText(["¥0.06", "≈ ¥0.144", "¥0.30", "≈ ¥0.72"]);
    await currencyButton.click();
    await expect(exactRates(row)).toHaveText(["≈ $0.00833", "$0.02", "≈ $0.0417", "$0.10"]);
    await expect(meter(higherRow, "input_tokens").getByTestId("catalog-site-amount")).toHaveText("≈ $1.67");
    await page.getByTestId("docs-unit-1k").click();
    await expect(exactRates(row)).toHaveText(["≈ $0.00000833", "$0.00002", "≈ $0.0000417", "$0.00010"]);
    await currencyButton.click();
    await expect(exactRates(row)).toHaveText(["¥0.00006", "≈ ¥0.000144", "¥0.00030", "≈ ¥0.00072"]);
    await page.getByTestId("docs-unit-1m").click();
    await expect(exactRates(row)).toHaveText(["¥0.06", "≈ ¥0.144", "¥0.30", "≈ ¥0.72"]);
    await assertNoHorizontalOverflow(page);
  });
}
