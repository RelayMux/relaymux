import { expect, test, type Page } from "@playwright/test";

const ADMIN_EMAIL = process.env.RELAYMUX_ADMIN_EMAIL || "admin@relaymux.test";
const ADMIN_PASS = process.env.RELAYMUX_ADMIN_PASSWORD || "AdminPass123!@#";

async function signInAdmin(page: Page) {
  const emailInput = page.locator('input[type="email"]');
  if (await emailInput.isVisible({ timeout: 3_000 }).catch(() => false)) {
    await emailInput.fill(ADMIN_EMAIL);
    await page.locator('input[type="password"]').fill(ADMIN_PASS);
    await page.getByRole("button", { name: /sign in/i }).click();
  }
}

async function assertNoHorizontalOverflow(page: Page) {
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  );
  expect(overflow).toBeLessThanOrEqual(1);
}

test.describe("RelayMux M8 Managed Compute Admin Console (Light / Dark / Mobile)", () => {
  test("renders Managed Compute section in light and dark themes with zero overflow or console errors", async ({
    page,
  }) => {
    const errors: string[] = [];
    page.on("pageerror", (err) => errors.push(`pageerror: ${err.message}`));
    page.on("console", (msg) => {
      if (msg.type() === "error") errors.push(`console: ${msg.text()}`);
    });

    await page.goto("/admin/compute?theme=light", { waitUntil: "networkidle" });
    await signInAdmin(page);

    await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
    const hasBrand = await page.evaluate(() => Boolean((window as unknown as { __BRAND__?: unknown }).__BRAND__));
    expect(hasBrand).toBe(true);

    await expect(page.getByText("Compute Disabled")).toBeVisible({ timeout: 15_000 });
    await expect(page.getByText(/RELAYMUX_COMPUTE_ENABLED=false/)).toBeVisible();
    await assertNoHorizontalOverflow(page);

    // Switch to Jobs & Artifacts tab and verify the embedded trusted ACE-Step 1.5 artifact appears.
    await page.getByRole("button", { name: "Jobs & Artifacts" }).click();
    await expect(page.getByText("ACE-Step 1.5 Text-to-Music")).toBeVisible();
    await assertNoHorizontalOverflow(page);

    // Switch to Connections tab and open Add Connection drawer.
    await page.getByRole("button", { name: "Connections" }).click();
    await page.getByRole("button", { name: "Add Connection" }).click();
    const drawer = page.getByRole("dialog");
    await expect(drawer).toBeVisible();
    const connName = `e2e-modal-${Date.now()}`;
    await drawer.locator("#compute-conn-name").fill(connName);
    await drawer.locator("#compute-conn-token-id").fill("ak-e2e-ui-secret-id");
    await drawer.locator("#compute-conn-token-secret").fill("as-e2e-ui-secret-val");
    await drawer.getByRole("button", { name: "Save", exact: true }).click();
    await expect(drawer).toBeHidden({ timeout: 10_000 });
    await expect(page.getByText(connName, { exact: true })).toBeVisible();

    // Ensure plaintext secrets never appear anywhere in rendered DOM.
    const bodyText = await page.locator("body").innerText();
    expect(bodyText).not.toContain("ak-e2e-ui-secret-id");
    expect(bodyText).not.toContain("as-e2e-ui-secret-val");

    // Toggle to Dark mode and confirm clean layout with zero overflow.
    await page.getByTestId("theme-toggle").click();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
    await assertNoHorizontalOverflow(page);

    expect(errors).toEqual([]);
  });
});
