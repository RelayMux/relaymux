import { readFile } from "node:fs/promises";
import { expect, test, type Page } from "@playwright/test";
import {
  apiRequestWithSession, assertNoHorizontalOverflow, attachErrorCollector, getAdminSession,
  loginForSession, seedUniqueUser, uniqueToken, useAdminSession, useSession, type LoginSession,
} from "./m6-developer-fixtures";

const settingsPath = "/api/v1/admin/settings";
const batchPath = "/api/v1/admin/redeem-batches";

async function adminWrite<T>(base: string, admin: LoginSession, method: string, path: string, status: number, body?: unknown) {
  const res = await apiRequestWithSession<T>(base, admin, method, path, body);
  expect(res.status, `${method} ${path}`).toBe(status);
  return res.data;
}

async function savePurchaseUrl(page: Page) {
  const saved = page.waitForResponse((res) => new URL(res.url()).pathname === settingsPath && res.request().method() === "PUT");
  await page.getByRole("button", { name: "Save Purchase Link", exact: true }).click();
  expect((await saved).status()).toBe(200);
  await expect(page.getByText("Purchase link saved.", { exact: true })).toBeVisible();
}

async function assertDownload(page: Page, format: "txt" | "csv", batchId: string, contents: string) {
  const pending = page.waitForEvent("download");
  await page.getByTestId(`download-redeem-${format}`).click();
  const download = await pending;
  expect(download.suggestedFilename()).toBe(`${batchId}.${format}`);
  const file = await readFile(await download.path());
  expect(file.equals(Buffer.from(contents, "utf8")), `${format} export preserves expected bytes`).toBe(true);
}

