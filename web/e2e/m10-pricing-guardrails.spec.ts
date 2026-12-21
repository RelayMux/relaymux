import { expect, test, type APIResponse } from "@playwright/test";
import { chooseSelectOption } from "./select";
import { uniqueToken } from "./m6-developer-fixtures";

const pricingTest = test.extend<{
  cleanCatalog: (headers: Record<string, string>, paths: string[]) => void;
}>({
  cleanCatalog: async ({ page }, use) => {
    const cleanup: Array<() => Promise<APIResponse>> = [];
    try {
      await use((headers, paths) => {
        for (const path of paths) {
          cleanup.push(() => page.request.delete(`/api/v1/admin/${path}`, { headers }));
        }
      });
    } finally {
      for (const remove of cleanup) {
        const response = await remove();
        expect(response.ok() || response.status() === 404, `Cleanup ${response.url()} returned ${response.status()}`).toBeTruthy();
      }
    }
  },
});

for (const theme of ["light", "dark"]) {
  test(`M10 guardrails keyword import, configuration and test · ${theme}`, async ({ page }) => {
    const login = await page.request.post("/api/v1/auth/login", {
      data: {
        email: process.env.RELAYMUX_ADMIN_EMAIL || "admin@relaymux.test",
        password: process.env.RELAYMUX_ADMIN_PASSWORD || "AdminPass123!@#",
      },
    });
    expect(login.ok()).toBeTruthy();
    const { csrf_token } = await login.json();
    const headers = { "X-CSRF-Token": csrf_token };
    const settingsPath = "/api/v1/admin/settings";
    const rulesPath = "/api/v1/admin/guardrails/rules";
    const { guardrails } = await (await page.request.get(settingsPath)).json();
    const previous = {
      external_endpoints: guardrails.external_endpoints ?? [],
      external_stage: guardrails.external_stage,
      check_latest_user_only: guardrails.check_latest_user_only,
      cache_ttl_sec: guardrails.cache_ttl_sec,
    };
    const keyword = uniqueToken("m10-policy");
    const createdIds: string[] = [];
    const errors: string[] = [];
    page.on("pageerror", (error) => errors.push(error.message));
    page.on("console", (message) => {
      if (message.type() === "error") errors.push(message.text());
    });

    try {
      await page.goto(`/admin/guardrails?theme=${theme}`);
      await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
      expect(await page.evaluate(() => Boolean(Reflect.get(window, "__BRAND__")))).toBeTruthy();
      await expect(page.getByText("Content Guardrails Keyword Ruleset", { exact: true })).toBeVisible();
      const performance = page.getByTestId("guardrails-performance");
      await expect(performance).toContainText("In-Memory Keywords");
      await expect(performance).toContainText("Cache Hit Rate");
      await expect(performance).toContainText("Audits Dropped");

      await page.getByTestId("create-rule").click();
      const drawer = page.getByRole("dialog");
      await expect(drawer.locator("#rule-kind")).toHaveCount(0);
      await drawer.getByRole("button", { name: "Close drawer" }).click();

      await page.getByRole("button", { name: "Add Keywords in Bulk" }).click();
      await page.locator("#guardrails-batch-keywords").fill(`  ${keyword}  \n\n${keyword.toUpperCase()}`);
      const imported = page.waitForResponse((response) =>
        new URL(response.url()).pathname === `${rulesPath}/batch` && response.request().method() === "POST",
      );
      await page.getByRole("button", { name: "Import Keywords" }).click();
      const body = await (await imported).json() as { created_count: number; data: { id: string }[] };
      createdIds.push(...body.data.map(({ id }) => id));
      expect(body.created_count).toBe(1);
      await expect(page.getByText("Imported 1 keyword rules.")).toBeVisible();
      await expect(page.getByRole("row").filter({ hasText: keyword })).toHaveCount(1);

      await page.getByTestId("create-guardrails-endpoint").click();
      const endpointDrawer = page.getByRole("dialog");
      const backend = endpointDrawer.getByRole("combobox", { name: "Moderation Backend" });
      await chooseSelectOption(page, backend, "Custom Classifier");
      await chooseSelectOption(page, backend, "OpenAI-Compatible Chat Guard");
      await endpointDrawer.getByText("Block Controversial Verdicts", { exact: true }).click();
      await endpointDrawer.locator("#guardrails-endpoint-name").fill(`${keyword}-moderator`);
      await endpointDrawer.locator("#guardrails-endpoint-url").fill("http://127.0.0.1:1/moderation");
      await endpointDrawer.locator("#guardrails-endpoint-model").fill("fixture-chat-guard");
      await endpointDrawer.getByText("Enable Endpoint", { exact: true }).click();
      await endpointDrawer.getByTestId("save-guardrails-endpoint").click();
      await expect(endpointDrawer).toBeHidden();
      await expect(page.getByRole("row").filter({ has: page.getByText(`${keyword}-moderator`, { exact: true }) })).toContainText("OpenAI-Compatible Chat Guard");
      await chooseSelectOption(page, page.getByRole("combobox", { name: "Moderation Stage", exact: true }).first(), "Input and asynchronous output audit");
      await page.locator("#guardrails-cache-ttl").fill("0");
      await page.getByTestId("save-guardrails-btn").click();
      await expect(page.getByText("Guardrails configuration saved.", { exact: false })).toBeVisible();
      await expect(page.locator("#guardrails-cache-ttl")).toHaveValue("0");

      await page.locator("#guardrails-test-text").fill(keyword);
      await page.getByRole("button", { name: "Run Moderation Test" }).click();
      const result = page.getByTestId("guardrails-test-result");
      await expect(result).toContainText("Blocked");
      await expect(result).toContainText(/\d+\.\d{2} ms/);
      await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth))
        .toBeLessThanOrEqual(0);
      expect(errors).toEqual([]);
    } finally {
      for (const id of createdIds) {
        const deleted = await page.request.delete(`${rulesPath}/${id}`, { headers });
        expect(deleted.ok()).toBeTruthy();
      }
      const restored = await page.request.put(settingsPath, { headers, data: { guardrails: previous } });
      expect(restored.ok()).toBeTruthy();
    }
  });
}

