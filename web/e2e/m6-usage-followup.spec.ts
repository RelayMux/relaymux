import { expect, test, type Locator, type Page } from "@playwright/test";
import { chooseSelectOption } from "./arco";
import {
  ADMIN_EMAIL,
  ADMIN_PASS,
  adminLogin,
  apiRequestWithSession,
  attachErrorCollector,
  assertNoHorizontalOverflow,
  seedUniqueUser,
  signInViaUI,
} from "./m6-developer-fixtures";

interface Deferred<T> {
  promise: Promise<T>;
  resolve: (value: T | PromiseLike<T>) => void;
}

function createDeferred<T>(): Deferred<T> {
  let resolve!: (value: T | PromiseLike<T>) => void;
  const promise = new Promise<T>((res) => {
    resolve = res;
  });
  return { promise, resolve };
}

const TREND_FROM = "2026-12-16T00:00:00Z";
const TREND_UNTIL = "2026-12-16T02:00:00Z";
const TREND_BUCKETS = [
  {
    start: "2026-12-16T00:00:00Z",
    end: "2026-12-16T01:00:00Z",
    requests: 0,
    errors: 0,
    input_tokens: 0,
    output_tokens: 0,
    charge_micro: 0,
    cache_read_tokens: 0,
    cache_write_tokens: 0,
    cache_hit_bps: null,
    duration_p50_ms: null,
    duration_p95_ms: null,
    duration_samples: 0,
    ttft_p50_ms: null,
    ttft_p95_ms: null,
    ttft_samples: 0,
    output_tps: null,
    output_tps_samples: 0,
    async_requests: 0,
    async_errors: 0,
    async_duration_p95_ms: null,
  },
  {
    start: "2026-12-16T01:00:00Z",
    end: "2026-12-16T02:00:00Z",
    requests: 4,
    errors: 1,
    input_tokens: 200,
    output_tokens: 80,
    charge_micro: 12_500,
    cache_read_tokens: 0,
    cache_write_tokens: 0,
    cache_hit_bps: 0,
    duration_p50_ms: 0,
    duration_p95_ms: 0,
    duration_samples: 4,
    ttft_p50_ms: 0,
    ttft_p95_ms: 0,
    ttft_samples: 4,
    output_tps: 0,
    output_tps_samples: 1,
    async_requests: 1,
    async_errors: 1,
    async_duration_p95_ms: 0,
  },
];

const TREND_SUMMARY = {
  requests: 4,
  errors: 1,
  input_tokens: 200,
  output_tokens: 80,
  charge_micro: 12_500,
  cache_read_tokens: 0,
  cache_write_tokens: 0,
  cache_hit_bps: 0,
  duration_p50_ms: 0,
  duration_p95_ms: 0,
  duration_samples: 4,
  ttft_p50_ms: 0,
  ttft_p95_ms: 0,
  ttft_samples: 4,
  output_tps: 0,
  output_tps_samples: 1,
  async_requests: 1,
  async_errors: 1,
  async_duration_p95_ms: 0,
};

function usageTrendFixture(bucket: "hour" | "day" = "hour") {
  return {
    from: TREND_FROM,
    until: TREND_UNTIL,
    bucket,
    summary: TREND_SUMMARY,
    buckets: TREND_BUCKETS,
  };
}

function adminTelemetryFixture(bucket: "hour" | "day" = "hour") {
  return {
    total_requests: 4,
    success_rate_bps: 7500,
    total_tokens: 280,
    cache_read_tokens: 0,
    cache_write_tokens: 0,
    cache_hit_bps: 0,
    avg_rpm: 0.1,
    avg_tpm: 5,
    avg_latency_ms: 0,
    avg_ttft_ms: 0,
    avg_tps: 0,
    daily: [],
    top_models: [
      {
        model_id: "m6-llm-alpha",
        requests: 4,
        tokens: 280,
        charge_micro: 12_500,
        success_rate_bps: 7500,
        avg_latency_ms: 0,
      },
    ],
    top_users: [
      {
        user_id: "user-1",
        email: "m6-usage@relaymux.test",
        requests: 4,
        tokens: 280,
        charge_micro: 12_500,
      },
    ],
    trend: usageTrendFixture(bucket),
  };
}

