import { expect, test } from "@playwright/test";
import {
  assertNoHorizontalOverflow,
  attachErrorCollector,
  useAdminSession,
} from "./m6-developer-fixtures";

function buildRuntimeOpsFixture() {
  const now = Date.now();
  const series_60m = Array.from({ length: 60 }, (_, idx) => ({
    ts: new Date(now - (59 - idx) * 60_000).toISOString(),
    requests: idx >= 55 ? 42 : 12,
    success_2xx: idx >= 55 ? 38 : 12,
    gateway_429: idx === 58 ? 2 : 0,
    upstream_429: idx === 58 ? 1 : 0,
    upstream_5xx: idx === 59 ? 1 : 0,
    upstream_network_err: 0,
    client_499: idx === 57 ? 1 : 0,
    shaping_switches: idx === 58 ? 3 : 0,
    retries: idx === 59 ? 1 : 0,
    ttft_p95_ms: idx >= 55 ? 750 : 350,
  }));

  return {
    generated_at: new Date(now).toISOString(),
    status: "degraded",
    meta_degraded: false,
    windows: {
      last_5m: {
        total_requests: 210,
        success_2xx: 196,
        sla_bps: 9333,
        rpm_current_1m: 42,
        ttft_p50_ms: 200,
        ttft_p95_ms: 750,
        ttft_p99_ms: 1500,
        ttft_samples: 180,
        errors: {
          gateway_429_total: 7,
          gateway_429_concurrency: 2,
          gateway_429_rpm: 3,
          gateway_429_tpm: 1,
          gateway_429_queue_timeout: 1,
          upstream_429: 2,
          upstream_5xx: 3,
          upstream_network_err: 1,
          client_4xx: 1,
          client_aborted_499: 2,
        },
        proactive_shaping_switches: 5,
        pre_first_byte_retries: 2,
      },
      last_60m: {
        total_requests: 860,
        success_2xx: 842,
        sla_bps: 9790,
        rpm_current_1m: 42,
        ttft_p50_ms: 200,
        ttft_p95_ms: 500,
        ttft_p99_ms: 1000,
        ttft_samples: 790,
        errors: {
          gateway_429_total: 9,
          gateway_429_concurrency: 2,
          gateway_429_rpm: 4,
          gateway_429_tpm: 2,
          gateway_429_queue_timeout: 1,
          upstream_429: 2,
          upstream_5xx: 4,
          upstream_network_err: 1,
          client_4xx: 2,
          client_aborted_499: 3,
        },
        proactive_shaping_switches: 8,
        pre_first_byte_retries: 3,
      },
    },
    series_60m,
    ratelimit: {
      active_in_flight: 14,
      queued_waiters: 2,
      denials: {
        concurrency: { user: 2, key: 1, model: 3 },
        rpm: { user: 4, key: 0, model: 5 },
        tpm: { model: 2 },
        async_task: 1,
      },
      queue: { admitted: 19, timed_out: 1, queue_full: 0, canceled: 1 },
    },
    router: {
      open_circuits_count: 1,
      circuit_trips: 3,
      shaping_rate_saturated: 6,
      shaping_slot_saturated: 2,
      queue: { admitted: 11, timed_out: 1, queue_full: 0, canceled: 0 },
    },
    providers: [
      {
        provider_id: "prv_hot_flaky",
        provider_name: "Alpha-Flaky-Pool",
        enabled: true,
        in_flight: 8,
        max_concurrency: 10,
        queue_depth: 2,
        max_queue_depth: 20,
        rpm_1m: 128,
        rpm_limit: 0,
        tpm_1m: 94200,
        tpm_limit: 0,
        circuit_open: true,
        circuit_remaining_sec: 27,
        circuit_reason: "HTTP 429",
        err_429_5m: 2,
        err_5xx_5m: 3,
        net_err_5m: 1,
        shaping_5m: 4,
      },
    ],
    db_pool: {
      driver: "postgres",
      open_connections: 18,
      in_use: 6,
      idle: 12,
      max_open_conns: 50,
      max_idle_conns: 15,
      conn_max_lifetime_sec: 1800,
      wait_count: 0,
      wait_duration_ms: 0,
      max_idle_closed: 4,
      max_idle_time_closed: 0,
      max_lifetime_closed: 1,
    },
    egress_pool: {
      active_proxy_pools: 3,
      max_pooled_proxies: 256,
      max_idle_conns: 256,
      max_idle_conns_per_host: 128,
      idle_conn_timeout_sec: 90,
    },
    process: {
      uptime_sec: 9120,
      goroutines: 84,
      gomaxprocs: 8,
      num_cpu: 8,
      heap_alloc_bytes: 52_428_800,
      heap_inuse_bytes: 67_108_864,
      heap_sys_bytes: 96_468_992,
      gc_cycles: 48,
      last_gc_pause_ms: 0.35,
    },
  };
}

