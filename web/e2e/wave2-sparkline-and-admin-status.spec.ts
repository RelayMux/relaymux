import { expect, test, type Page } from "@playwright/test";
import {
  FAKE_MODEL_IDS,
  FAKE_MODELS,
  assertNoHorizontalOverflow,
  attachErrorCollector,
  useAdminSession,
} from "./m6-developer-fixtures";

const MIXED_SPARKLINE: Array<number | null> = Array.from({ length: 24 }, (_, idx) => {
  if (idx === 19) return 0;
  if (idx === 20) return 5000;
  if (idx === 21) return 9700;
  if (idx === 22) return 9950;
  if (idx === 23) return 10000;
  return null;
});

const MIXED_METRICS = [
  {
    id: FAKE_MODEL_IDS.llm,
    success_rate_bps: 8200, // overall <95% (danger) while individual buckets span all tones
    avg_latency_ms: 420,
    avg_tps: 42.5,
    sparkline_24h: MIXED_SPARKLINE,
  },
  {
    id: FAKE_MODEL_IDS.video,
    success_rate_bps: 9700,
    avg_latency_ms: 1800,
    avg_tps: 12.5,
    sparkline_24h: Array.from({ length: 24 }, (_, idx) => (idx < 22 ? null : 9700)),
  },
  {
    id: FAKE_MODEL_IDS.image,
    success_rate_bps: null,
    avg_latency_ms: null,
    avg_tps: null,
    sparkline_24h: [],
  },
];

async function installMixedSparklineRoutes(page: Page) {
  await page.route(
    (url) => url.pathname === "/api/v1/public/models",
    (route) => route.fulfill({ json: { base_currency: "CNY", data: FAKE_MODELS } }),
  );
  await page.route(
    (url) => url.pathname === "/api/v1/public/models/metrics",
    (route) => route.fulfill({ json: { data: MIXED_METRICS } }),
  );
  await page.route(
    (url) => url.pathname === "/api/v1/public/plans",
    (route) => route.fulfill({ json: { currency: "CNY", data: [] } }),
  );
}

