import { expect, test, type Page } from "@playwright/test";
import { chooseSelectOption } from "./select";
import {
  adminLogin,
  loginForSession,
  seedUniqueUser,
  uniqueToken,
  type LoginSession,
} from "./m6-developer-fixtures";

interface IssuedKey {
  key: { id: string; allowed_ips: string[] };
  secret: string;
}

let admin: LoginSession;

test.beforeAll(async ({ baseURL }) => {
  admin = await adminLogin(baseURL!, "API key allowlist E2E");
});

async function useSession(page: Page, baseURL: string, session: LoginSession) {
  const [name, value] = session.cookie.split("=");
  await page.context().addCookies([{ name, value, url: baseURL, httpOnly: true }]);
}

function checkBrowserErrors(page: Page) {
  const errors: Array<{ text: string; url?: string }> = [];
  page.on("pageerror", (error) => errors.push({ text: error.message }));
  page.on("console", (msg) => {
    if (msg.type() === "error") errors.push({ text: msg.text(), url: msg.location().url });
  });
  return (invalidRequestURL: string) => {
    // Chromium logs the deliberately exercised HTTP 400 as a failed resource.
    expect(errors.filter(({ text, url }) =>
      url !== invalidRequestURL || !/^Failed to load resource: the server responded with a status of 400\b/.test(text),
    )).toEqual([]);
  };
}

async function checkPage(page: Page, theme: string) {
  await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
  expect(await page.evaluate(() => {
    const brand = (window as Window & { __BRAND__?: { brandName?: string } }).__BRAND__;
    return Boolean(brand?.brandName);
  })).toBe(true);
  await expect.poll(() => page.evaluate(() =>
    document.documentElement.scrollWidth - document.documentElement.clientWidth,
  )).toBeLessThanOrEqual(0);
}

async function submitKeyForm(page: Page, pathname: string, method: string, testId: string) {
  const response = page.waitForResponse((res) =>
    new URL(res.url()).pathname === pathname && res.request().method() === method,
  );
  await page.getByTestId(testId).click();
  return response;
}

async function checkKeyAccess(baseURL: string, secret: string, status: number) {
  const response = await fetch(`${baseURL}/v1/models`, {
    headers: { Authorization: `Bearer ${secret}` },
  });
  expect(response.status).toBe(status);
  if (status === 403) expect(await response.json()).toMatchObject({ error: { code: "ip_not_allowed" } });
}

