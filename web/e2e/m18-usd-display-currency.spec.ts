import { expect, test, type Page } from "@playwright/test";
import {
  assertNoHorizontalOverflow,
  attachErrorCollector,
  getAdminSession,
  loginForSession,
  seedUniqueUser,
  useAdminSession,
  useSession,
} from "./m6-developer-fixtures";

const usdDisplayQuote = {
  currency: "USD",
  generation: "2",
  fx: {
    rate_ppm: "7200000",
    source: "fixture",
    quoted_at: "2026-12-26T00:00:00Z",
    stale: false,
  },
};

const usdModelId = "usd-cutover-fixture";
const usdModelPayload = {
  id: usdModelId,
  display_name: "USD Cutover Fixture",
  modality: "llm",
  billing_mode: "per_token",
  input_micro_per_1m: 2_000_000,
  output_micro_per_1m: 10_000_000,
  cache_read_micro_per_1m: 0,
  cache_write_micro_per_1m: 0,
  fixed_micro: 0,
  min_hold_micro: 1_000,
  enabled: true,
  access_mode: "public",
  site_pricing: {
    currency: "USD",
    items: [
      { meter: "input_tokens", basis: 1_000_000, tiers: [{ price_micro: 2_000_000 }] },
      { meter: "output_tokens", basis: 1_000_000, tiers: [{ price_micro: 10_000_000 }] },
    ],
  },
};

async function routeUSDDisplayCurrency(page: Page) {
  await page.route("**/api/v1/public/display-currency", (route) =>
    route.fulfill({ json: usdDisplayQuote }),
  );
}

const viewports = [
  { name: "desktop-light", width: 1440, height: 900, theme: "light" },
  { name: "desktop-dark", width: 1440, height: 900, theme: "dark" },
  { name: "mobile-light", width: 390, height: 844, theme: "light" },
  { name: "mobile-dark", width: 390, height: 844, theme: "dark" },
] as const;