for (const theme of ["light", "dark"]) {
  pricingTest(`M10 model margins and structured route costs · ${theme}`, async ({ page, baseURL, cleanCatalog }) => {
    const login = await page.request.post("/api/v1/auth/login", {
      data: {
        email: process.env.RELAYMUX_ADMIN_EMAIL || "admin@relaymux.test",
        password: process.env.RELAYMUX_ADMIN_PASSWORD || "AdminPass123!@#",
      },
    });
    expect(login.ok()).toBeTruthy();
    const { csrf_token } = await login.json();
    const headers = { "X-CSRF-Token": csrf_token };
    const write = async (path: string, data: unknown, method = "POST") => {
      const response = await page.request.fetch(`/api/v1/admin/${path}`, { method, headers, data });
      expect(response.ok(), `${path} returned ${response.status()}`).toBeTruthy();
      return response.json();
    };

    const { settings } = await (await page.request.get("/api/v1/admin/settings")).json();
    const currency = settings.revision ? settings.base_currency : "CNY";
    if (!settings.revision) {
      await write("settings", { revision: 0, base_currency: currency, margin_floor_bps: 0, sync_fx: false }, "PUT");
    }
    const symbol = currency === "CNY" ? "¥" : "$";
    const id = uniqueToken("m10");
    const embedId = `${id}-embedding`;
    const lossyId = `${id}-loss`;
    const { id: providerId } = await write("providers", {
      name: id, protocol_type: "openai_chat", base_url: "http://127.0.0.1:1/v1", enabled: true,
    });
    cleanCatalog(headers, [`models/${id}`, `models/${lossyId}`, `models/${embedId}`, `providers/${providerId}`]);
    const retail = { modality: "image", billing_mode: "per_call", fixed_micro: 5000, enabled: true };
    await write("models", { id, ...retail, access_mode: "public" });
    await write("models", { id: lossyId, ...retail, access_mode: "public" });
    await write("models", {
      id: embedId, modality: "embedding", billing_mode: "per_token", input_micro_per_1m: 1_200_000,
      access_mode: "whitelist_only", enabled: false,
    });
    const callCost = (price: number) => JSON.stringify({
      v: 1, currency, items: [{ meter: "calls", basis: 1, tiers: [{ price_micro: price }] }],
    });
    const route = await write(`models/${id}/routes`, {
      provider_id: providerId, upstream_model: id, enabled: true, cost_spec_json: callCost(1500),
    });
    await write(`models/${lossyId}/routes`, {
      provider_id: providerId, upstream_model: lossyId, enabled: true,
      allow_lossy_failover: true, cost_spec_json: callCost(6000),
    });

    const errors: string[] = [];
    page.on("pageerror", (error) => errors.push(error.message));
    page.on("console", (message) => {
      if (message.type() === "error") errors.push(message.text());
    });
    await page.goto(`/admin/models?theme=${theme}`);
    await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
    expect(await page.evaluate(() => Boolean(Reflect.get(window, "__BRAND__")))).toBeTruthy();
    await page.locator("#models-filter-query").fill(id);
    await expect(page.getByText("Primary Procurement Cost", { exact: true })).toBeVisible();
    await expect(page.getByText("Margin / Status", { exact: true })).toBeVisible();
    const row = (modelId: string) => page.getByRole("row").filter({ has: page.getByText(modelId, { exact: true }) });
    await expect(row(id)).toContainText(`${symbol}0.0050 / call`);
    await expect(row(id)).toContainText(`${symbol}0.0015 / call`);
    await expect(row(id).getByTestId("model-margin-status")).toHaveText("+70.0%");
    await expect(row(id)).toContainText("Public");
    await expect(row(id)).toContainText("Enabled");
    await expect(row(lossyId)).toContainText("Lossy -20.0%");
    await expect(row(lossyId)).toContainText("Audited Override");
    await expect(row(embedId)).toContainText(`${symbol}1.20 / 1M in`);
    await expect(row(embedId)).not.toContainText("1M out");
    await expect(row(embedId)).toContainText("Whitelist Only");
    await expect(row(embedId)).toContainText("Disabled");
    await expect(row(embedId)).toContainText("No Routes");
    const filter = page.getByRole("combobox", { name: "Margin Status" });
    await chooseSelectOption(page, filter, "Lossy");
    await expect(row(lossyId)).toBeVisible();
    await expect(row(id)).toHaveCount(0);
    await chooseSelectOption(page, filter, "Needs Setup");
    await expect(row(embedId)).toBeVisible();
    await expect(row(lossyId)).toHaveCount(0);
    await chooseSelectOption(page, filter, "Margin Status");

    await row(id).getByTestId("manage-model-routes").click();
    const inspector = page.getByRole("dialog").first();
    await inspector.getByRole("button", { name: `Edit route ${route.id}` }).click();
    const drawer = page.getByRole("dialog").last();
    const input = drawer.locator("#cost-builder-calls");
    const preview = drawer.getByTestId("route-margin-preview");
    const raw = drawer.locator("#route-cost-spec");
    await expect(input).toHaveValue("0.0015");
    await expect(drawer.locator("#cost-builder-images")).toBeVisible();
    await expect(drawer.locator("#cost-builder-output_tokens")).toHaveCount(0);
    await expect(raw).toBeHidden();
    await expect(drawer.getByRole("button", { name: "Apply to JSON" })).toHaveCount(0);
    await expect(preview).toContainText("+70.0%");
    await input.fill("0.0025");
    await expect(preview).toContainText("+50.0%");
    await drawer.getByText("Advanced: Tiered / Multi-Dimension Raw JSON", { exact: true }).click();
    await expect(raw).toBeVisible();
    await expect(raw).toHaveValue(callCost(2500));
    await raw.fill(callCost(2000));
    await expect(input).toHaveValue("0.002");
    await expect(preview).toContainText("+60.0%");

    const updated = page.waitForResponse((response) =>
      response.url() === `${baseURL}/api/v1/admin/routes/${route.id}` && response.request().method() === "PUT",
    );
    await drawer.getByRole("button", { name: "Update Route" }).click();
    expect((await updated).ok()).toBeTruthy();
    await expect(page.getByRole("dialog")).toHaveCount(1);
    await inspector.getByRole("button", { name: "Close drawer" }).click();
    await expect(row(id).getByTestId("model-margin-status")).toHaveText("+60.0%");

    const advancedJSON = JSON.stringify({
      v: 1,
      currency,
      specs: [{ size: "small" }],
      items: [{ meter: "input_tokens", basis: 1_000_000, when: { size: "small" }, tiers: [{ price_micro: 2000 }] }],
    });
    const advancedRoute = await write(`models/${embedId}/routes`, {
      provider_id: providerId, upstream_model: embedId, enabled: true, cost_spec_json: advancedJSON,
    });
    await row(embedId).getByTestId("manage-model-routes").click();
    await inspector.getByRole("button", { name: `Edit route ${advancedRoute.id}` }).click();
    await expect(raw).toBeVisible();
    await expect(raw).toHaveValue(advancedJSON);
    await expect(drawer.getByText("This configuration uses advanced pricing.", { exact: false })).toBeVisible();
    await expect(drawer.locator("#cost-builder-input_tokens")).toHaveCount(0);
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth))
      .toBeLessThanOrEqual(0);
    expect(errors).toEqual([]);
  });
}