for (const { theme, locale, lastHourText, noSamplesText, sixHoursAgoText } of [
  {
    theme: "light",
    locale: "en",
    lastHourText: "Last 1h",
    noSamplesText: "No samples",
    sixHoursAgoText: "6h ago",
  },
  {
    theme: "dark",
    locale: "zh-CN",
    lastHourText: "最近 1 小时",
    noSamplesText: "无样本",
    sixHoursAgoText: "6 小时前",
  },
]) {
  test(`Wave 2 MiniSparkline pure SVG, per-bucket colors, fixed scale, and readable tooltip · ${theme}`, async ({ page }, info) => {
    const isMobile = info.project.name.includes("mobile");
    const errors = attachErrorCollector(page);
    await installMixedSparklineRoutes(page);
    await page.addInitScript((lang) => localStorage.setItem("relaymux_locale", lang), locale);

    await page.goto(`/models?theme=${theme}`);
    await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
    await expect(page.locator("html")).toHaveAttribute("lang", locale);

    // (a) Cards view renders pure <svg> MiniSparkline with zero <canvas> inside docs-metrics-*.
    const llmMetrics = page.getByTestId(`docs-metrics-${FAKE_MODEL_IDS.llm}`);
    await expect(llmMetrics).toBeVisible();
    await expect(llmMetrics.locator("svg")).toHaveCount(1);
    await expect(llmMetrics.locator("canvas")).toHaveCount(0);
    await expect(page.locator('[data-testid^="docs-metrics-"] canvas')).toHaveCount(0);

    // (b) Independent per-bucket colors and proportional fixed 0..100% heights.
    const chartMetrics = await llmMetrics.evaluate((container) => {
      const readRect = (index: number) => {
        const el = container.querySelector(`rect[data-sparkline-bucket="${index}"]`);
        if (!el) return null;
        return {
          tone: el.getAttribute("data-tone"),
          height: Number(el.getAttribute("height")),
          fill: getComputedStyle(el).fill,
        };
      };
      return {
        empty: readRect(18),
        zero: readRect(19),
        half: readRect(20),
        warn: readRect(21),
        high: readRect(22),
        full: readRect(23),
      };
    });

    expect(chartMetrics.empty?.tone).toBe("empty");
    expect(chartMetrics.zero?.tone).toBe("danger");
    expect(chartMetrics.half?.tone).toBe("danger");
    expect(chartMetrics.warn?.tone).toBe("warning");
    expect(chartMetrics.high?.tone).toBe("healthy");
    expect(chartMetrics.full?.tone).toBe("healthy");

    // Distinct fills for healthy / warning / danger / empty buckets.
    const distinctFills = new Set([
      chartMetrics.empty?.fill,
      chartMetrics.zero?.fill,
      chartMetrics.warn?.fill,
      chartMetrics.full?.fill,
    ]);
    expect(distinctFills.size).toBe(4);

    // Proportional fixed 0..100% heights: 5000 bar height ~half of 10000 bar height.
    expect(chartMetrics.full!.height).toBeGreaterThan(0);
    const ratio = chartMetrics.half!.height / chartMetrics.full!.height;
    expect(ratio).toBeGreaterThan(0.45);
    expect(ratio).toBeLessThan(0.55);

    // (c) Hovering/tapping rightmost bucket shows readable time window & 100.0%, never bare '23' or '10000'.
    const sparkButtons = llmMetrics.locator('[data-chart="mini-sparkline"] button');
    await expect(sparkButtons).toHaveCount(24);
    const tooltip = page.getByRole("tooltip");

    if (isMobile) await sparkButtons.nth(23).tap();
    else await sparkButtons.nth(23).hover();
    await expect(tooltip).toBeVisible();
    await expect(tooltip).toContainText(lastHourText);
    await expect(tooltip).toContainText("100.0%");
    const fullText = (await tooltip.textContent()) ?? "";
    expect(fullText).not.toMatch(/\b10000\b/);
    expect(fullText).not.toMatch(/^23\b/);

    // Hovering/tapping null bucket (index 18 = 6h ago) shows No samples / 无样本.
    if (isMobile) await sparkButtons.nth(18).tap();
    else await sparkButtons.nth(18).hover();
    await expect(tooltip).toBeVisible();
    await expect(tooltip).toContainText(sixHoursAgoText);
    await expect(tooltip).toContainText(noSamplesText);

    if (!isMobile) {
      await page.mouse.move(2, 2);
      await expect(tooltip).toHaveCount(0);
    }

    // Also verify table view renders pure <svg> with zero <canvas>.
    await page.getByTestId("docs-view-table").click();
    const tableMetrics = page.getByTestId(`docs-metrics-${FAKE_MODEL_IDS.llm}`);
    await expect(tableMetrics).toBeVisible();
    await expect(tableMetrics.locator("svg")).toHaveCount(1);
    await expect(page.locator('[data-testid^="docs-metrics-"] canvas')).toHaveCount(0);

    await assertNoHorizontalOverflow(page);
    expect(errors, `Unexpected console/page errors: ${errors.join("; ")}`).toEqual([]);
  });

  test(`Wave 2 /admin/ops/status loads cleanly and resolves stuck incident · ${theme}`, async ({ page, baseURL }) => {
    const errors = attachErrorCollector(page);
    const base = baseURL!;
    await useAdminSession(page, base);
    await page.addInitScript((lang) => localStorage.setItem("relaymux_locale", lang), locale);

    const nowSec = Math.floor(Date.now() / 1000);
    let incidents = [
      {
        id: "inc-stuck-1",
        site: "127.0.0.1",
        component: "model:quiet-llm",
        state: "degraded",
        starts_at: nowSec - 7200,
        ends_at: 0,
      },
      {
        id: "inc-old-2",
        site: "127.0.0.1",
        component: "gateway",
        state: "outage",
        starts_at: nowSec - 10_800,
        ends_at: nowSec - 9000,
      },
    ];
    let resolveCalls = 0;

    await page.route(
      (url) => url.pathname === "/api/v1/admin/status/incidents",
      (route) => route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ incidents }) }),
    );
    await page.route(
      (url) => url.pathname === "/api/v1/admin/status/incidents/inc-stuck-1/resolve",
      async (route) => {
        if (route.request().method() !== "POST") {
          await route.fallback();
          return;
        }
        resolveCalls += 1;
        const resolved = { ...incidents[0], ends_at: nowSec };
        incidents = [resolved, incidents[1]];
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(resolved) });
      },
    );

    await page.goto(`/admin/ops/status?theme=${theme}`);
    await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
    await expect(page.locator("html")).toHaveAttribute("lang", locale);

    const resolveBtn = page.getByTestId("resolve-incident-inc-stuck-1");
    await expect(resolveBtn).toBeVisible({ timeout: 15_000 });
    await expect(page.getByText("model:quiet-llm")).toBeVisible();
    await assertNoHorizontalOverflow(page);

    const postPromise = page.waitForRequest(
      (req) => req.method() === "POST" && new URL(req.url()).pathname === "/api/v1/admin/status/incidents/inc-stuck-1/resolve",
    );
    await resolveBtn.click();
    await postPromise;

    expect(resolveCalls).toBe(1);
    await expect(page.getByRole("status").filter({ hasText: "inc-stuck-1" })).toBeVisible();
    await expect(resolveBtn).toHaveCount(0);
    await assertNoHorizontalOverflow(page);
    expect(errors, `Unexpected console/page errors: ${errors.join("; ")}`).toEqual([]);
  });
}