async function assertTrendTabsAndSemantics(page: Page, charts: Locator) {
  await expect(charts).toBeVisible();
  const canvas = charts.locator("canvas").first();
  await expect(canvas).toBeVisible();
  const canvasBox = await canvas.boundingBox();
  expect(canvasBox).not.toBeNull();
  expect(canvasBox!.width).toBeGreaterThan(0);
  expect(canvasBox!.height).toBeGreaterThan(0);
  await expect(charts.getByTestId("usage-trend-tab-traffic")).toBeVisible();
  await expect(charts.getByTestId("usage-trend-tab-cache")).toBeVisible();
  await expect(charts.getByTestId("usage-trend-tab-performance")).toBeVisible();
  await expect(charts.getByTestId("usage-trend-tab-async")).toBeVisible();
  await expect(charts.getByRole("heading", { name: "Requests & Errors", exact: true })).toBeVisible();
  await expect(charts.getByRole("heading", { name: "Input / Output Tokens", exact: true })).toBeVisible();

  await charts.getByTestId("usage-trend-tab-cache").click();
  await expect(charts.getByRole("heading", { name: "Cache Read / Write Tokens", exact: true })).toBeVisible();
  await expect(charts.getByRole("heading", { name: "Cache Hit Rate", exact: true })).toBeVisible();

  const hitCard = charts.locator("section").filter({
    has: page.getByRole("heading", { name: "Cache Hit Rate", exact: true }),
  });
  const hitGroup = hitCard.getByRole("group", { name: "Interactive trend chart" });
  const hitTooltip = hitCard.getByRole("status");
  await hitGroup.focus();
  await hitGroup.press("Home");
  await expect(hitTooltip).toBeVisible();
  await expect(hitTooltip).toContainText("Cache Hit %");
  await expect(hitTooltip).toContainText("--");
  await hitGroup.press("End");
  await expect(hitTooltip).toContainText("0%");
  await expect(hitTooltip).not.toContainText("--");
  await hitGroup.press("Escape");
  await expect(hitTooltip).toBeHidden();

  const cacheTokensCard = charts.locator("section").filter({
    has: page.getByRole("heading", { name: "Cache Read / Write Tokens", exact: true }),
  });
  const cacheTokensGroup = cacheTokensCard.getByRole("group", { name: "Interactive trend chart" });
  const cacheTokensTooltip = cacheTokensCard.getByRole("status");
  await cacheTokensGroup.focus();
  await cacheTokensGroup.press("Home");
  await expect(cacheTokensTooltip).toBeVisible();
  await expect(cacheTokensTooltip).toContainText("Cache Read");
  await expect(cacheTokensTooltip).toContainText("0");
  await cacheTokensGroup.press("Escape");

  await charts.getByTestId("usage-trend-tab-performance").click();
  await expect(charts.getByRole("heading", { name: "Sync Duration P50 / P95", exact: true })).toBeVisible();
  await expect(charts.getByRole("heading", { name: "TTFT P50 / P95", exact: true })).toBeVisible();
  await expect(charts.getByRole("heading", { name: "Output Speed (Tok/s)", exact: true })).toBeVisible();

  await charts.getByTestId("usage-trend-tab-async").click();
  await expect(charts.getByRole("heading", { name: "Async Requests & Errors", exact: true })).toBeVisible();
  await expect(charts.getByRole("heading", { name: "Async Duration P95", exact: true })).toBeVisible();

  await charts.getByTestId("usage-trend-tab-traffic").click();
  await expect(charts.getByRole("heading", { name: "Requests & Errors", exact: true })).toBeVisible();
}

async function readMintedValue(locator: Locator): Promise<string> {
  return locator.evaluate((el) => {
    if (el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement) {
      return el.value.trim();
    }
    return (el.textContent ?? "").trim();
  });
}

