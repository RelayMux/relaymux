import { expect, test, type Locator, type Page } from "@playwright/test";
import { grantClipboardAccess } from "./clipboard";
import {
  assertNoHorizontalOverflow,
  attachErrorCollector,
  getAdminSession,
  readClipboard,
  seedUniqueUser,
  signInViaUI,
  trackExternalRequests,
  useAdminSession,
} from "./m6-developer-fixtures";

const TEST_MODELS = [
  {
    id: "openai/gpt-4o",
    display_name: "GPT-4o",
    modality: "LLM",
    billing_mode: "tokens",
    input_micro_per_1m: 2_500_000,
    output_micro_per_1m: 10_000_000,
    fixed_micro: 0,
    access_mode: "public",
    available: true,
    enabled: true,
  },
  {
    id: "anthropic/claude-sonnet-4",
    display_name: "Claude Sonnet 4",
    modality: "LLM",
    billing_mode: "tokens",
    input_micro_per_1m: 3_000_000,
    output_micro_per_1m: 15_000_000,
    fixed_micro: 0,
    access_mode: "public",
    available: true,
    enabled: true,
  },
  {
    id: "deepseek/deepseek-r1",
    display_name: "DeepSeek R1",
    modality: "LLM",
    billing_mode: "tokens",
    input_micro_per_1m: 550_000,
    output_micro_per_1m: 2_190_000,
    fixed_micro: 0,
    access_mode: "public",
    available: true,
    enabled: true,
  },
  {
    id: "unknown-llm-x",
    display_name: "Custom",
    modality: "LLM",
    billing_mode: "tokens",
    input_micro_per_1m: 1_000_000,
    output_micro_per_1m: 2_000_000,
    fixed_micro: 0,
    access_mode: "public",
    available: true,
    enabled: true,
  },
];

async function installBrandIconCatalogRoutes(page: Page) {
  await page.route(
    (url) => url.pathname === "/api/v1/public/models",
    async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ base_currency: "USD", data: TEST_MODELS }),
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
          base_currency: "USD",
          tier_name: "Standard",
          data: TEST_MODELS,
        }),
      });
    },
  );
  await page.route(
    (url) => url.pathname === "/api/v1/public/models/metrics",
    async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ data: [] }),
      });
    },
  );
}

async function assertBrandIconsRendered(scope: Locator, minCount: number) {
  const icons = scope.locator("[data-brand-icon]");
  await expect.poll(() => icons.count()).toBeGreaterThanOrEqual(minCount);

  const report = await icons.evaluateAll((els) =>
    els.map((el) => {
      const rect = el.getBoundingClientRect();
      const hidden = el.getAttribute("aria-hidden");
      const mode = el.getAttribute("data-brand-mode");
      const iconId = el.getAttribute("data-brand-icon");
      const kind = el.getAttribute("data-brand-kind");
      const style = window.getComputedStyle(el);
      const isImg = el.tagName === "IMG";
      const img = isImg ? (el as HTMLImageElement) : null;
      return {
        kind,
        iconId,
        mode,
        hidden,
        width: rect.width,
        height: rect.height,
        complete: img ? img.complete : true,
        naturalWidth: img ? img.naturalWidth : 1,
        maskImage: style.maskImage || style.webkitMaskImage || "",
        text: (el.textContent || "").trim(),
      };
    }),
  );

  for (const item of report) {
    expect(item.hidden, `icon ${item.kind}:${item.iconId} must be aria-hidden`).toBe("true");
    expect(item.text, `icon ${item.kind}:${item.iconId} must contain no accessible text`).toBe("");
    expect(item.width, `icon ${item.kind}:${item.iconId} width > 0`).toBeGreaterThan(0);
    expect(item.height, `icon ${item.kind}:${item.iconId} height > 0`).toBeGreaterThan(0);
    if (item.mode === "color") {
      expect(item.complete, `color img ${item.iconId} loaded`).toBe(true);
      expect(item.naturalWidth, `color img ${item.iconId} naturalWidth > 0`).toBeGreaterThan(0);
    } else if (item.mode === "mask") {
      expect(item.maskImage, `mask icon ${item.iconId} has mask-image`).not.toBe("none");
      expect(item.maskImage, `mask icon ${item.iconId} mask-image non-empty`).not.toBe("");
    }
  }
}

const SCENARIOS = [
  { name: "desktop-light", projectSuffix: "-desktop", theme: "light" as const },
  { name: "desktop-dark", projectSuffix: "-desktop", theme: "dark" as const },
  { name: "mobile-light", projectSuffix: "-mobile", theme: "light" as const },
];