for (const theme of ["light", "dark"] as const) {
  test(`M14 redeem-only billing, purchase link, and one-time exports · ${theme}`, async ({ page, browser, baseURL }, testInfo) => {
    test.setTimeout(100_000);
    const base = baseURL!;
    const admin = await getAdminSession(base);
    const { settings, paymux, console_config: original } = await adminWrite<{
      settings: { revision: number; base_currency: string };
      paymux: { enabled: boolean };
      console_config: { portal_modules: Record<string, boolean>; redeem_purchase_url?: string };
    }>(base, admin, "GET", settingsPath, 200);
    const updateSettings = (body: unknown) => adminWrite(base, admin, "PUT", settingsPath, 200, body);
    const { viewport, isMobile, hasTouch } = testInfo.project.use;
    const customerContext = await browser.newContext({ baseURL, viewport, isMobile, hasTouch });
    const customer = await customerContext.newPage();
    const errors = [attachErrorCollector(page), attachErrorCollector(customer)];
    const plan = {
      name: uniqueToken("M14 redeem plan"), price_micro: 8_000_000, duration_days: 30,
      quota_5h_micro: 1_000_000, quota_7d_micro: 5_000_000, model_scope: ["*"], enabled: true,
    };
    const purchaseUrl = `${base}/health?source=redeem`;
    let seededPlan: { id: string; revision: number } | undefined;
    let batchId = "";

    try {
      await updateSettings({
        ...(!settings.base_currency ? { commerce: { revision: settings.revision, base_currency: "CNY", sync_fx: false } } : {}),
        paymux: { enabled: false },
        console_config: { portal_modules: { plans: true, billing: true, overview: true }, redeem_purchase_url: "" },
      });
      seededPlan = await adminWrite<{ id: string; revision: number }>(base, admin, "POST", "/api/v1/admin/plans", 201, plan);
      const buyer = await seedUniqueUser(base, admin, "m14-redeem");
      const buyerSession = await loginForSession(base, buyer.email, buyer.password, "M14 redeem buyer");
      await useSession(customer, base, buyerSession);
      await useSession(page, base, admin);

      await customer.goto(`/portal?theme=${theme}`);
      await expect(customer.locator("html")).toHaveAttribute("data-theme", theme);
      await customer.getByRole("button", { name: "Redeem Code", exact: true }).click();
      const redeem = customer.getByTestId("portal-redeem-card");
      const buy = customer.getByTestId("portal-buy-code-link");
      const topup = customer.getByTestId("portal-online-topup");
      const orderHistory = customer.getByTestId("portal-order-history");
      await expect(redeem).toBeVisible();
      await expect(topup).toHaveCount(0);
      await expect(orderHistory).toHaveCount(0);
      await expect(buy).toHaveCount(0);
      const orderWrites: string[] = [];
      customer.on("request", (req) => {
        if (req.method() === "POST" && new URL(req.url()).pathname === "/api/v1/portal/orders") orderWrites.push(req.url());
      });
      const planCard = customer.getByTestId("portal-plan-card").filter({ hasText: plan.name });
      await planCard.getByRole("button", { name: "Redeem Code", exact: true }).click();
      await expect(redeem.locator("#portal-redeem-input")).toBeFocused();
      expect(orderWrites).toEqual([]);
      await assertNoHorizontalOverflow(customer);

      await page.goto(`/admin/settings/announcements?theme=${theme}`);
      const input = page.getByTestId("console-redeem-purchase-url");
      await input.fill("https://codes.example.test/buy?api_key=fixture");
      await page.getByRole("button", { name: "Save Purchase Link", exact: true }).click();
      await expect(input).toHaveAttribute("aria-invalid", "true");
      await input.fill(` ${purchaseUrl} `);
      await savePurchaseUrl(page);
      await expect(input).toHaveValue(purchaseUrl);
      await customer.reload();
      await expect(buy).toBeVisible();
      await expect(buy).toHaveText("Buy Code");
      await expect(buy).toHaveAttribute("href", purchaseUrl);
      await expect(buy).toHaveAttribute("target", "_blank");
      await expect(buy).toHaveAttribute("rel", "noopener noreferrer");
      await assertNoHorizontalOverflow(customer);
      await input.clear();
      await savePurchaseUrl(page);
      await customer.reload();
      await expect(redeem).toBeVisible();
      await expect(buy).toHaveCount(0);
      await assertNoHorizontalOverflow(page);

      await updateSettings({ console_config: { portal_modules: { plans: false } } });
      await page.goto(`/admin/billing?theme=${theme}`);
      await expect(page.getByRole("tab", { name: "Redeem", exact: true })).toHaveAttribute("aria-selected", "true");
      await page.getByTestId("create-batch").click();
      const drawer = page.getByRole("dialog");
      await drawer.locator("#redeem-count").fill("2");
      const minted = page.waitForResponse((res) => new URL(res.url()).pathname === batchPath && res.request().method() === "POST");
      await drawer.getByRole("button", { name: "Generate Codes", exact: true }).click();
      const response = await minted;
      expect(response.status()).toBe(201);
      const payload = await response.json() as { batch: { id: string; amount_micro: number }; codes: string[]; csv: string };
      batchId = payload.batch.id;
      expect(payload.codes.length).toBe(2);
      await expect(drawer).toBeHidden();
      await expect(page.getByText("One-Time Code Export", { exact: true })).toBeVisible();
      await assertDownload(page, "txt", batchId, `${payload.codes.join("\n")}\n`);
      await assertDownload(page, "csv", batchId, payload.csv);
      const balance = async () => {
        const result = await apiRequestWithSession<{ balance_micro: number }>(base, buyerSession, "GET", "/api/v1/portal/overview");
        expect(result.status).toBe(200);
        return result.data.balance_micro;
      };
      const redeemPath = "/api/v1/portal/redeem";
      const before = await balance();
      const submitted = customer.waitForResponse((res) =>
        new URL(res.url()).pathname === redeemPath && res.request().method() === "POST");
      await customer.locator("#portal-redeem-input").fill(payload.codes[0]);
      await customer.getByTestId("portal-redeem-btn").click();
      expect((await submitted).status()).toBe(200);
      await expect(customer.getByTestId("portal-billing-status")).toContainText("Redeemed into wallet");
      expect(await balance()).toBe(before + payload.batch.amount_micro);
      const duplicate = await apiRequestWithSession<{ error: { code: string } }>(
        base, buyerSession, "POST", redeemPath, { code: payload.codes[0] });
      expect(duplicate.status).toBe(400);
      expect(duplicate.data.error.code).toBe("invalid_redeem_code");
      expect(await balance()).toBe(before + payload.batch.amount_micro);
      await expect(topup).toHaveCount(0);
      await expect(orderHistory).toHaveCount(0);
      expect(orderWrites).toEqual([]);
      await assertNoHorizontalOverflow(page);

      let releaseSettings!: () => void;
      const delayedSettings = new Promise<void>((resolve) => {
        releaseSettings = resolve;
      });
      await page.route(`**${settingsPath}`, async (route) => {
        await delayedSettings;
        await route.continue();
      });
      const settingsLoaded = page.waitForResponse((res) => new URL(res.url()).pathname === settingsPath && res.ok());
      const ordersTab = page.getByRole("tab", { name: "Orders", exact: true });
      try {
        await page.reload({ waitUntil: "domcontentloaded" });
        await ordersTab.click();
      } finally {
        releaseSettings();
      }
      await settingsLoaded;
      await expect(page.getByTestId("billing-orders-panel")).toBeVisible();
      await expect(ordersTab).toHaveAttribute("aria-selected", "true");
      await expect(page.getByTestId("download-redeem-txt")).toHaveCount(0);
      expect(errors.flat()).toEqual([]);
    } finally {
      const cleanup = await Promise.allSettled([
        customerContext.close(),
        updateSettings({ paymux: { enabled: paymux.enabled }, console_config: {
          portal_modules: original.portal_modules, redeem_purchase_url: original.redeem_purchase_url ?? "",
        } }),
        ...(seededPlan ? [adminWrite(base, admin, "PUT", `/api/v1/admin/plans/${seededPlan.id}`, 200,
          { ...plan, revision: seededPlan.revision, enabled: false })] : []),
        ...(batchId ? [adminWrite(base, admin, "POST", `${batchPath}/${batchId}/revoke`, 200)] : []),
      ]);
      const failures = cleanup.flatMap((result) => result.status === "rejected" ? [result.reason] : []);
      if (failures.length) throw new AggregateError(failures, "M14 redeem fixture cleanup failed");
    }
  });

  test(`M14 renamed multimodal adapters retain the contract test · ${theme}`, async ({ page, baseURL }) => {
    await useAdminSession(page, baseURL!);
    const errors = attachErrorCollector(page);
    await page.goto(`/admin/plugins?theme=${theme}`);
    await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
    const main = page.locator("main");
    await expect(main.getByRole("heading", { name: "Adapters & Tasks", exact: true })).toBeVisible();
    await expect(main.getByText("Multimodal Adapters", { exact: true })).toBeVisible();
    await expect(main.getByText(/Goja/i)).toHaveCount(0);
    await page.getByTestId("create-plugin").click();
    const drawer = page.getByRole("dialog");
    await expect(drawer.getByLabel("Adapter Script (JS Sandbox)", { exact: true })).toBeVisible();
    await expect(drawer.getByText(/Goja/i)).toHaveCount(0);
    await page.keyboard.press("Escape");
    await expect(drawer).toBeHidden();
    const pending = page.waitForResponse((res) => new URL(res.url()).pathname === "/api/v1/admin/plugins/fal-video/test");
    await page.getByTestId("test-plugin-fal-video").click();
    expect((await pending).status()).toBe(200);
    const report = page.getByTestId("plugin-test-report");
    await expect(report).toContainText("CONTRACT PASS");
    await expect(report.getByText(/Goja/i)).toHaveCount(0);
    await page.getByTestId("locale-toggle").click();
    await expect(main.getByRole("heading", { name: "适配器与任务", exact: true })).toBeVisible();
    await expect(main.getByText("多模态适配器", { exact: true })).toBeVisible();
    await page.getByTestId("create-plugin").click();
    await expect(drawer.getByLabel("适配器脚本（JS 沙箱）", { exact: true })).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(drawer).toBeHidden();
    await assertNoHorizontalOverflow(page);
    expect(errors).toEqual([]);
  });
}