async function selectedMintedValue(page: Page): Promise<string> {
  return page.evaluate(() => {
    const active = document.activeElement;
    if (active instanceof HTMLInputElement || active instanceof HTMLTextAreaElement) {
      return active.value.slice(active.selectionStart ?? 0, active.selectionEnd ?? 0);
    }
    return window.getSelection()?.toString() ?? "";
  });
}

async function assertManualSelectionWorks(page: Page, value: Locator, secret: string) {
  const tag = await value.evaluate((el) => el.tagName);
  if (tag === "INPUT" || tag === "TEXTAREA") {
    await value.focus();
    await value.evaluate((el) => {
      if (el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement) {
        el.select();
      }
    });
  } else {
    await value.evaluate((el) => {
      const range = document.createRange();
      range.selectNodeContents(el);
      const selection = window.getSelection();
      selection?.removeAllRanges();
      selection?.addRange(range);
    });
  }
  await expect.poll(async () => (await selectedMintedValue(page)) === secret).toBe(true);
}

function containsSecret(value: string, secret: string): boolean {
  return value.includes(secret);
}

test.describe("RelayMux M6 usage follow-up: minted key, usage controls, and trend semantics", () => {
  test("denied Clipboard rejects copy with aria fallback, manual selection, no storage, and closes", async ({
    page,
    baseURL,
  }) => {
    test.setTimeout(120_000);
    const base = baseURL!;
    const admin = await adminLogin(base, "M6 Usage Follow-up Clipboard Setup");
    const user = await seedUniqueUser(base, admin, "minted-denied");
    const errors = attachErrorCollector(page);

    await page.addInitScript(() => {
      const deny = () =>
        Promise.reject(new DOMException("Clipboard permission denied", "NotAllowedError"));
      try {
        Object.defineProperty(Navigator.prototype, "clipboard", {
          configurable: true,
          get: () => ({ writeText: deny, readText: deny }),
        });
      } catch {
        try {
          Object.defineProperty(navigator, "clipboard", {
            configurable: true,
            value: { writeText: deny, readText: deny },
          });
        } catch {
          // Clipboard API unavailable; the UI must still surface the failure fallback.
        }
      }
    });

    await page.goto("/portal/keys?theme=light", { waitUntil: "networkidle" });
    await signInViaUI(page, user.email, user.password);
    const keyName = `minted-denied-${Date.now()}`;
    const openCreate = page.getByTestId("portal-open-create-key");
    await expect(openCreate).toBeVisible({ timeout: 15_000 });
    await openCreate.click();
    await expect(page.locator("#portal-key-name")).toBeVisible({ timeout: 15_000 });
    await page.locator("#portal-key-name").fill(keyName);
    await page.getByTestId("portal-create-key-btn").click();

    const dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId("minted-key-secret")).toBeVisible();
    const value = page.getByTestId("portal-minted-key-value");
    await expect(value).toBeVisible();
    const secret = await readMintedValue(value);
    expect(secret.length).toBeGreaterThan(12);
    expect(secret.startsWith("sk-rm-")).toBe(true);

    const copyButton = page.getByTestId("portal-copy-key");
    await expect(dialog.getByRole("alert")).toHaveCount(0);
    await expect(copyButton).not.toContainText(/copied/i);
    await copyButton.click();

    const alert = dialog.getByRole("alert");
    await expect(alert).toBeVisible();
    await expect(alert).toContainText(/could not copy automatically|copy failed/i);
    await expect(copyButton).not.toContainText(/copied/i);
    await expect(dialog.getByText(/copied to clipboard/i)).toHaveCount(0);
    await expect(value).toBeVisible();

    await assertManualSelectionWorks(page, value, secret);
    const stored = await page.evaluate(() =>
      JSON.stringify({
        local: { ...window.localStorage },
        session: { ...window.sessionStorage },
        cookie: document.cookie,
      }),
    );
    expect(containsSecret(stored, secret)).toBe(false);
    await assertNoHorizontalOverflow(page);

    await page.getByTestId("portal-minted-key-done").click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(page.getByTestId("portal-minted-key-value")).toHaveCount(0);
    const bodyAfterClose = await page.locator("body").innerText();
    expect(containsSecret(bodyAfterClose, secret)).toBe(false);
    const storedAfterClose = await page.evaluate(() =>
      JSON.stringify({
        local: { ...window.localStorage },
        session: { ...window.sessionStorage },
        cookie: document.cookie,
      }),
    );
    expect(containsSecret(storedAfterClose, secret)).toBe(false);
    await expect(page.getByTestId("portal-open-create-key")).toBeVisible();
    await assertNoHorizontalOverflow(page);
    expect(errors).toEqual([]);
  });

  test("Admin Model Telemetry defaults to rolling hourly UTC window, shows loading, switches buckets, and drills into the clipped bucket", async ({
    page,
  }) => {
    test.setTimeout(120_000);
    const errors = attachErrorCollector(page);
    const trendRequests: URL[] = [];
    const usageLogRequests: URL[] = [];
    const releaseFirst = createDeferred<void>();
    let releasedFirst = false;

    await page.route(
      (url) => url.pathname === "/api/v1/admin/analytics/models",
      async (route) => {
        const url = new URL(route.request().url());
        trendRequests.push(url);
        if (!releasedFirst) {
          await releaseFirst.promise;
        }
        const bucket = url.searchParams.get("bucket") === "day" ? "day" : "hour";
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify(adminTelemetryFixture(bucket)),
        });
      },
    );
    await page.route(
      (url) => url.pathname === "/api/v1/admin/usage",
      async (route) => {
        usageLogRequests.push(new URL(route.request().url()));
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            data: [],
            total: 0,
            summary: {
              requests: 0,
              errors: 0,
              input_tokens: 0,
              output_tokens: 0,
              charge_micro: 0,
              avg_duration_ms: 0,
            },
          }),
        });
      },
    );

    await page.goto("/admin/telemetry?theme=light", { waitUntil: "domcontentloaded" });
    await signInViaUI(page, ADMIN_EMAIL, ADMIN_PASS);
    const root = page.getByTestId("admin-model-telemetry");
    await expect(root).toBeVisible({ timeout: 15_000 });
    await expect(root).toHaveAttribute("aria-busy", "true");
    await expect(page.getByTestId("telemetry-preset-1")).toBeVisible();
    await expect(page.getByTestId("telemetry-bucket-hour")).toBeVisible();
    await expect(page.getByTestId("telemetry-bucket-day")).toBeVisible();
    await expect(page.getByTestId("telemetry-date-from")).toBeVisible();
    await expect(page.getByTestId("telemetry-date-to")).toBeVisible();
    await expect(page.getByTestId("usage-trend-charts")).toHaveCount(0);

    await expect.poll(() => trendRequests.length).toBeGreaterThan(0);
    const initial = trendRequests[0];
    expect(initial.pathname).toBe("/api/v1/admin/analytics/models");
    expect(initial.searchParams.get("bucket")).toBe("hour");
    const initialFrom = initial.searchParams.get("from") ?? "";
    const initialUntil = initial.searchParams.get("until") ?? "";
    expect(initialFrom).toMatch(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/);
    expect(initialUntil).toMatch(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/);
    expect(Date.parse(initialUntil) - Date.parse(initialFrom)).toBe(24 * 60 * 60 * 1000);
    expect(Math.abs(Date.now() - Date.parse(initialUntil))).toBeLessThan(60_000);
    expect(initial.searchParams.has("days")).toBe(false);
    await expect(page.getByTestId("telemetry-bucket-hour")).toHaveAttribute("aria-pressed", "true");
    await expect(page.getByTestId("telemetry-preset-1")).toHaveAttribute("aria-pressed", "true");

    releasedFirst = true;
    releaseFirst.resolve();
    await expect(root).toHaveAttribute("aria-busy", "false", { timeout: 15_000 });
    // Regression guard: Arco Statistic must render the preformatted RPM value once
    // (avg_rpm 0.1 -> "0.10"), not append a duplicated decimal like "0.10.00".
    const avgRpmStat = root
      .locator(".arco-statistic")
      .filter({ hasText: "Avg RPM" });
    await expect(avgRpmStat).toBeVisible({ timeout: 15_000 });
    await expect(avgRpmStat.locator(".arco-statistic-value")).toHaveText("0.10");
    const charts = page.getByTestId("usage-trend-charts");
    await expect(charts).toBeVisible({ timeout: 15_000 });
    await assertNoHorizontalOverflow(page);
    await assertTrendTabsAndSemantics(page, charts);

    // Hourly -> daily switches the bucket while preserving the same explicit UTC bounds.
    const beforeDay = trendRequests.length;
    await page.getByTestId("telemetry-bucket-day").click();
    await expect.poll(() => trendRequests.length).toBeGreaterThan(beforeDay);
    const dayRequest = trendRequests[trendRequests.length - 1];
    expect(dayRequest.searchParams.get("bucket")).toBe("day");
    expect(dayRequest.searchParams.get("from")).toBe(initialFrom);
    expect(dayRequest.searchParams.get("until")).toBe(initialUntil);
    await expect(root).toHaveAttribute("aria-busy", "false", { timeout: 15_000 });
    await expect(page.getByTestId("telemetry-bucket-day")).toHaveAttribute("aria-pressed", "true");

    const beforeHour = trendRequests.length;
    await page.getByTestId("telemetry-bucket-hour").click();
    await expect.poll(() => trendRequests.length).toBeGreaterThan(beforeHour);
    expect(trendRequests[trendRequests.length - 1].searchParams.get("bucket")).toBe("hour");
    await expect(root).toHaveAttribute("aria-busy", "false", { timeout: 15_000 });
    await expect(page.getByTestId("telemetry-bucket-hour")).toHaveAttribute("aria-pressed", "true");

    // Longer presets default to daily buckets; the 24h preset restores hourly buckets.
    const beforeWeek = trendRequests.length;
    await page.getByTestId("telemetry-preset-7").click();
    await expect.poll(() => trendRequests.length).toBeGreaterThan(beforeWeek);
    const weekRequest = trendRequests[trendRequests.length - 1];
    expect(weekRequest.searchParams.get("bucket")).toBe("day");
    expect(
      Date.parse(weekRequest.searchParams.get("until") ?? "") -
        Date.parse(weekRequest.searchParams.get("from") ?? ""),
    ).toBe(7 * 24 * 60 * 60 * 1000);
    await expect(root).toHaveAttribute("aria-busy", "false", { timeout: 15_000 });
    await expect(page.getByTestId("telemetry-preset-7")).toHaveAttribute("aria-pressed", "true");
    await expect(page.getByTestId("telemetry-bucket-day")).toHaveAttribute("aria-pressed", "true");

    const beforePresetOne = trendRequests.length;
    await page.getByTestId("telemetry-preset-1").click();
    await expect.poll(() => trendRequests.length).toBeGreaterThan(beforePresetOne);
    const presetOneRequest = trendRequests[trendRequests.length - 1];
    expect(presetOneRequest.searchParams.get("bucket")).toBe("hour");
    expect(
      Date.parse(presetOneRequest.searchParams.get("until") ?? "") -
        Date.parse(presetOneRequest.searchParams.get("from") ?? ""),
    ).toBe(24 * 60 * 60 * 1000);
    await expect(root).toHaveAttribute("aria-busy", "false", { timeout: 15_000 });
    await expect(page.getByTestId("telemetry-preset-1")).toHaveAttribute("aria-pressed", "true");
    await expect(page.getByTestId("telemetry-bucket-hour")).toHaveAttribute("aria-pressed", "true");

    // Selecting a bucket point and opening it passes the exact clipped [start, end) to Admin logs.
    const trafficGroup = charts
      .getByRole("group", { name: "Interactive trend chart" })
      .first();
    await trafficGroup.focus();
    const openBucket = page.getByTestId("usage-bucket-open");
    await expect(openBucket).toBeEnabled({ timeout: 10_000 });
    await expect(charts).toContainText("Selected:");
    await openBucket.click();
    await expect.poll(() => new URL(page.url()).pathname).toBe("/admin/logs");
    await expect.poll(() => usageLogRequests.length).toBeGreaterThan(0);
    const logUrl = usageLogRequests[usageLogRequests.length - 1];
    expect(logUrl.searchParams.get("from")).toBe("2026-12-16T01:00:00Z");
    expect(logUrl.searchParams.get("until")).toBe("2026-12-16T02:00:00Z");
    const activeRange = page.getByTestId("logs-active-range");
    await expect(activeRange).toBeVisible({ timeout: 15_000 });
    await expect(activeRange).toContainText("2026-12-16T01:00:00Z");
    await expect(activeRange).toContainText("2026-12-16T02:00:00Z");
    await assertNoHorizontalOverflow(page);
    expect(errors).toEqual([]);
  });

  test("Portal usage trend shares api_key_id/model scope, renders no-sample gaps vs zero, and clips bucket log ranges", async ({
    page,
    baseURL,
  }) => {
    test.setTimeout(150_000);
    const base = baseURL!;
    const admin = await adminLogin(base, "M6 Usage Follow-up Portal Trend Setup");
    const user = await seedUniqueUser(base, admin, "usage-trend");
    const keyName = `usage-trend-key-${Date.now()}`;
    const keyRes = await apiRequestWithSession<{ key?: { id?: string }; id?: string }>(
      base,
      admin,
      "POST",
      "/api/v1/admin/keys",
      { user_id: user.id, name: keyName, allowed_models: ["*"] },
    );
    expect(keyRes.status).toBe(201);
    const keyId = keyRes.data.key?.id ?? keyRes.data.id;
    expect(keyId).toBeTruthy();
    const modelId = "m6-llm-alpha";
    const errors = attachErrorCollector(page);
    const trendRequests: URL[] = [];
    const logsRequests: URL[] = [];

    await page.route(
      (url) => url.pathname === "/api/v1/portal/usage/trend",
      async (route) => {
        const url = new URL(route.request().url());
        trendRequests.push(url);
        const bucket = url.searchParams.get("bucket") === "day" ? "day" : "hour";
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify(usageTrendFixture(bucket)),
        });
      },
    );
    await page.route(
      (url) => url.pathname === "/api/v1/portal/usage",
      async (route) => {
        logsRequests.push(new URL(route.request().url()));
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            data: [],
            total: 0,
            summary: {
              requests: 0,
              errors: 0,
              input_tokens: 0,
              output_tokens: 0,
              charge_micro: 0,
            },
          }),
        });
      },
    );

    await page.goto("/portal/usage?theme=light", { waitUntil: "domcontentloaded" });
    await signInViaUI(page, user.email, user.password);
    const section = page.getByTestId("portal-usage-section");
    await expect(section).toBeVisible({ timeout: 15_000 });
    const charts = page.getByTestId("usage-trend-charts");
    await expect(charts).toBeVisible({ timeout: 15_000 });
    await expect.poll(() => trendRequests.length).toBeGreaterThan(0);
    const initialTrend = trendRequests[0];
    expect(initialTrend.pathname).toBe("/api/v1/portal/usage/trend");
    expect(initialTrend.searchParams.get("bucket")).toBe("hour");
    const initialFrom = initialTrend.searchParams.get("from") ?? "";
    const initialUntil = initialTrend.searchParams.get("until") ?? "";
    expect(initialFrom).toMatch(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/);
    expect(initialUntil).toMatch(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/);
    expect(Date.parse(initialUntil) - Date.parse(initialFrom)).toBe(24 * 60 * 60 * 1000);
    await expect.poll(() => logsRequests.length).toBeGreaterThan(0);
    const initialLogs = logsRequests[0];
    expect(initialLogs.searchParams.get("from")).toBe(initialFrom);
    expect(initialLogs.searchParams.get("until")).toBe(initialUntil);
    await expect(page.getByTestId("portal-usage-preset-1")).toHaveAttribute("aria-pressed", "true");
    await expect(page.getByTestId("portal-usage-bucket-hour")).toHaveAttribute("aria-pressed", "true");

    await assertTrendTabsAndSemantics(page, charts);

    // Same api_key_id/model scope is forwarded to both the trend and usage-log endpoints.
    const keySelect = page.locator("#portal-usage-key");
    await expect(keySelect).toBeVisible();
    await expect(keySelect).toHaveAttribute("role", "combobox");
    const beforeKeyTrend = trendRequests.length;
    const beforeKeyLogs = logsRequests.length;
    await chooseSelectOption(page, keySelect, new RegExp(keyName));
    await expect(keySelect).toContainText(keyName);
    await expect.poll(() => trendRequests.length).toBeGreaterThan(beforeKeyTrend);
    await expect.poll(() => logsRequests.length).toBeGreaterThan(beforeKeyLogs);
    const keyTrend = trendRequests[trendRequests.length - 1];
    const keyLogs = logsRequests[logsRequests.length - 1];
    expect(keyTrend.searchParams.get("api_key_id")).toBe(keyId);
    expect(keyLogs.searchParams.get("api_key_id")).toBe(keyId);
    expect(keyTrend.searchParams.get("bucket")).toBe("hour");

    const beforeModelTrend = trendRequests.length;
    const beforeModelLogs = logsRequests.length;
    await page.locator("#portal-usage-model").fill(modelId);
    await expect.poll(() => trendRequests.length).toBeGreaterThan(beforeModelTrend);
    await expect.poll(() => logsRequests.length).toBeGreaterThan(beforeModelLogs);
    const scopedTrend = trendRequests[trendRequests.length - 1];
    const scopedLogs = logsRequests[logsRequests.length - 1];
    expect(scopedTrend.searchParams.get("api_key_id")).toBe(keyId);
    expect(scopedTrend.searchParams.get("model")).toBe(modelId);
    expect(scopedTrend.searchParams.get("bucket")).toBe("hour");
    expect(scopedLogs.searchParams.get("api_key_id")).toBe(keyId);
    expect(scopedLogs.searchParams.get("model")).toBe(modelId);

    // Selecting a trend bucket clips the usage logs to [start, end) while keeping api_key_id/model scope.
    const trafficGroup = charts
      .getByRole("group", { name: "Interactive trend chart" })
      .first();
    await trafficGroup.focus();
    const openBucket = page.getByTestId("usage-bucket-open");
    await expect(openBucket).toBeEnabled({ timeout: 10_000 });
    await expect(charts).toContainText("Selected:");
    const beforeBucketLogs = logsRequests.length;
    await openBucket.click();
    const bucketBanner = page.getByTestId("portal-usage-bucket-range");
    await expect(bucketBanner).toBeVisible({ timeout: 10_000 });
    await expect(bucketBanner).toContainText("Logs limited to selected bucket");
    await expect(bucketBanner).toContainText("2026-12-16 01:00:00 UTC");
    await expect(bucketBanner).toContainText("2026-12-16 02:00:00 UTC");
    await expect.poll(() => logsRequests.length).toBeGreaterThan(beforeBucketLogs);
    const bucketLogs = logsRequests[logsRequests.length - 1];
    expect(bucketLogs.searchParams.get("from")).toBe("2026-12-16T01:00:00Z");
    expect(bucketLogs.searchParams.get("until")).toBe("2026-12-16T02:00:00Z");
    expect(bucketLogs.searchParams.get("to")).toBeNull();
    expect(bucketLogs.searchParams.get("api_key_id")).toBe(keyId);
    expect(bucketLogs.searchParams.get("model")).toBe(modelId);

    const beforeClearLogs = logsRequests.length;
    await page.getByTestId("portal-usage-bucket-clear").click();
    await expect(bucketBanner).toHaveCount(0);
    await expect.poll(() => logsRequests.length).toBeGreaterThan(beforeClearLogs);
    const resetLogs = logsRequests[logsRequests.length - 1];
    expect(resetLogs.searchParams.get("api_key_id")).toBe(keyId);
    expect(resetLogs.searchParams.get("model")).toBe(modelId);
    expect(resetLogs.searchParams.get("from")).not.toBe("2026-12-16T01:00:00Z");
    await assertNoHorizontalOverflow(page);
    expect(errors).toEqual([]);
  });
});