for (const scenario of SCENARIOS) {
  test(`unified brand icons across storefront, docs, portal & admin · ${scenario.name}`, async ({
    page,
    context,
    browserName,
    baseURL,
  }, info) => {
    test.skip(!info.project.name.endsWith(scenario.projectSuffix), `Runs only on ${scenario.projectSuffix}`);
    test.setTimeout(120_000);

    const base = baseURL!;
    const errors = attachErrorCollector(page);
    const externalRequests = trackExternalRequests(page);
    await grantClipboardAccess(context, browserName, base);
    await installBrandIconCatalogRoutes(page);

    // 1. Storefront home: ecosystem bar client icons + model preview vendor icons.
    await page.goto(`/?theme=${scenario.theme}`, { waitUntil: "networkidle" });
    await expect(page.locator("html")).toHaveAttribute("data-theme", scenario.theme);
    const ecosystem = page.getByTestId("storefront-ecosystem");
    await expect(ecosystem).toBeVisible();
    await assertBrandIconsRendered(ecosystem, 8);
    expect(await ecosystem.locator('[data-brand-kind="client"][data-brand-icon="claude-code"]').count()).toBe(1);
    expect(await ecosystem.locator('[data-brand-kind="client"][data-brand-icon="mcp"]').count()).toBe(1);
    await assertNoHorizontalOverflow(page);

    // Developer menu shows MCP client icon cleanly (desktop) or inside mobile drawer.
    const mobile = info.project.name.endsWith("-mobile");
    if (mobile) {
      await page.getByRole("button", { name: "Open navigation menu", exact: true }).click();
      const drawer = page.getByRole("dialog", { name: "Site navigation" });
      await drawer.locator("summary").filter({ hasText: "Developers" }).click();
      await assertBrandIconsRendered(drawer.locator('a[href="/docs#mcp"]'), 1);
      await page.getByRole("button", { name: "Close menu" }).click();
    } else {
      await page.getByRole("button", { name: "Developers", exact: true }).press("ArrowDown");
      const menu = page.getByRole("menu");
      await assertBrandIconsRendered(menu.locator('a[href="/docs#mcp"]'), 1);
      await page.keyboard.press("Escape");
    }

    // 2. Public catalog cards & table + row-height stability for fallback placeholder + drawer pure-text copy.
    await page.goto(`/models?theme=${scenario.theme}`, { waitUntil: "networkidle" });
    const catalog = page.locator("#catalog-table");
    await assertBrandIconsRendered(catalog, 4);
    expect(await catalog.locator('[data-brand-kind="vendor"][data-brand-icon="openai"]').count()).toBeGreaterThanOrEqual(1);
    expect(await catalog.locator('[data-brand-kind="vendor"][data-brand-icon="claude"]').count()).toBeGreaterThanOrEqual(1);
    expect(await catalog.locator('[data-brand-kind="vendor"][data-brand-icon="deepseek"]').count()).toBeGreaterThanOrEqual(1);
    expect(await catalog.locator('[data-brand-kind="vendor"][data-brand-icon="fallback"]').count()).toBeGreaterThanOrEqual(1);

    await catalog.getByTestId("docs-view-table").click();
    await expect(catalog.locator("tbody tr")).toHaveCount(4);
    await assertBrandIconsRendered(catalog.locator("tbody"), 4);

    // Verify mapped row and unmapped fallback row have identical height & icon size (zero jump).
    const mappedRow = catalog.locator("tbody tr").filter({ hasText: "openai/gpt-4o" });
    const fallbackRow = catalog.locator("tbody tr").filter({ hasText: "unknown-llm-x" });
    const mappedBox = await mappedRow.boundingBox();
    const fallbackBox = await fallbackRow.boundingBox();
    const mappedIconBox = await mappedRow.locator("[data-brand-icon]").first().boundingBox();
    const fallbackIconBox = await fallbackRow.locator("[data-brand-icon]").first().boundingBox();
    expect(mappedBox).not.toBeNull();
    expect(fallbackBox).not.toBeNull();
    expect(mappedIconBox).not.toBeNull();
    expect(fallbackIconBox).not.toBeNull();
    expect(Math.abs(mappedIconBox!.height - fallbackIconBox!.height)).toBeLessThanOrEqual(1);
    expect(Math.abs(mappedBox!.height - fallbackBox!.height)).toBeLessThanOrEqual(1);

    // Drawer: vendor icon present, copied model ID is 100% pure text.
    await catalog.getByTestId("docs-model-detail-openai/gpt-4o").click();
    const docsDrawer = page.getByTestId("docs-model-drawer");
    await expect(docsDrawer).toBeVisible();
    await assertBrandIconsRendered(docsDrawer, 1);
    expect(await docsDrawer.locator("code").first().textContent()).toBe("openai/gpt-4o");
    await docsDrawer.getByRole("button", { name: /Copy ID openai\/gpt-4o/ }).click();
    await expect.poll(() => readClipboard(page)).toBe("openai/gpt-4o");
    await page.getByRole("button", { name: "Close drawer" }).click();
    await expect(docsDrawer).toBeHidden();
    await assertNoHorizontalOverflow(page);

    // 3. Quickstart client quick config tabs & MCP discovery + pure-text code blocks.
    await page.goto(`/docs/quickstart?theme=${scenario.theme}`, { waitUntil: "networkidle" });
    const clientConfig = page.getByTestId("docs-client-quick-config");
    await assertBrandIconsRendered(clientConfig, 10);
    const codeText = await clientConfig.getByTestId("docs-client-template-claude-code").locator("code").textContent();
    expect(codeText).toContain("ANTHROPIC_BASE_URL=");
    expect(codeText).not.toContain("<svg");
    const mcpPanel = page.getByTestId("docs-mcp-discovery");
    await assertBrandIconsRendered(mcpPanel, 1);
    await assertNoHorizontalOverflow(page);

    // 4. Portal catalog + Playground model selector (pure accessible text) + Quick Connect.
    const admin = await getAdminSession(base);
    const user = await seedUniqueUser(base, admin, `icons-${scenario.name}`);
    await page.goto(`/portal/models?theme=${scenario.theme}`, { waitUntil: "networkidle" });
    await signInViaUI(page, user.email, user.password);
    const portalModels = page.getByTestId("portal-models-section");
    await expect(portalModels).toBeVisible({ timeout: 15_000 });
    await assertBrandIconsRendered(portalModels, 4);

    await page.goto(`/portal/playground?theme=${scenario.theme}`, { waitUntil: "networkidle" });
    const chatModelSelect = page.getByTestId("playground-chat-model");
    await expect(chatModelSelect).toBeVisible({ timeout: 15_000 });
    await assertBrandIconsRendered(chatModelSelect, 1);
    await expect(chatModelSelect).toHaveText("openai/gpt-4o");
    await chatModelSelect.click();
    const listbox = page.getByRole("listbox");
    await expect(listbox).toBeVisible();
    await assertBrandIconsRendered(listbox, 4);
    await expect(listbox.getByRole("option", { name: "anthropic/claude-sonnet-4", exact: true })).toBeVisible();
    await page.keyboard.press("Escape");
    await assertNoHorizontalOverflow(page);

    // 5. Admin models list & request logs (mocked rows so icons & fallback render cleanly).
    await page.route(
      (url) => url.pathname === "/api/v1/admin/models",
      async (route) => {
        if (route.request().method() === "GET") {
          await route.fulfill({
            status: 200,
            contentType: "application/json",
            body: JSON.stringify({
              data: TEST_MODELS.map((m) => ({
                ...m,
                routing_strategy: "priority_failover",
                sticky_enabled: false,
                retail_revision: 1,
                cache_read_micro_per_1m: 0,
                cache_write_micro_per_1m: 0,
                retail_spec_json: "",
                margin_summary: {
                  status: "cost_unknown",
                  route_count: 0,
                  has_lossy_override: false,
                },
              })),
            }),
          });
        } else {
          await route.continue();
        }
      },
    );
    await page.route(
      (url) => url.pathname === "/api/v1/admin/usage",
      async (route) => {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            days: 7,
            total: 2,
            limit: 50,
            offset: 0,
            summary: {
              by_session_source: [],
              requests: 2,
              errors: 0,
              input_tokens: 200,
              output_tokens: 100,
              charge_micro: 2000,
              avg_duration_ms: 500,
            },
            data: [
              {
                request_id: "req-icons-openai-1",
                user_id: "user-icons-1",
                model_id: "openai/gpt-4o",
                provider_id: "prov-1",
                status_code: 200,
                input_tokens: 100,
                output_tokens: 50,
                cached_input_tokens: 0,
                cache_write_tokens: 0,
                ttft_ms: 120,
                duration_ms: 500,
                charge_micro: 1000,
                currency: "USD",
                created_at: new Date().toISOString(),
              },
              {
                request_id: "req-icons-fallback-2",
                user_id: "user-icons-1",
                model_id: "unknown-llm-x",
                provider_id: "prov-1",
                status_code: 200,
                input_tokens: 100,
                output_tokens: 50,
                cached_input_tokens: 0,
                cache_write_tokens: 0,
                ttft_ms: 120,
                duration_ms: 500,
                charge_micro: 1000,
                currency: "USD",
                created_at: new Date().toISOString(),
              },
            ],
          }),
        });
      },
    );

    await context.clearCookies();
    await useAdminSession(page, base);
    await page.goto(`/admin/models?theme=${scenario.theme}`, { waitUntil: "networkidle" });
    const adminTable = page.locator("tbody");
    await expect(adminTable.locator("tr")).toHaveCount(4, { timeout: 15_000 });
    await assertBrandIconsRendered(adminTable, 4);
    await assertNoHorizontalOverflow(page);

    await page.goto(`/admin/logs?theme=${scenario.theme}`, { waitUntil: "networkidle" });
    const logsTable = page.locator("tbody");
    await expect(logsTable.locator("tr")).toHaveCount(2, { timeout: 15_000 });
    await assertBrandIconsRendered(logsTable, 2);
    const logMappedBox = await logsTable.locator("tr").filter({ hasText: "openai/gpt-4o" }).boundingBox();
    const logFallbackBox = await logsTable.locator("tr").filter({ hasText: "unknown-llm-x" }).boundingBox();
    expect(logMappedBox).not.toBeNull();
    expect(logFallbackBox).not.toBeNull();
    expect(Math.abs(logMappedBox!.height - logFallbackBox!.height)).toBeLessThanOrEqual(1);
    await assertNoHorizontalOverflow(page);

    expect(externalRequests, "zero external CDN requests").toEqual([]);
    expect(errors, "zero console/page errors").toEqual([]);
  });
}