for (const vp of viewports) {
  test(`M18 USD cutover display & FX toggle across docs, portal, and admin · ${vp.name}`, async ({ page, baseURL }) => {
    const base = baseURL!;
    const errors = attachErrorCollector(page);
    await page.setViewportSize({ width: vp.width, height: vp.height });
    await routeUSDDisplayCurrency(page);

    // 1. Public catalog (/models) defaults to USD ($), toggles to ≈ ¥..., and remembers preference across reload.
    await page.route("**/api/v1/public/models", (route) =>
      route.fulfill({ json: { base_currency: "USD", data: [usdModelPayload] } }),
    );
    await page.goto(`/models?view=table&theme=${vp.theme}`, { waitUntil: "domcontentloaded" });
    const docsToggle = page
      .getByTestId("storefront-topbar")
      .getByRole("button", { name: "Switch display currency" });
    await expect(docsToggle).toHaveAttribute("title", /^USD/);
    await expect(page.getByTestId("catalog-site-amount").filter({ hasText: "$2.00" }).first()).toBeVisible();
    await expect(page.getByTestId("catalog-site-amount").filter({ hasText: "$10.00" }).first()).toBeVisible();
    await assertNoHorizontalOverflow(page);

    await docsToggle.click();
    await expect(docsToggle).toHaveAttribute("title", /^CNY/);
    await expect(page.getByTestId("catalog-site-amount").filter({ hasText: "≈ ¥14.40" }).first()).toBeVisible();
    await expect(page.getByTestId("catalog-site-amount").filter({ hasText: "≈ ¥72.00" }).first()).toBeVisible();

    await page.reload({ waitUntil: "domcontentloaded" });
    await expect(docsToggle).toHaveAttribute("title", /^CNY/);
    await expect(page.getByTestId("catalog-site-amount").filter({ hasText: "≈ ¥14.40" }).first()).toBeVisible();

    await docsToggle.click();
    await expect(docsToggle).toHaveAttribute("title", /^USD/);
    await expect(page.getByTestId("catalog-site-amount").filter({ hasText: "$2.00" }).first()).toBeVisible();
    await assertNoHorizontalOverflow(page);

    // 2. Portal (/portal/overview) defaults to USD ($), toggles to ≈ ¥..., and persists preference.
    const user = await seedUniqueUser(base, await getAdminSession(base), `usd-disp-${vp.name}`);
    await page.route("**/api/v1/portal/overview", async (route) => {
      const response = await route.fetch();
      const body = await response.json();
      await route.fulfill({ response, json: { ...body, base_currency: "USD" } });
    });
    await page.route((url) => url.pathname === "/api/v1/portal/analytics/models", (route) =>
      route.fulfill({
        json: {
          items: [{
            model_id: usdModelId,
            requests: 4,
            tokens: 1_000,
            charge_micro: 2_000_000,
            spend_share_bps: 10_000,
            cache_read_tokens: 100,
            cache_write_tokens: 0,
            cache_savings_micro: 2_500_000,
          }],
          cache_savings_micro: 2_500_000,
        },
      }),
    );
    await useSession(page, base, await loginForSession(base, user.email, user.password, "RelayMux USD display E2E"));
    await page.goto(`/portal/overview?theme=${vp.theme}`, { waitUntil: "domcontentloaded" });
    const portalToggle = page.locator("header").getByRole("button", { name: "Switch display currency" }).first();
    await expect(portalToggle).toHaveAttribute("title", /^USD/);
    const shares = page.getByTestId("portal-model-shares");
    await expect(shares.getByText("+$2.50", { exact: true }).first()).toBeVisible();
    await assertNoHorizontalOverflow(page);

    await portalToggle.click();
    await expect(portalToggle).toHaveAttribute("title", /^CNY/);
    await expect(shares.getByText("≈ +¥18.00", { exact: true }).first()).toBeVisible();

    await page.reload({ waitUntil: "domcontentloaded" });
    await expect(portalToggle).toHaveAttribute("title", /^CNY/);
    await expect(shares.getByText("≈ +¥18.00", { exact: true }).first()).toBeVisible();

    await portalToggle.click();
    await expect(portalToggle).toHaveAttribute("title", /^USD/);
    await expect(shares.getByText("+$2.50", { exact: true }).first()).toBeVisible();

    // 3. Admin (/admin/dashboard and /admin/models) default to USD ($), convert live to ≈ ¥..., and persist preference.
    await useAdminSession(page, base);
    await page.route("**/api/v1/admin/dashboard", async (route) => {
      const response = await route.fetch();
      const body = await response.json();
      await route.fulfill({
        response,
        json: {
          ...body,
          base_currency: "USD",
          last_7d: { ...body.last_7d, revenue_micro: 10_000_000, cost_micro: 2_000_000 },
          last_24h: { ...body.last_24h, revenue_micro: 2_000_000, cost_micro: 500_000 },
        },
      });
    });
    await page.goto(`/admin/dashboard?theme=${vp.theme}`, { waitUntil: "domcontentloaded" });
    const adminToggle = page.locator("header").getByRole("button", { name: "Switch display currency" }).first();
    await expect(adminToggle).toHaveAttribute("title", /^USD/);
    await expect(page.getByText("$10.00", { exact: true }).first()).toBeVisible();
    await assertNoHorizontalOverflow(page);

    await adminToggle.click();
    await expect(adminToggle).toHaveAttribute("title", /^CNY/);
    await expect(page.getByText("≈ ¥72.00", { exact: true }).first()).toBeVisible();

    await page.route("**/api/v1/admin/settings", async (route) => {
      const response = await route.fetch();
      const body = await response.json();
      await route.fulfill({
        response,
        json: { ...body, settings: { ...body.settings, base_currency: "USD" } },
      });
    });
    await page.route("**/api/v1/admin/models", (route) =>
      route.fulfill({
        json: {
          data: [{
            ...usdModelPayload,
            retail_revision: 1,
            margin_summary: {
              primary_route_id: "route-usd-fixture",
              primary_cost_spec_json: JSON.stringify({
                v: 1,
                currency: "USD",
                items: [
                  { meter: "input_tokens", basis: 1_000_000, tiers: [{ price_micro: 1_000_000 }] },
                  { meter: "output_tokens", basis: 1_000_000, tiers: [{ price_micro: 5_000_000 }] },
                ],
              }),
            },
          }],
        },
      }),
    );
    await page.goto(`/admin/models?theme=${vp.theme}`, { waitUntil: "domcontentloaded" });
    await expect(adminToggle).toHaveAttribute("title", /^CNY/);
    const priceCell = page.getByTestId("admin-model-price").first();
    await expect(priceCell.getByText("CNY", { exact: true })).toBeVisible();
    await expect(priceCell.getByTestId("admin-site-rate").filter({ hasText: "≈ ¥14.40" })).toBeVisible();
    await expect(priceCell.getByTestId("admin-site-rate").filter({ hasText: "≈ ¥72.00" })).toBeVisible();
    await assertNoHorizontalOverflow(page);

    await adminToggle.click();
    await expect(adminToggle).toHaveAttribute("title", /^USD/);
    await expect(priceCell.getByText("USD", { exact: true })).toBeVisible();
    await expect(priceCell.getByTestId("admin-site-rate").filter({ hasText: "$2.00" })).toBeVisible();
    await expect(priceCell.getByTestId("admin-site-rate").filter({ hasText: "$10.00" })).toBeVisible();

    expect(errors).toEqual([]);
  });
}
