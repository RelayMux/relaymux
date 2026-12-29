import { expect, test } from "@playwright/test";
import {
  assertNoHorizontalOverflow,
  attachErrorCollector,
  getAdminSession,
  loginForSession,
  seedUniqueUser,
  useAdminSession,
  useSession,
} from "./m6-developer-fixtures";
import { chooseSelectOption } from "./select";

test("Admin multi-unit plan drawer (tokens/requests pure-total + ledger badge) & Portal parallel entitlement cards", async ({
  page,
  baseURL,
}) => {
  const base = baseURL!;
  const errors = attachErrorCollector(page);
  await page.setViewportSize({ width: 1440, height: 900 });

  const admin = await getAdminSession(base);
  const user = await seedUniqueUser(base, admin, "multi-unit-e2e");
  await useAdminSession(page, base);

  await page.goto("/admin/billing?theme=dark", { waitUntil: "domcontentloaded" });
  await expect(page.getByTestId("plans-ledger-currency")).toBeVisible();

  // 1. Create a pure-total Token plan (no 5h/7d limits) through the Admin BillingPlanDrawer UI.
  await page.getByTestId("create-plan").click();
  await expect(page.locator("#plan-name")).toBeVisible();
  const suffix = Date.now().toString(36);
  const tokPlanName = `E2E 5M Token Pack ${suffix}`;
  await page.locator("#plan-name").fill(tokPlanName);
  await chooseSelectOption(page, page.locator("#plan-quota-unit"), /Tokens/i);
  await expect(page.locator("#plan-quota-total")).toHaveValue("5000000");
  await expect(page.locator("#plan-quota-5h")).toHaveValue("");
  await expect(page.locator("#plan-quota-7d")).toHaveValue("");
  await page.locator("#plan-model-weights").fill("gpt-5=2");
  await page.getByTestId("save-plan-btn").click();
  await expect(page.getByText(tokPlanName)).toBeVisible();
  await expect(page.getByText("5,000,000 Tokens").first()).toBeVisible();
  await assertNoHorizontalOverflow(page);

  // 2. Create a pure-total Requests card via Admin API and grant BOTH parallel packs to the user.
  const reqPlanName = `E2E 200 Image Card ${suffix}`;
  const adminHeaders = {
    "Content-Type": "application/json",
    Cookie: admin.cookie,
    "X-CSRF-Token": admin.csrfToken,
  };
  const listRes = await page.request.get(`${base}/api/v1/admin/plans`, { headers: adminHeaders });
  expect(listRes.ok()).toBeTruthy();
  const listBody = (await listRes.json()) as { data: Array<{ id: string; name: string }> };
  const tokPlan = listBody.data.find((p) => p.name === tokPlanName);
  expect(tokPlan).toBeTruthy();

  const reqPlanRes = await page.request.post(`${base}/api/v1/admin/plans`, {
    headers: adminHeaders,
    data: {
      name: reqPlanName,
      price_micro: 9_900_000,
      duration_days: 30,
      quota_unit: "requests",
      quota_total: 200,
      stacking_mode: "parallel",
      model_scope: ["*"],
      enabled: true,
    },
  });
  expect(reqPlanRes.status()).toBe(201);
  const reqPlan = (await reqPlanRes.json()) as { id: string };

  for (const planID of [tokPlan!.id, reqPlan.id]) {
    const grantRes = await page.request.post(`${base}/api/v1/admin/users/${user.id}/subscriptions`, {
      headers: adminHeaders,
      data: { plan_id: planID, source_ref: `e2e:${suffix}:${planID}` },
    });
    expect(grantRes.status()).toBe(201);
  }

  // 3. Create an API key and verify GET /v1/entitlements returns both parallel packs in structured form.
  const keyRes = await page.request.post(`${base}/api/v1/admin/keys`, {
    headers: adminHeaders,
    data: { user_id: user.id, name: "e2e-ent-key" },
  });
  expect(keyRes.status()).toBe(201);
  const keyBody = (await keyRes.json()) as { secret: string };

  const entRes = await page.request.get(`${base}/v1/entitlements`, {
    headers: { Authorization: `Bearer ${keyBody.secret}` },
  });
  expect(entRes.status()).toBe(200);
  const entBody = (await entRes.json()) as { active_entitlements: Array<{ plan: { name: string } }> };
  expect(entBody.active_entitlements).toHaveLength(2);

  // 4. Open Portal Overview & Billing and verify BOTH parallel packs render unit-formatted quotas cleanly.
  const userSess = await loginForSession(base, user.email, user.password, "RelayMux Multi-Unit E2E");
  await useSession(page, base, userSess);
  await page.goto("/portal/overview?theme=dark", { waitUntil: "domcontentloaded" });
  await expect(page.getByText(tokPlanName)).toBeVisible();
  await expect(page.getByText(reqPlanName)).toBeVisible();
  await expect(page.getByText("5,000,000 Tokens").first()).toBeVisible();
  await expect(page.getByText("200 reqs").first()).toBeVisible();
  await assertNoHorizontalOverflow(page);

  await page.goto("/portal/billing?theme=light", { waitUntil: "domcontentloaded" });
  await expect(page.getByText(tokPlanName).first()).toBeVisible();
  await expect(page.getByText(reqPlanName).first()).toBeVisible();
  await assertNoHorizontalOverflow(page);

  expect(errors).toEqual([]);
});
