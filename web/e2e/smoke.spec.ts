import http from "node:http";
import { expect, test, type Page } from "@playwright/test";

function attachErrorCollector(page: Page) {
  const errors: string[] = [];
  page.on("pageerror", (err) => errors.push(`pageerror: ${err.message}`));
  page.on("console", (msg) => {
    if (msg.type() === "error") {
      errors.push(`console.error: ${msg.text()}`);
    }
  });
  return errors;
}

async function assertNoHorizontalOverflow(page: Page) {
  const metrics = await page.evaluate(() => ({
    scrollWidth: document.documentElement.scrollWidth,
    clientWidth: document.documentElement.clientWidth,
  }));
  expect(
    metrics.scrollWidth,
    `Horizontal overflow detected: scrollWidth=${metrics.scrollWidth} > clientWidth=${metrics.clientWidth}`,
  ).toBeLessThanOrEqual(metrics.clientWidth);
}

function rawHttpGet(urlStr: string, hostHeader: string): Promise<{ status: number; body: string }> {
  return new Promise((resolve, reject) => {
    const parsed = new URL(urlStr);
    const req = http.request(
      {
        hostname: parsed.hostname,
        port: parsed.port,
        path: parsed.pathname + parsed.search,
        method: "GET",
        headers: { Host: hostHeader },
      },
      (res) => {
        const chunks: Buffer[] = [];
        res.on("data", (c: Buffer) => chunks.push(c));
        res.on("end", () =>
          resolve({
            status: res.statusCode ?? 0,
            body: Buffer.concat(chunks).toString("utf8"),
          }),
        );
      },
    );
    req.on("error", reject);
    req.end();
  });
}

test.describe("RelayMux M0 three-viewport light/dark smoke checks", () => {
  test("backend /health and multi-host SSR white-label brand injection", async ({ baseURL }) => {
    const healthRes = await fetch(`${baseURL}/health`);
    expect(healthRes.status).toBe(200);
    const health = (await healthRes.json()) as { status: string; database: string };
    expect(health.status).toBe("ok");
    expect(health.database).toBe("sqlite");

    const branded = await rawHttpGet(`${baseURL}/docs`, "kestrel.example.test");
    expect(branded.status).toBe(200);
    expect(branded.body).toContain("<title>Kestrel AI — Enterprise Inference Cloud</title>");
    expect(branded.body).toContain("--brand-accent:#3B82A6;");
    expect(branded.body).toContain("--brand-accent:#1F5A7A;");
    expect(branded.body).toContain('"hideAttribution":true');
  });

  test("Light mode surface verification (/docs, /portal, /admin)", async ({ page }) => {
    const errors = attachErrorCollector(page);

    for (const route of ["/docs?theme=light", "/portal?theme=light", "/admin?theme=light"]) {
      await page.goto(route, { waitUntil: "networkidle" });
      await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
      await expect(page.locator("style#brand-tokens")).toHaveCount(1);

      const canvasBg = await page.evaluate(
        () => getComputedStyle(document.body).backgroundColor,
      );
      expect(canvasBg).toBe("rgb(247, 248, 250)");
      await assertNoHorizontalOverflow(page);
    }

    // Verify Docs interactive filtering & inspector switching in Light mode.
    await page.goto("/docs?theme=light", { waitUntil: "networkidle" });
    await expect(page.getByText("Developer Documentation & Model Catalog")).toBeVisible();
    await expect(page.getByTestId("agpl-attribution")).toBeVisible();
    await page.getByRole("tab", { name: "Video" }).click();
    await expect(page.getByText("kling-v2-master")).toBeVisible();

    expect(errors).toEqual([]);
  });

  test("Dark mode surface verification & white-label isolation (/portal, /admin, /docs)", async ({
    page,
  }) => {
    const errors = attachErrorCollector(page);

    // Portal in Dark mode: zero supplier/procurement leakage in rendered DOM.
    await page.goto("/portal?theme=dark", { waitUntil: "networkidle" });
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
    const darkBg = await page.evaluate(() => getComputedStyle(document.body).backgroundColor);
    expect(darkBg).toBe("rgb(11, 12, 14)");
    await assertNoHorizontalOverflow(page);

    const portalText = await page.locator("body").innerText();
    expect(portalText).toContain("Pro Monthly");
    expect(portalText).toContain("42,850 Credits");
    for (const leaked of ["CPA-Claude-Pool", "CN-Relay-Alpha", "Upstream Cost", "Margin Guard"]) {
      expect(portalText).not.toContain(leaked);
    }

    // Theme toggle switches Dark -> Light immediately.
    await page.getByTestId("theme-toggle").click();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "light");

    // Admin in Dark mode: SplitInspector + Margin Guard + Margin Analytics.
    await page.goto("/admin?theme=dark", { waitUntil: "networkidle" });
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
    await expect(page.getByText("Blocked -81.0%")).toBeVisible();
    await assertNoHorizontalOverflow(page);

    // Switch to Margin Analytics (handles both desktop sidebar and mobile drawer).
    const mobileTrigger = page.getByTestId("mobile-menu-trigger");
    if (await mobileTrigger.isVisible()) {
      await mobileTrigger.click();
    }
    await page.getByRole("button", { name: "Margin Analytics" }).click();
    await expect(page.getByText("Provider Settlement")).toBeVisible();
    await expect(page.getByText("¥17,815.28")).toBeVisible();
    await assertNoHorizontalOverflow(page);

    expect(errors).toEqual([]);
  });
});