pricingTest("M10.1 multimodal per-second tiered retail and mixed native/token routes", async ({ page, baseURL, cleanCatalog }) => {
  const login = await page.request.post("/api/v1/auth/login", {
    data: {
      email: process.env.RELAYMUX_ADMIN_EMAIL || "admin@relaymux.test",
      password: process.env.RELAYMUX_ADMIN_PASSWORD || "AdminPass123!@#",
    },
  });
  expect(login.ok()).toBeTruthy();
  const { csrf_token } = await login.json();
  const headers = { "X-CSRF-Token": csrf_token };
  const write = async (path: string, data: unknown, method = "POST") => {
    const response = await page.request.fetch(`/api/v1/admin/${path}`, { method, headers, data });
    expect(response.ok(), `${path} returned ${response.status()}`).toBeTruthy();
    return response.json();
  };
  const { settings } = await (await page.request.get("/api/v1/admin/settings")).json();
  const currency = settings.revision ? settings.base_currency : "CNY";
  if (!settings.revision) {
    await write("settings", { revision: 0, base_currency: currency, margin_floor_bps: 1000, sync_fx: false }, "PUT");
  }
  const symbol = currency === "CNY" ? "¥" : "$";
  const modelId = uniqueToken("m101-vid");
  const { id: providerId } = await write("providers", {
    name: `${modelId}-prov`, protocol_type: "openai_chat", base_url: "http://127.0.0.1:1/v1", enabled: true,
  });
  cleanCatalog(headers, [`models/${modelId}`, `providers/${providerId}`]);

  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("console", (message) => {
    if (message.type() === "error") errors.push(message.text());
  });

  await page.goto("/admin/models?theme=light");
  await page.getByTestId("create-model").click();
  const modelDrawer = page.getByRole("dialog");
  await modelDrawer.locator("#model-id").fill(modelId);
  await modelDrawer.locator("#model-display-name").fill("M10.1 Tiered Video");
  await chooseSelectOption(page, modelDrawer.getByRole("combobox", { name: "Modality" }), "Video");
  await expect(modelDrawer.locator("#model-unit-price")).toBeVisible();
  await modelDrawer.getByText("Price by resolution / quality tier", { exact: true }).click();
  await modelDrawer.getByRole("button", { name: "480p / 720p / 1080p" }).click();
  await expect(modelDrawer.locator("#model-tier-val-0")).toHaveValue("480p");
  await expect(modelDrawer.locator("#model-tier-price-2")).toHaveValue("0.95");
  const savedModel = page.waitForResponse((response) =>
    response.url() === `${baseURL}/api/v1/admin/models` && response.request().method() === "POST",
  );
  await modelDrawer.getByRole("button", { name: "Save Model" }).click();
  expect((await savedModel).ok()).toBeTruthy();

  await page.locator("#models-filter-query").fill(modelId);
  const row = page.getByRole("row").filter({ has: page.getByText(modelId, { exact: true }) });
  await expect(row).toContainText(`${symbol}0.25–${symbol}0.95 / s (3 tiers)`);

  await row.getByTestId("manage-model-routes").click();
  const inspector = page.getByRole("dialog").first();

  // Route 1: Native per-second supplier (zero token conversion).
  await inspector.getByTestId("create-route").click();
  let routeDrawer = page.getByRole("dialog").last();
  await routeDrawer.locator("#route-upstream-model").fill("native-sec-video");
  await routeDrawer.locator("#cost-builder-spec-480p").fill("0.15");
  await routeDrawer.locator("#cost-builder-spec-720p").fill("0.30");
  await routeDrawer.locator("#cost-builder-spec-1080p").fill("0.65");
  await expect(routeDrawer.getByTestId("route-margin-preview")).toContainText("+31.6%");
  const pub1 = page.waitForResponse((r) =>
    r.url() === `${baseURL}/api/v1/admin/models/${modelId}/routes` && r.request().method() === "POST",
  );
  await routeDrawer.getByRole("button", { name: "Publish Route" }).click();
  expect((await pub1).ok()).toBeTruthy();

  // Route 2: Cross-meter token-billed supplier (e.g. Seedance) on the SAME per-second video model.
  await inspector.getByTestId("create-route").click();
  routeDrawer = page.getByRole("dialog").last();
  await routeDrawer.locator("#route-upstream-model").fill("token-billed-video");
  await chooseSelectOption(page, routeDrawer.getByRole("combobox", { name: "Mode" }), "Token Metered (Cross-Unit)");
  await routeDrawer.locator("#cost-builder-output_tokens").fill("15");
  await routeDrawer.getByRole("button", { name: "Reference ceilings" }).click();
  await expect(routeDrawer.locator("#cost-builder-spec-cap-720p")).toHaveValue("22000");
  await expect(routeDrawer.getByTestId("route-margin-preview")).toContainText("+21.1%");
  const pub2 = page.waitForResponse((r) =>
    r.url() === `${baseURL}/api/v1/admin/models/${modelId}/routes` && r.request().method() === "POST",
  );
  await routeDrawer.getByRole("button", { name: "Publish Route" }).click();
  expect((await pub2).ok()).toBeTruthy();

  await inspector.getByRole("button", { name: "Close drawer" }).click();
  await expect(row.getByTestId("model-margin-status")).toHaveText("+21.1%");
  expect(errors).toEqual([]);
});
