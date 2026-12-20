import { expect, test } from "@playwright/test";
import { chooseSelectOption } from "./arco";
import { uniqueToken } from "./m6-developer-fixtures";

for (const theme of ["light", "dark"]) {
  test(`M10 model margins and structured route costs · ${theme}`, async ({ page, baseURL }) => {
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