for (const theme of ["light", "dark"]) {
  test(`Portal key IP allowlist · ${theme}`, async ({ page, baseURL }) => {
    const assertErrors = checkBrowserErrors(page);
    const owner = await seedUniqueUser(baseURL!, admin, "key-ips");
    const user = await loginForSession(baseURL!, owner.email, owner.password, "Portal allowlist E2E");
    await useSession(page, baseURL!, user);
    await page.goto(`/portal/keys?theme=${theme}`);
    const name = uniqueToken("portal-ips");
    await page.getByTestId("portal-open-create-key").click();
    await page.locator("#portal-key-name").fill(name);
    await page.locator("#portal-key-allowed-ips").fill(" 192.0.2.7/24,\n\n2001:db8::1 ");
    await checkPage(page, theme);
    const created = await submitKeyForm(page, "/api/v1/portal/keys", "POST", "portal-create-key-btn");
    expect(created.status()).toBe(201);
    const { key, secret } = await created.json() as IssuedKey;
    expect(key.allowed_ips).toEqual(["192.0.2.0/24", "2001:db8::1"]);
    await page.getByTestId("portal-minted-key-done").click();
    const path = `/api/v1/portal/keys/${key.id}`;
    const row = page.getByRole("row").filter({ has: page.getByText(name, { exact: true }) });
    await expect(row).toContainText("192.0.2.0/24");
    await row.getByTestId("portal-edit-key-btn").click();
    const ips = page.locator("#portal-edit-key-allowed-ips");
    await expect(ips).toHaveValue("192.0.2.0/24\n2001:db8::1");
    await ips.fill("192.0.2.1/99");
    const rejected = await submitKeyForm(page, path, "PUT", "portal-save-key-btn");
    expect(rejected.status()).toBe(400);
    await expect(page.getByRole("dialog").getByRole("alert")).toContainText("Enter valid IPv4 or IPv6");
    await checkPage(page, theme);

    await ips.fill("203.0.113.0/24");
    expect((await submitKeyForm(page, path, "PUT", "portal-save-key-btn")).status()).toBe(200);
    await expect(row).toContainText("203.0.113.0/24");
    await checkKeyAccess(baseURL!, secret, 403);

    await row.getByTestId("portal-edit-key-btn").click();
    await ips.fill("127.0.0.0/8");
    expect((await submitKeyForm(page, path, "PUT", "portal-save-key-btn")).status()).toBe(200);
    await expect(row).toContainText("127.0.0.0/8");
    await checkKeyAccess(baseURL!, secret, 200);

    await row.getByTestId("portal-edit-key-btn").click();
    await ips.clear();
    const cleared = await submitKeyForm(page, path, "PUT", "portal-save-key-btn");
    expect(cleared.status()).toBe(200);
    expect(await cleared.json()).toMatchObject({ allowed_ips: [] });
    await expect(row.getByRole("cell", { name: "Unrestricted", exact: true })).toBeVisible();
    await checkKeyAccess(baseURL!, secret, 200);
    await checkPage(page, theme);
    assertErrors(rejected.url());
  });

  test(`Admin key IP allowlist · ${theme}`, async ({ page, baseURL }) => {
    const assertErrors = checkBrowserErrors(page);
    const owner = await seedUniqueUser(baseURL!, admin, "issued-ips");
    await useSession(page, baseURL!, admin);
    await page.goto(`/admin/users?theme=${theme}`);
    await page.getByRole("tab", { name: "Access Tiers & Keys" }).click();
    const name = uniqueToken("issued-ips");
    await page.getByTestId("issue-admin-key").click();
    await chooseSelectOption(page, page.getByRole("dialog").getByRole("combobox", { name: "Owner" }), owner.email);
    await page.locator("#admin-key-name").fill(name);
    await page.locator("#admin-key-allowed-ips").fill("198.51.100.4/24");
    await checkPage(page, theme);
    const created = await submitKeyForm(page, "/api/v1/admin/keys", "POST", "admin-issue-key-submit");
    expect(created.status()).toBe(201);
    const { key, secret } = await created.json() as IssuedKey;
    expect(key.allowed_ips).toEqual(["198.51.100.0/24"]);
    await checkKeyAccess(baseURL!, secret, 403);

    const row = page.getByRole("row").filter({ has: page.getByText(name, { exact: true }) });
    await expect(row).toContainText("198.51.100.0/24");
    await row.getByTestId("admin-key-edit").click();
    const ips = page.locator("#admin-edit-key-allowed-ips");
    await expect(ips).toHaveValue("198.51.100.0/24");
    const path = `/api/v1/admin/keys/${key.id}`;
    await ips.fill("::1/999");
    const rejected = await submitKeyForm(page, path, "PUT", "admin-edit-key-submit");
    expect(rejected.status()).toBe(400);
    await expect(page.getByRole("dialog").getByRole("alert")).toContainText("Enter valid IPv4 or IPv6");
    await checkPage(page, theme);

    await ips.fill("127.0.0.1");
    await page.locator("#admin-edit-key-rpm").fill("12");
    const saved = await submitKeyForm(page, path, "PUT", "admin-edit-key-submit");
    expect(saved.status()).toBe(200);
    expect(await saved.json()).toMatchObject({ allowed_ips: ["127.0.0.1"], rpm_limit: 12 });
    await expect(row).toContainText("127.0.0.1");
    await checkKeyAccess(baseURL!, secret, 200);
    await page.reload();
    await page.getByRole("tab", { name: "Access Tiers & Keys" }).click();
    await expect(row).toContainText("127.0.0.1");
    await row.getByTestId("admin-key-edit").click();
    await expect(ips).toHaveValue("127.0.0.1");
    await ips.clear();
    const cleared = await submitKeyForm(page, path, "PUT", "admin-edit-key-submit");
    expect(cleared.status()).toBe(200);
    expect(await cleared.json()).toMatchObject({ allowed_ips: [] });
    await expect(row.getByRole("cell", { name: "Unrestricted", exact: true })).toBeVisible();
    await checkPage(page, theme);
    assertErrors(rejected.url());
  });
}
