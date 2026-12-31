import { expect, test, type Locator, type Page } from "@playwright/test";
import { assertNoHorizontalOverflow, attachErrorCollector } from "./m6-developer-fixtures";

async function activateBucket(bucket: Locator, isMobile: boolean) {
  if (isMobile) await bucket.tap();
  else await bucket.click();
}

function makeBuckets(at: number, state: "operational" | "degraded" | "outage" | "unknown", overrides?: Record<number, { state: "operational" | "degraded" | "outage" | "unknown"; covered_minutes: number; impact_minutes: number; event_ids?: string[] }>) {
  return Array.from({ length: 56 }, (_, i) => ({
    starts_at: at - (55 - i) * 10_800,
    state: overrides?.[i]?.state ?? state,
    covered_minutes: overrides?.[i]?.covered_minutes ?? (state === "unknown" ? 0 : 180),
    impact_minutes: overrides?.[i]?.impact_minutes ?? (state === "degraded" || state === "outage" ? 15 : 0),
    event_ids: overrides?.[i]?.event_ids ?? [],
  }));
}

async function moveAwayFromTimeline(page: Page) {
  await page.mouse.move(2, 2);
}

for (const { theme, locale, history, gateway, coverage, configuredRoutes, lastChecked, localTime } of [
  {
    theme: "light",
    locale: "en",
    history: "Service history",
    gateway: "API gateway",
    coverage: "Observed minutes",
    configuredRoutes: "Configured routes",
    lastChecked: "Last checked",
    localTime: "Local time",
  },
  {
    theme: "dark",
    locale: "zh-CN",
    history: "服务历史",
    gateway: "API 网关",
    coverage: "已检查分钟",
    configuredRoutes: "已配置路由",
    lastChecked: "上次检查",
    localTime: "本地时间",
  },
]) {
  test(`M18 public status reads live service checks, ETag/304, and Plan A controls · ${theme}`, async ({ page }, info) => {
    const isMobile = info.project.name.includes("mobile");
    const errors = attachErrorCollector(page);
    const timeline = await page.request.get("/api/v1/public/status/v1");
    expect(timeline.ok()).toBeTruthy();

    // (f) Verify ETag and 304 Not Modified negotiation on /api/v1/public/status/v1.
    const etag = timeline.headers()["etag"];
    expect(etag, "Expected ETag header on /api/v1/public/status/v1").toBeTruthy();
    const notModified = await page.request.get("/api/v1/public/status/v1", {
      headers: { "If-None-Match": etag },
    });
    expect(notModified.status()).toBe(304);

    await expect.poll(async () => {
      const body = await (await page.request.get("/api/v1/public/status/v1")).json();
      return body.components?.find((x: { id: string }) => x.id === "gateway")?.buckets?.length;
    }, { timeout: 20_000 }).toBe(56);

    await page.addInitScript((lang) => localStorage.setItem("relaymux_locale", lang), locale);
    const statusResponse = page.waitForResponse((res) =>
      new URL(res.url()).pathname === "/api/v1/public/status" && res.request().method() === "GET",
    );
    await page.goto(`/status?theme=${theme}`);
    const status = await statusResponse;
    expect(status.ok()).toBeTruthy();
    expect(await status.json()).toMatchObject({
      status: expect.stringMatching(/^(ok|degraded)$/), version: expect.any(String), checked_at: expect.any(String),
    });

    await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
    await expect(page.locator("html")).toHaveAttribute("lang", locale);

    const main = page.getByRole("main");
    await expect(main.getByRole("heading", { level: 2 }).first()).toHaveText(history);
    await expect(page.getByTestId("docs-public-status")).toHaveCount(0);
    await expect(main.getByText(configuredRoutes, { exact: true })).toHaveCount(0);
    await expect(main.locator("#latency")).toBeVisible();

    // (a) Top shared ruler with last checked + local timezone; zero inline detail lines beneath StatusRow bars.
    const ruler = page.getByTestId("status-timeline-ruler");
    await expect(ruler).toBeVisible();
    await expect(ruler).toContainText(lastChecked);
    await expect(ruler).toContainText(localTime);
    await expect(ruler).toContainText(/UTC|[A-Za-z_]+\/[A-Za-z_]+/);
    await expect(main.getByText(coverage, { exact: false })).toHaveCount(0);
    await expect(page.getByTestId("status-timeline-popover")).toHaveCount(0);

    const group = main.getByRole("group", { name: gateway, exact: true });
    await expect(group.getByRole("button")).toHaveCount(56);
    const last = group.getByRole("button").last();
    await activateBucket(last, isMobile);
    await expect(last).toHaveAttribute("aria-pressed", "true");

    const popover = page.getByTestId("status-timeline-popover");
    await expect(popover).toBeVisible();
    await expect(popover).toHaveAttribute("data-pinned", "true");
    await expect(popover).toContainText(coverage);

    // Confirm popover does not cause horizontal viewport overflow.
    await assertNoHorizontalOverflow(page);

    // ArrowLeft moves keyboard focus and active pin to previous bucket.
    await last.press("ArrowLeft");
    await expect(group.getByRole("button").nth(54)).toBeFocused();
    await expect(group.getByRole("button").nth(54)).toHaveAttribute("aria-pressed", "true");

    // (d) Escape dismisses pinned popover and clears pressed state.
    await page.keyboard.press("Escape");
    await expect(popover).toHaveCount(0);
    await expect(page.locator('[data-status-bucket="true"][aria-pressed="true"]')).toHaveCount(0);

    await assertNoHorizontalOverflow(page);
    expect(errors, `Unexpected console/page errors: ${errors.join("; ")}`).toEqual([]);
  });

  test(`M18 Plan A hover residue, global pin mutex, dismiss, and lazy modality groups · ${theme}`, async ({ page }, info) => {
    const isMobile = info.project.name.includes("mobile");
    const errors = attachErrorCollector(page);
    const at = Math.floor(Date.now() / 10_800_000) * 10_800;

    const components = [
      { id: "gateway", group: "platform", state: "operational", metrics: {}, buckets: makeBuckets(at, "operational") },
      { id: "console", group: "platform", state: "operational", metrics: {}, buckets: makeBuckets(at, "operational") },
      { id: "billing", group: "platform", state: "operational", metrics: {}, buckets: makeBuckets(at, "operational") },
      { id: "group:llm", group: "modality", state: "operational", metrics: {}, buckets: makeBuckets(at, "operational") },
      { id: "model:alpha", group: "llm", name: "Alpha Model", state: "operational", metrics: {}, buckets: makeBuckets(at, "operational") },
      { id: "model:beta", group: "llm", name: "Beta Model", state: "operational", metrics: {}, buckets: makeBuckets(at, "operational") },
      { id: "group:image", group: "modality", state: "degraded", metrics: {}, buckets: makeBuckets(at, "degraded") },
      { id: "model:img", group: "image", name: "Image Model", state: "degraded", metrics: {}, buckets: makeBuckets(at, "degraded") },
      { id: "group:video", group: "modality", state: "unknown", metrics: {}, buckets: makeBuckets(at, "unknown") },
      { id: "model:vid", group: "video", name: "Video Model", state: "unknown", metrics: {}, buckets: makeBuckets(at, "unknown") },
    ];

    await page.addInitScript((lang) => localStorage.setItem("relaymux_locale", lang), locale);
    await page.route("**/api/v1/public/status/v1", (route) => route.fulfill({
      json: { v: 1, checked_at: at + 60, generated_at: at + 60, stale: false, status: "degraded", incidents: [], components },
    }));

    await page.goto(`/status?theme=${theme}`);
    await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
    await expect(page.locator("html")).toHaveAttribute("lang", locale);

    const main = page.getByRole("main");
    const ruler = page.getByTestId("status-timeline-ruler");
    const popover = page.getByTestId("status-timeline-popover");
    await expect(ruler).toBeVisible();
    await expect(ruler).toContainText(lastChecked);
    await expect(ruler).toContainText(localTime);
    await expect(main.getByText(coverage, { exact: false })).toHaveCount(0);
    await expect(main.getByText(locale === "en" ? "Status unavailable" : "暂无法获取状态")).toHaveCount(0);
    await expect(main.getByText(locale === "en" ? "No data" : "无采样数据")).toBeVisible();

    // (e) Collapsed healthy modality group renders 0 child model bucket buttons until expanded.
    const llmToggle = page.getByTestId("status-modality-toggle-llm");
    const imageToggle = page.getByTestId("status-modality-toggle-image");
    await expect(llmToggle).toHaveAttribute("aria-expanded", "false");
    await expect(page.locator("#status-group-group-llm")).toHaveCount(0);
    await expect(main.getByRole("group", { name: "Alpha Model" })).toHaveCount(0);
    await expect(main.getByRole("group", { name: "Beta Model" })).toHaveCount(0);
    // Degraded modality group starts expanded.
    await expect(imageToggle).toHaveAttribute("aria-expanded", "true");
    await expect(main.getByRole("group", { name: "Image Model" }).getByRole("button")).toHaveCount(56);

    const gatewayBuckets = main.getByRole("group", { name: gateway, exact: true }).getByRole("button");
    const consoleLabel = locale === "en" ? "User console" : "用户控制台";
    const consoleBuckets = main.getByRole("group", { name: consoleLabel, exact: true }).getByRole("button");

    // (b) Hover opens floating popover and moving mouse away closes it with zero residue across rows.
    if (!isMobile) {
      await gatewayBuckets.nth(20).hover();
      await expect(popover).toBeVisible();
      await expect(popover).toHaveAttribute("data-pinned", "false");
      await expect(popover).toContainText(gateway);
      await moveAwayFromTimeline(page);
      await expect(popover).toHaveCount(0);

      await consoleBuckets.nth(30).hover();
      await expect(popover).toBeVisible();
      await expect(popover).toHaveAttribute("data-pinned", "false");
      await expect(popover).toContainText(consoleLabel);
      await moveAwayFromTimeline(page);
      await expect(popover).toHaveCount(0);
    }

    // Expand healthy group and verify child model buckets render, then test hover/pin inside.
    await llmToggle.click();
    await expect(llmToggle).toHaveAttribute("aria-expanded", "true");
    const alphaBuckets = main.getByRole("group", { name: "Alpha Model" }).getByRole("button");
    await expect(alphaBuckets).toHaveCount(56);

    if (!isMobile) {
      await alphaBuckets.nth(40).hover();
      await expect(popover).toBeVisible();
      await expect(popover).toContainText("Alpha Model");
      await moveAwayFromTimeline(page);
      await expect(popover).toHaveCount(0);
      await expect(page.locator('[data-status-bucket="true"][aria-pressed="true"]')).toHaveCount(0);
    }

    // (c) Global max-1 click-pin mutual exclusion across rows.
    await activateBucket(gatewayBuckets.nth(15), isMobile);
    await expect(gatewayBuckets.nth(15)).toHaveAttribute("aria-pressed", "true");
    await expect(popover).toHaveAttribute("data-pinned", "true");
    await expect(popover).toContainText(gateway);
    await expect(page.locator('[data-status-bucket="true"][aria-pressed="true"]')).toHaveCount(1);

    await activateBucket(alphaBuckets.nth(25), isMobile);
    await expect(gatewayBuckets.nth(15)).toHaveAttribute("aria-pressed", "false");
    await expect(alphaBuckets.nth(25)).toHaveAttribute("aria-pressed", "true");
    await expect(popover).toHaveAttribute("data-pinned", "true");
    await expect(popover).toContainText("Alpha Model");
    await expect(page.locator('[data-status-bucket="true"][aria-pressed="true"]')).toHaveCount(1);

    // (d) Escape dismisses pinned popover.
    await page.keyboard.press("Escape");
    await expect(popover).toHaveCount(0);
    await expect(page.locator('[data-status-bucket="true"][aria-pressed="true"]')).toHaveCount(0);

    // Pin again and click outside on heading to dismiss.
    await activateBucket(consoleBuckets.nth(10), isMobile);
    await expect(popover).toBeVisible();
    await expect(popover).toHaveAttribute("data-pinned", "true");
    await main.getByRole("heading", { level: 2 }).first().click();
    await expect(popover).toHaveCount(0);
    await expect(page.locator('[data-status-bucket="true"][aria-pressed="true"]')).toHaveCount(0);

    // Collapsing healthy group unmounts child model bucket buttons back to 0.
    await llmToggle.click();
    await expect(llmToggle).toHaveAttribute("aria-expanded", "false");
    await expect(main.getByRole("group", { name: "Alpha Model" })).toHaveCount(0);
    await expect(main.getByRole("group", { name: "Beta Model" })).toHaveCount(0);

    // Still zero inline detail lines beneath StatusRow bars.
    await expect(main.getByText(coverage, { exact: false })).toHaveCount(0);
    await assertNoHorizontalOverflow(page);
    expect(errors, `Unexpected console/page errors: ${errors.join("; ")}`).toEqual([]);
  });
}

