import { expect, test } from "@playwright/test";
import { uniqueToken, useAdminSession } from "./m6-developer-fixtures";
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
}
