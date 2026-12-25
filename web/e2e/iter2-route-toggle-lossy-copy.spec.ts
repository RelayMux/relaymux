import { expect, test, type Locator } from "@playwright/test";
import { uniqueToken, useAdminSession } from "./m6-developer-fixtures";

for (const { theme, locale, enabled, disabled, lossy, availability, close, edit } of [
  {
    theme: "light", locale: "en", enabled: "Enabled", disabled: "Disabled", lossy: "Allow lossy failover",
    availability: "Route availability", close: "Close drawer", edit: "Edit route",
  },
  {
    theme: "dark", locale: "zh-CN", enabled: "已启用", disabled: "已停用", lossy: "允许亏损兜底",
    availability: "路由启停", close: "关闭抽屉", edit: "编辑路由",
  },
]) {
  test(`route toggle and lossy failover help · ${theme} · ${locale}`, async ({ page, baseURL }) => {
    const headers = await useAdminSession(page, baseURL!);
    const admin = "/api/v1/admin";
    const write = async (path: string, data: unknown, method = "POST") => {
      const response = await page.request.fetch(`${admin}/${path}`, { method, headers, data });
      expect(response.ok(), `${method} ${path}: ${response.status()} ${await response.text()}`).toBeTruthy();
      return response.json();
    };
    const { settings } = await (await page.request.get(`${admin}/settings`)).json();
    const currency = settings.revision ? settings.base_currency : "CNY";
    if (!settings.revision) {
      await write("settings", { revision: 0, base_currency: currency, margin_floor_bps: 0, sync_fx: false }, "PUT");
    }

    const model = uniqueToken("iter2-toggle");
    const { id: provider } = await write("providers", {
      name: model, protocol_type: "openai_chat", base_url: "http://127.0.0.1:1/v1", enabled: true,
    });
    const errors: string[] = [];
    page.on("pageerror", (err) => errors.push(err.message));
    try {
      await write("models", { id: model, modality: "llm", billing_mode: "per_call", fixed_micro: 5000, enabled: true });
      const cost = JSON.stringify({ v: 1, currency, items: [{ meter: "calls", basis: 1, tiers: [{ price_micro: 1000 }] }] });
      const upstream = "fixture-upstream";
      const route = await write(`models/${model}/routes`, {
        provider_id: provider, upstream_model: upstream, enabled: true, cost_spec_json: cost,
      });
      const routePath = `${admin}/routes/${route.id}`;
      const togglePath = `${routePath}/enabled`;
      const toggleURL = `${baseURL}${togglePath}`;
      let patchCount = 0;
      page.on("request", (request) => {
        if (request.method() === "PATCH" && request.url() === toggleURL) patchCount++;
      });
      const patchResponse = () => page.waitForResponse((response) => response.url() === toggleURL && response.request().method() === "PATCH");
      const inspector = page.getByRole("dialog").first();
      const drawer = page.getByRole("dialog").last();
      const openInspector = async () => {
        await page.locator("#models-filter-query").fill(model);
        await page.getByTestId("manage-model-routes").click();
      };
      const checkLossyCopy = async () => {
        const checkbox = drawer.getByRole("checkbox", { name: lossy, exact: true });
        await expect(checkbox).toBeVisible();
        await expect(checkbox).not.toBeChecked();
        const help = drawer.locator("#route-lossy-help");
        await expect(help).toBeVisible();
        await expect(checkbox).toHaveAttribute("aria-describedby", "route-lossy-help");
        for (const text of locale === "en"
          ? ["no healthy route that meets the floor", "potentially at a loss", "who saved it in the audit log", "Clearing it before saving"]
          : ["达到毛利底线的健康线路都无法承接请求", "本次请求可能亏损", "审计日志会记录此次放行和操作人", "保存前取消勾选"]) {
          await expect(help).toContainText(text);
        }
        await checkbox.click();
        await expect(checkbox).toBeChecked();
        await checkbox.click();
        await expect(checkbox).not.toBeChecked();
        await expect(help).toBeVisible();
      };
      const checkRow = async (row: Locator, checked: boolean) => {
        await expect(row.getByRole("switch")).toHaveAttribute("aria-checked", String(checked));
        await expect(row.getByText(checked ? enabled : disabled, { exact: true })).toBeVisible();
        await expect(row.getByRole("switch")).toHaveAttribute("aria-disabled", "false");
      };

      await page.addInitScript((lang) => localStorage.setItem("relaymux_locale", lang), locale);
      await page.goto(`/admin/models?theme=${theme}`);
      await expect(page.locator("html")).toHaveAttribute("lang", locale);
      await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
      await openInspector();
      const row = inspector.getByRole("row").filter({ hasText: upstream });
      const toggle = row.getByRole("switch", { name: `${availability} · ${model} · ${upstream}` });
      await checkRow(row, true);

      await inspector.getByTestId("create-route").click();
      await expect(drawer.getByRole("checkbox", { name: enabled, exact: true })).toBeChecked();
      await checkLossyCopy();
      await drawer.getByRole("button", { name: close }).click();
      await expect(page.getByRole("dialog")).toHaveCount(1);

      let release: () => void = () => {};
      const held = new Promise<void>((resolve) => { release = resolve; });
      await page.route(toggleURL, async (request) => {
        await held;
        await request.continue();
      }, { times: 1 });
      const disable = patchResponse();
      try {
        await toggle.click();
        await expect(toggle).toHaveAttribute("aria-disabled", "true");
        await toggle.press("Space");
      } finally {
        release();
      }
      expect((await disable).ok()).toBeTruthy();
      await checkRow(row, false);
      expect(patchCount).toBe(1);

      await page.reload();
      await openInspector();
      await checkRow(row, false);
      await row.getByRole("button", { name: `${edit} ${route.id}` }).click();
      await expect(drawer.getByRole("checkbox", { name: enabled, exact: true })).not.toBeChecked();
      await checkLossyCopy();
      await drawer.getByRole("button", { name: close }).click();
      await expect(page.getByRole("dialog")).toHaveCount(1);

      const enable = patchResponse();
      await toggle.press("Space");
      expect((await enable).ok()).toBeTruthy();
      await checkRow(row, true);
      await page.reload();
      await openInspector();
      await checkRow(row, true);

      // Make a real concurrent edit via the existing full update API.
      const newUpstream = "updated-upstream";
      const edited = await write(`routes/${route.id}`, {
        cost_revision: route.cost_revision + 2, enabled: true, upstream_model: newUpstream,
        priority: route.priority, weight: 77, cost_spec_json: cost,
      }, "PUT");
      const conflict = patchResponse();
      await toggle.click();
      expect((await conflict).status()).toBe(409);
      await expect(inspector.getByRole("alert")).toContainText(locale === "en" ? "conflicted" : "冲突");
      const refreshed = inspector.getByRole("row").filter({ hasText: newUpstream });
      await checkRow(refreshed, true);

      await page.route(toggleURL, (request) => request.fulfill({
        status: 500, json: { error: { code: "internal_error", message: "Synthetic failure" } },
      }), { times: 1 });
      const failure = patchResponse();
      await refreshed.getByRole("switch").click();
      expect((await failure).status()).toBe(500);
      await expect(inspector.getByRole("alert")).toContainText("Synthetic failure");
      await checkRow(refreshed, true);

      const retry = patchResponse();
      await refreshed.getByRole("switch").press("Space");
      const retried = await retry;
      expect(retried.ok()).toBeTruthy();
      expect(retried.request().postDataJSON()).toEqual({ enabled: false, cost_revision: edited.cost_revision });
      await checkRow(refreshed, false);
      await refreshed.getByRole("button", { name: `${edit} ${route.id}` }).click();
      await expect(drawer.getByRole("checkbox", { name: enabled, exact: true })).not.toBeChecked();
      await expect(drawer.locator("#route-weight")).toHaveValue("77");
      const revision = edited.cost_revision + 1;
      await expect(drawer.getByRole("heading", { level: 2 })).toContainText(locale === "en" ? `(Rev ${revision})` : `（版本 ${revision}）`);
      await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);
      expect(errors).toEqual([]);
    } finally {
      for (const path of [`models/${model}`, `providers/${provider}`]) {
        const response = await page.request.delete(`${admin}/${path}`, { headers });
        expect(response.ok() || response.status() === 404, `Cleanup ${path}: ${response.status()}`).toBeTruthy();
      }
    }
  });
}
