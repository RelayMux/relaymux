import { expect, test, type Locator } from "@playwright/test";
import { uniqueToken, useAdminSession } from "./m6-developer-fixtures";

const tier = (price_micro: number, through = 0) => ({ price_micro, through });
const tokenRate = (meter: string, ...tiers: ReturnType<typeof tier>[]) => ({ meter, basis: 1_000_000, tiers });

async function expectRates(item: Locator, retail: string, cost: string) {
  await expect(item.getByTestId("admin-site-rate")).toHaveText(retail);
  await expect(item.getByTestId("admin-primary-rate")).toHaveText(cost);
}

for (const { theme, locale, details, primary, missing, noPrimary, switchCurrency, close, perSecond, range, cacheRead, cacheWrite, original } of [
  { theme: "light", locale: "en", details: "Price Details", primary: "Primary route", missing: "Not configured", noPrimary: "No primary route",
    switchCurrency: "Switch display currency", close: "Close drawer", perSecond: "/sec", range: "Tier range", cacheRead: "Cache read", cacheWrite: "Cache write", original: "Original currency" },
  { theme: "dark", locale: "zh-CN", details: "价格明细", primary: "主线路", missing: "未配置", noPrimary: "暂无主线路",
    switchCurrency: "切换显示币种", close: "关闭抽屉", perSecond: "/秒", range: "阶梯区间", cacheRead: "缓存读取", cacheWrite: "缓存写入", original: "采购原币" },
]) {
  test(`aligned model prices and route details · ${locale} · ${theme}`, async ({ page, baseURL }, testInfo) => {
    const headers = await useAdminSession(page, baseURL!);
    const admin = "/api/v1/admin";
    const create = async (path: string, data: unknown, method = "POST") => {
      const response = await page.request.fetch(`${admin}/${path}`, { method, headers, data });
      expect(response.ok(), `${method} ${path}: ${response.status()} ${await response.text()}`).toBeTruthy();
      return response.json();
    };
    const { settings } = await (await page.request.get(`${admin}/settings`)).json();
    if (!settings.revision) await create("settings", { revision: 0, base_currency: "CNY", margin_floor_bps: 0, sync_fx: false }, "PUT");
    else expect(settings.base_currency).toBe("CNY");
    const prefix = uniqueToken("iter3-prices");
    const modelId = `${prefix}-text`;
    const audioId = `${prefix}-audio`;
    const emptyId = `${prefix}-no-route`;
    const providerIds: string[] = [];
    const modelIds: string[] = [];
    const provider = async (name: string) => {
      const { id } = await create("providers", { name, protocol_type: "openai_chat", base_url: "http://127.0.0.1:1/v1", enabled: true });
      providerIds.push(id);
      return id;
    };
    const model = async (id: string, data: Record<string, unknown>) => {
      await create("models", { id, enabled: true, ...data });
      modelIds.push(id);
    };
    const route = (id: string, provider_id: string, upstream_model: string, priority: number, cost: object, enabled = true) =>
      create(`models/${id}/routes`, { provider_id, upstream_model, priority, weight: 42, cost_spec_json: JSON.stringify({ v: 1, ...cost }), enabled });
    const savedPricing = async () => {
      const { data } = await (await page.request.get(`${admin}/models`)).json();
      return {
        models: data.filter((entry: { id: string }) => modelIds.includes(entry.id)),
        routes: await Promise.all(modelIds.map(async (id) => {
          const { data: rows } = await (await page.request.get(`${admin}/models/${id}/routes`)).json();
          return rows.map((entry: { route: unknown }) => entry.route);
        })),
      };
    };

    try {
      const north = await provider(`${prefix}-North`);
      const south = await provider(`${prefix}-South`);
      const cache = [tokenRate("cache_read_tokens", tier(20_000, 32768), tier(30_000)),
        tokenRate("cache_write_5m_tokens", tier(80_000)), tokenRate("cache_write_1h_tokens", tier(90_000))];
      await model(modelId, { modality: "llm", billing_mode: "items", retail_spec_json: JSON.stringify({ v: 1, items: [
        tokenRate("input_tokens", tier(60_000)), tokenRate("output_tokens", tier(300_000)), tokenRate("reasoning_tokens", tier(350_000)), ...cache,
      ] }) });
      const input = tokenRate("input_tokens", tier(40_000));
      const output = tokenRate("output_tokens", tier(200_000));
      await route(modelId, south, "temporarily-disabled-upstream", 0, { currency: "CNY", items: [input, output] }, false);
      const chosen = await route(modelId, north, "north-text-upstream", 1, { currency: "CNY", items: [input, output,
        tokenRate("cache_read_tokens", tier(5_000, 65536), tier(7_000)), tokenRate("cache_write_5m_tokens", tier(0)),
        tokenRate("cache_write_1h_tokens", tier(50_000)),
      ] });
      const backup = await route(modelId, south, "south-text-upstream", 2, { currency: "CNY", bundle_points: 150, bundle_micro: 120_000,
        items: [tokenRate("input_tokens", tier(20_000_000)), tokenRate("output_tokens", tier(50_000_000))] });
      const audio = (voice: string, amount: number) => ({ meter: "audio_ms", basis: 1000, when: { voice }, tiers: [tier(amount)] });
      const specs = [{ voice: "studio" }, { voice: "standard" }];
      await model(audioId, { modality: "audio", billing_mode: "items", retail_spec_json: JSON.stringify({ v: 1, specs,
        items: [audio("studio", 600_000), audio("standard", 300_000)],
      }) });
      await route(audioId, north, "cross-currency-voice", 1, { currency: "USD", fixed_rate_ppm: 8_000_000, specs,
        items: [audio("studio", 40_000), audio("standard", 25_000)],
      });
      await model(emptyId, { modality: "image", billing_mode: "per_call", fixed_micro: 600_000 });
      const before = await savedPricing();
      const writes: string[] = [];
      page.on("request", (request) => {
        if (request.url().includes(`${admin}/models`) && request.method() !== "GET") writes.push(request.method());
      });
      await page.route("**/api/v1/public/display-currency", async (request) => {
        const response = await request.fetch();
        await request.fulfill({ response, json: { ...await response.json(), currency: "CNY",
          fx: { rate_ppm: "7200000", source: "Display fixture", quoted_at: "2026-12-20", stale: false },
        } });
      });
      await page.addInitScript((lang) => localStorage.setItem("relaymux_locale", lang), locale);
      await page.goto(`/admin/models?theme=${theme}`);
      await expect(page.locator("html")).toHaveAttribute("lang", locale);
      await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
      await page.locator("#models-filter-query").fill(prefix);
      const row = (id: string) => page.getByRole("row").filter({ has: page.getByText(id, { exact: true }) });
      const inputPrice = row(modelId).getByTestId("admin-price-input_tokens");
      const outputPrice = row(modelId).getByTestId("admin-price-output_tokens");
      const audioPrice = row(audioId).getByTestId("admin-price-audio_ms");
      await expectRates(inputPrice, "¥0.06", "¥0.04");
      await expectRates(outputPrice, "¥0.30", "¥0.20");
      await expectRates(audioPrice, "¥0.30–¥0.60", "≈ ¥0.18–≈ ¥0.288");
      await expect(audioPrice).toContainText(perSecond);
      await expect(audioPrice).toContainText(range);
      await expectRates(row(emptyId).getByTestId("admin-price-calls"), "¥0.60", noPrimary);

      const desktop = testInfo.project.name.endsWith("desktop");
      const expectNoHorizontalScroll = () => expect.poll(() => inputPrice.evaluate((element) => {
        const table = element.closest("table")!;
        const wrapper = table.parentElement!;
        return Math.max(wrapper.scrollWidth - wrapper.clientWidth, document.documentElement.scrollWidth - document.documentElement.clientWidth);
      })).toBe(0);
      if (desktop) {
        for (const width of [1280, 1440]) {
          await page.setViewportSize({ width, height: 900 });
          await expectNoHorizontalScroll();
          const bounds = async (item: Locator) => Promise.all([item.getByTestId("admin-site-rate").boundingBox(), item.getByTestId("admin-primary-rate").boundingBox()]);
          const [inSite, inCost] = await bounds(inputPrice);
          const [outSite, outCost] = await bounds(outputPrice);
          expect(inSite!.x).toBeLessThan(inCost!.x);
          expect(inSite!.x).toBe(outSite!.x);
          expect(inCost!.x).toBe(outCost!.x);
        }
        await page.setViewportSize({ width: 1280, height: 900 });
      }

      await page.getByTestId("admin-model-price-unit-1k").click();
      await expectRates(inputPrice, "¥0.00006", "¥0.00004");
      await expectRates(outputPrice, "¥0.00030", "¥0.00020");
      await expectRates(audioPrice, "¥0.30–¥0.60", "≈ ¥0.18–≈ ¥0.288");
      await page.getByRole("button", { name: switchCurrency, exact: true }).click();
      await expectRates(inputPrice, "≈ $0.00000833", "≈ $0.00000556");
      await expectRates(audioPrice, "≈ $0.0417–≈ $0.0833", "$0.025–$0.04");
      if (desktop) await expectNoHorizontalScroll();

      await row(audioId).getByRole("button", { name: details }).click();
      const drawer = page.getByRole("dialog", { name: details });
      await expect(drawer.getByTestId("admin-price-detail-unit-1k")).toHaveAttribute("aria-pressed", "true");
      const banner = drawer.getByTestId("admin-primary-route");
      await expect(banner).toContainText(`${original} USD`);
      await expect(banner).toContainText("8.00");
      await expect(banner).toContainText("42");
      await expect(drawer).toContainText("7.20");
      const audioDetail = drawer.getByTestId("admin-detail-audio_ms");
      await expect(audioDetail).toContainText("voice: studio");
      await expect(audioDetail).toContainText("voice: standard");
      await drawer.getByRole("button", { name: switchCurrency, exact: true }).click();
      await expect(audioDetail.getByTestId("admin-original-rate").first()).toHaveText("USD $0.04");
      await expect(audioDetail.getByTestId("admin-detail-cost")).toContainText("≈ ¥0.288");
      await drawer.getByTestId("admin-price-detail-unit-1m").click();
      await drawer.getByRole("button", { name: close }).click();
      await expectRates(inputPrice, "¥0.06", "¥0.04");
      await expectRates(outputPrice, "¥0.30", "¥0.20");

      await row(modelId).getByRole("button", { name: details }).click();
      await expect(banner).toContainText(chosen.id);
      await expect(banner).toContainText(`${prefix}-North`);
      await expect(banner).toContainText("north-text-upstream");
      const detail = (meter: string) => drawer.getByTestId(`admin-detail-${meter}`);
      await expect(detail("input_tokens").getByTestId("admin-detail-cost")).toHaveText("¥0.04");
      const read = detail("cache_read_tokens");
      await expect(read).toContainText(cacheRead);
      await expect(read.getByTestId("admin-detail-site")).toContainText("32,768");
      await expect(read.getByTestId("admin-detail-site")).toContainText("¥0.03");
      await expect(read.getByTestId("admin-detail-cost")).toContainText("65,536");
      await expect(read.getByTestId("admin-detail-cost")).toContainText("¥0.007");
      await expect(detail("reasoning_tokens").getByTestId("admin-detail-cost")).toHaveText(missing);
      await expect(detail("cache_write_5m_tokens")).toContainText(cacheWrite);
      await expect(detail("cache_write_5m_tokens").getByTestId("admin-detail-cost")).toHaveText("¥0.00");
      await expect(detail("cache_write_1h_tokens").getByTestId("admin-detail-cost")).toHaveText("¥0.05");
      const routes = drawer.getByTestId("admin-price-route");
      await expect(routes).toHaveCount(3);
      await expect(routes.filter({ hasText: chosen.id }).getByText(primary, { exact: true })).toBeVisible();
      const backupCard = routes.filter({ hasText: backup.id });
      await expect(backupCard).toContainText(`${prefix}-South`);
      await expect(backupCard).toContainText("south-text-upstream");
      await expect(backupCard).toContainText("¥0.016");
      await expect(backupCard.getByText(primary, { exact: true })).toHaveCount(0);
      await expect(routes.filter({ hasText: "temporarily-disabled-upstream" })).toContainText(locale === "en" ? "Disabled" : "已停用");
      await drawer.getByRole("button", { name: close }).click();
      await row(emptyId).getByRole("button", { name: details }).click();
      await expect(banner).toHaveText(noPrimary);
      await expect(detail("calls").getByTestId("admin-detail-cost")).toHaveText(noPrimary);
      expect(writes).toEqual([]);
      expect(await savedPricing()).toEqual(before);
    } finally {
      for (const path of [...modelIds.map((id) => `models/${id}`), ...providerIds.map((id) => `providers/${id}`)]) {
        const response = await page.request.delete(`${admin}/${path}`, { headers });
        expect(response.ok(), `Delete ${path}: ${response.status()}`).toBeTruthy();
      }
    }
  });
}
