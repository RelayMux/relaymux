import { expect, test } from "@playwright/test";

for (const theme of ["light", "dark"]) {
  test(`M18 public status reads live service checks and supports keyboard and touch · ${theme}`, async ({ page }, info) => {
    const timeline = await page.request.get("/api/v1/public/status/v1");
    expect(timeline.ok()).toBeTruthy();
    await expect.poll(async () => {
      const body = await (await page.request.get("/api/v1/public/status/v1")).json();
      return body.components?.find((x: { id: string }) => x.id === "gateway")?.buckets?.length;
    }, { timeout: 20_000 }).toBe(56);
    await page.goto(`/status?theme=${theme}`);
    await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
    await expect(page.getByRole("heading", { name: "Service history" })).toBeVisible();
    const group = page.getByRole("group", { name: "API gateway", exact: true });
    await expect(group.getByRole("button")).toHaveCount(56);
    const last = group.getByRole("button").last();
    if (info.project.name.includes("mobile")) await last.tap();
    else await last.click();
    await expect(last).toHaveAttribute("aria-pressed", "true");
    await expect(page.getByText(/Observed minutes/)).toBeVisible();
    await last.press("ArrowLeft");
    await expect(group.getByRole("button").nth(54)).toBeFocused();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
      await page.evaluate(() => document.documentElement.clientWidth),
    );
  });
}