test("M18 status incident links and stale service snapshot", async ({ page }, info) => {
  const at = Math.floor(Date.now() / 10_800_000) * 10_800;
  const incidents = [
    { id: "incident-1", component: "model:text", state: "outage", starts_at: at - 60, ends_at: at + 180 },
    { id: "incident-2", component: "model:text", state: "degraded", starts_at: at + 240 },
  ];
  const buckets = makeBuckets(at, "unknown", {
    54: { state: "outage", covered_minutes: 1, impact_minutes: 1, event_ids: ["incident-1"] },
    55: { state: "outage", covered_minutes: 1, impact_minutes: 1, event_ids: ["incident-1", "incident-2"] },
  });
  const components = [
    { id: "group:llm", group: "modality", state: "degraded", metrics: {}, buckets },
    { id: "model:text", group: "llm", name: "Public text", state: "degraded", metrics: {}, buckets },
  ];
  await page.route("**/api/v1/public/status/v1", (route) => route.fulfill({
    json: { v: 1, checked_at: at + 600, generated_at: at + 600, stale: true, status: "unknown", incidents, components },
  }));
  await page.goto("/status");
  await expect(page.getByText(/snapshot is out of date/)).toBeVisible();
  const bars = page.getByRole("group", { name: "Public text" }).getByRole("button");
  await expect(bars).toHaveCount(56);
  if (info.project.name.includes("mobile")) await bars.last().tap();
  else await bars.last().hover();
  await expect(page.getByRole("button", { name: "Incidents 2" })).toBeVisible();
  await page.getByRole("button", { name: "Incidents 1" }).click();
  await expect(page.locator("#incident-1")).toHaveAttribute("open", "");
  await expect(page.locator("#incident-1")).toContainText("4 min");
  await bars.nth(54).focus();
  await expect(page.getByRole("button", { name: "Incidents 2" })).toHaveCount(0);
  await page.getByRole("button", { name: "Incidents 1" }).click();
  await expect(page.locator("#incident-1")).toBeFocused();
});
