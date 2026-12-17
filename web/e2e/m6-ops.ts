import { expect, type Locator, type Page } from "@playwright/test";

/**
 * Opens an Admin create CTA and verifies its form is not always-open inline:
 * the CTA click opens an accessible dialog containing at least one form control.
 */
async function openCreateCtaDialog(page: Page, testId: string): Promise<Locator> {
  const cta = page.getByTestId(testId);
  await expect(cta).toBeVisible({ timeout: 15_000 });
  await expect(cta).toBeEnabled({ timeout: 15_000 });
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await cta.scrollIntoViewIfNeeded();
  await cta.click();

  const dialog = page.getByRole("dialog");
  await expect(dialog).toBeVisible({ timeout: 10_000 });
  await expect(dialog).toHaveAccessibleName(/\S/);
  await expect(dialog.locator("input:not([type=hidden]), select, textarea").first()).toBeVisible();
  return dialog;
}

async function closeCreateCtaDialog(dialog: Locator): Promise<void> {
  const closeButton = dialog.getByRole("button", { name: /close/i }).first();
  await expect(closeButton).toBeVisible();
  await closeButton.click();
  await expect(dialog).toBeHidden({ timeout: 10_000 });
}

/**
 * Verifies that an Admin create CTA opens an accessible dialog containing a form
 * (no always-open inline form), and that the dialog can be closed via its
 * accessible close control.
 */
export async function assertCreateCtaFlow(page: Page, testId: string): Promise<void> {
  const dialog = await openCreateCtaDialog(page, testId);
  await closeCreateCtaDialog(dialog);
}

/** Verifies the Mint Redemption Code Batch CTA opens its titled drawer and closes it. */
export async function assertMintBatchCtaFlow(page: Page): Promise<void> {
  const dialog = await openCreateCtaDialog(page, "create-batch");
  await expect(
    dialog.getByText("Mint Redemption Code Batch", { exact: true }).first(),
  ).toBeVisible();
  await closeCreateCtaDialog(dialog);
}

/**
 * Fills a live filter input and waits for the corresponding GET query to hit the
 * real backend with the expected query parameters.
 */
export async function fillAndWaitForQuery(
  page: Page,
  testId: string,
  pathname: string,
  value: string,
  expectedParams: Record<string, string>,
): Promise<void> {
  const input = page.getByTestId(testId);
  await expect(input).toBeVisible({ timeout: 15_000 });
  const responsePromise = page.waitForResponse(
    (response) => {
      const url = new URL(response.url());
      if (response.request().method() !== "GET" || url.pathname !== pathname) return false;
      return Object.entries(expectedParams).every(
        ([key, expected]) => url.searchParams.get(key) === expected,
      );
    },
    { timeout: 15_000 },
  );
  await input.fill(value);
  const response = await responsePromise;
  expect(response.status()).toBe(200);
  await expect(input).toHaveValue(value);
}
