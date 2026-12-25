import { expect, test } from "@playwright/test";

for (const { theme, locale, history, gateway, coverage, configuredRoutes } of [
  { theme: "light", locale: "en", history: "Service history", gateway: "API gateway", coverage: "Observed minutes", configuredRoutes: "Configured routes" },
  { theme: "dark", locale: "zh-CN", history: "服务历史", gateway: "API 网关", coverage: "已检查分钟", configuredRoutes: "已配置路由" },
]) {
  test(`M18 public status reads live service checks and supports keyboard and touch · ${theme}`, async ({ page }, info) => {
    const timeline = await page.request.get("/api/v1/public/status/v1");
    expect(timeline.ok()).toBeTruthy();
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
    const group = main.getByRole("group", { name: gateway, exact: true });
    await expect(group.getByRole("button")).toHaveCount(56);
    const last = group.getByRole("button").last();
    if (info.project.name.includes("mobile")) await last.tap();
    else await last.click();
    await expect(last).toHaveAttribute("aria-pressed", "true");
    await expect(main.getByText(coverage, { exact: false })).toBeVisible();
    await last.press("ArrowLeft");
    await expect(group.getByRole("button").nth(54)).toBeFocused();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
      await page.evaluate(() => document.documentElement.clientWidth),
    );
  });
}

test("M18 status incident links and stale service snapshot", async ({ page }, info) => {
  const at = Math.floor(Date.now() / 10_800_000) * 10_800;
  const incidents = [
    { id: "incident-1", component: "model:text", state: "outage", starts_at: at - 60, ends_at: at + 180 },
    { id: "incident-2", component: "model:text", state: "degraded", starts_at: at + 240 },
  ];
  const buckets = Array.from({ length: 56 }, (_, i) => ({
    starts_at: at - (55 - i) * 10_800, state: i > 53 ? "outage" : "unknown",
    covered_minutes: i > 53 ? 1 : 0, impact_minutes: i > 53 ? 1 : 0,
    event_ids: i === 55 ? ["incident-1", "incident-2"] : i === 54 ? ["incident-1"] : [],
  }));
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