for (const { theme, locale, pauseLabel, pausedLabel } of [
  { theme: "light", locale: "en", pauseLabel: "Auto 5s", pausedLabel: "Paused" },
  { theme: "dark", locale: "zh-CN", pauseLabel: "5秒自动刷新", pausedLabel: "已暂停" },
]) {
  test(`Runtime Ops live dashboard strip, 5s toggle, pools, and logs drilldown · ${theme}`, async ({
    page,
    baseURL,
  }) => {
    const errors = attachErrorCollector(page);
    const usageRequests: URL[] = [];
    await useAdminSession(page, baseURL!);
    await page.addInitScript((lang) => localStorage.setItem("relaymux_locale", lang), locale);

    await page.route(
      (url) => url.pathname === "/api/v1/admin/ops/runtime",
      (route) =>
        route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify(buildRuntimeOpsFixture()),
        }),
    );
    await page.route(
      (url) => url.pathname === "/api/v1/admin/usage",
      (route) => {
        usageRequests.push(new URL(route.request().url()));
        return route.fulfill({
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

    // 1. Dashboard shows runtime health strip + separated circuit & static alert panels; strip opens Runtime Ops.
    await page.goto(`/admin/dashboard?theme=${theme}`);
    await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
    await expect(page.locator("html")).toHaveAttribute("lang", locale);
    await expect(page.getByTestId("dashboard-runtime-circuits")).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId("dashboard-static-alerts")).toBeVisible();
    const strip = page.getByTestId("dashboard-runtime-strip");
    await expect(strip).toBeVisible();
    await assertNoHorizontalOverflow(page);
    await strip.click();

    // 2. Runtime Ops renders KPIs, error attribution, 60m charts, provider pressure, and pool/process cards.
    await expect(page).toHaveURL(/\/admin\/ops\/runtime/);
    const root = page.getByTestId("admin-runtime-ops");
    await expect(root).toBeVisible({ timeout: 15_000 });
    await expect(root.getByTestId("runtime-error-attribution")).toBeVisible();
    await expect(root.getByTestId("runtime-err-card-gw429")).toContainText("7");
    await expect(root.getByTestId("runtime-providers-panel")).toContainText("Alpha-Flaky-Pool");
    await expect(root.getByTestId("runtime-providers-panel")).toContainText("128");
    await expect(root.getByTestId("runtime-db-pool-card")).toContainText("6 / 18 / 50");
    await expect(root.getByTestId("runtime-egress-pool-card")).toContainText("3 / 256");
    await expect(root.getByTestId("runtime-process-card")).toContainText("84");
    await expect(root.locator("canvas").first()).toBeVisible();
    await assertNoHorizontalOverflow(page);

    // 3. Window toggle (5m <-> 60m) and 5s auto-refresh pause/resume toggle.
    const win60 = root.getByTestId("runtime-window-60m");
    await win60.click();
    await expect(win60).toHaveAttribute("aria-pressed", "true");
    await expect(root.getByTestId("runtime-err-card-gw429")).toContainText("9");
    await root.getByTestId("runtime-window-5m").click();
    await expect(root.getByTestId("runtime-err-card-gw429")).toContainText("7");

    const toggle = root.getByTestId("runtime-auto-refresh-toggle");
    await expect(toggle).toHaveAttribute("aria-pressed", "true");
    await expect(toggle).toContainText(pauseLabel);
    await toggle.click();
    await expect(toggle).toHaveAttribute("aria-pressed", "false");
    await expect(toggle).toContainText(pausedLabel);
    await toggle.click();
    await expect(toggle).toHaveAttribute("aria-pressed", "true");

    // 4. One-click drilldown from provider pressure row -> /admin/logs with provider_id & status=error.
    await root.getByTestId("runtime-provider-logs-prv_hot_flaky").click();
    await expect.poll(() => new URL(page.url()).pathname).toBe("/admin/logs");
    await expect.poll(() => usageRequests.length).toBeGreaterThan(0);
    const provLogReq = usageRequests[usageRequests.length - 1];
    expect(provLogReq.searchParams.get("provider_id")).toBe("prv_hot_flaky");
    expect(provLogReq.searchParams.get("status")).toBe("error");
    await assertNoHorizontalOverflow(page);

    // 5. One-click drilldown from Client 499 error card -> /admin/logs with error_code=client_aborted.
    await page.goto(`/admin/ops/runtime?theme=${theme}`);
    await expect(page.getByTestId("runtime-err-card-c499")).toBeVisible({ timeout: 15_000 });
    const before499 = usageRequests.length;
    await page.getByTestId("runtime-err-card-c499").click();
    await expect.poll(() => new URL(page.url()).pathname).toBe("/admin/logs");
    await expect.poll(() => usageRequests.length).toBeGreaterThan(before499);
    const req499 = usageRequests[usageRequests.length - 1];
    expect(req499.searchParams.get("error_code")).toBe("client_aborted");
    expect(req499.searchParams.get("status")).toBe("error");
    await assertNoHorizontalOverflow(page);

    // 6. Deep link /admin/ops/audit opens Audit Logs tab cleanly.
    await page.goto(`/admin/ops/audit?theme=${theme}`);
    await expect(page.getByTestId("admin-audit-logs")).toBeVisible({ timeout: 15_000 });
    await assertNoHorizontalOverflow(page);

    expect(errors).toEqual([]);
  });
}
