import { expect, test } from "@playwright/test";
import { useAdminSession } from "./m6-developer-fixtures";

test("Modal onboarding checks readiness first and retries the persisted connection", async ({ page, baseURL }, testInfo) => {
  const workspaceName = "Studio " + testInfo.project.name;
  let ready = false;
  let secretRequests = 0;
  const verifyURLs: string[] = [];
  await page.route("**/compute/modal/readiness", (route) => route.fulfill(ready
    ? { json: { ok: true } }
    : { status: 503, json: { ok: false, error: "gateway and launcher release versions differ", error_category: "launcher" } }));
  await page.route("**/compute/modal/discover", (route) => {
    expect(route.request().postDataJSON()).toMatchObject({ egress_mode: "direct", proxy_id: null });
    return route.fulfill({ json: {
      workspace_id: "ta-iter4-single-" + Date.now(), workspace_name: workspaceName, environments: [{ name: "production" }],
    } });
  });
  await page.route("**/compute/modal/secrets", (route) => {
    secretRequests++;
    return route.fulfill({ status: 502, json: { error_category: "unknown" } });
  });
  await page.route("**/compute/connections/*/verify", (route) => {
    verifyURLs.push(route.request().url());
    return route.fulfill(verifyURLs.length === 1
      ? { status: 502, json: { error: "Proxy offline", error_category: "proxy" } }
      : { json: { job: { status: "succeeded" } } });
  });
  await useAdminSession(page, baseURL!);
  await page.goto("/admin/compute");
  await page.getByRole("tab", { name: "Connections" }).click();
  await page.getByRole("button", { name: "Add Connection" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByText("gateway and launcher release versions differ")).toBeVisible();
  await expect(dialog.locator("#compute-conn-token-id")).toHaveCount(0);
  ready = true;
  await dialog.getByRole("button", { name: "Retry launcher check" }).click();
  await dialog.locator("#compute-conn-token-id").fill("ak-offline-one");
  await dialog.locator("#compute-conn-token-secret").fill("as-offline-one");
  await dialog.getByRole("button", { name: "Discover workspace and environments" }).click();
  await expect(dialog.locator("#compute-conn-name")).toHaveValue(workspaceName + " / production");
  const createResponse = page.waitForResponse((response) =>
    response.url().endsWith("/compute/connections") && response.request().method() === "POST");
  await dialog.getByRole("button", { name: "Save and verify" }).click();
  const created = await (await createResponse).json();
  expect(created).toMatchObject({ environment_name: "production", egress_mode: "direct" });
  expect(JSON.stringify(created)).not.toContain("as-offline-one");
  await expect(dialog.getByText("The selected proxy is unavailable.")).toBeVisible();
  await expect(dialog.getByText("Connection saved. Retry verification on this connection.")).toBeVisible();
  await dialog.getByRole("button", { name: "Retry verification" }).click();
  await expect(dialog).toBeHidden();
  expect(verifyURLs).toEqual(Array(2).fill(baseURL + "/api/v1/admin/compute/connections/" + created.id + "/verify"));
  expect(secretRequests).toBe(0);
  await expect(page.getByText(workspaceName + " / production", { exact: true })).toHaveCount(1);
});

test("Modal discovery discards late responses and requires an explicit environment", async ({ page, baseURL }) => {
  let releaseOldRequest: () => void = () => {};
  const oldRequest = new Promise<void>((resolve) => { releaseOldRequest = resolve; });
  let oldResponse: Promise<void> | undefined;
  let markOldRequestStarted: () => void = () => {};
  const oldRequestStarted = new Promise<void>((resolve) => { markOldRequestStarted = resolve; });
  await page.route("**/compute/modal/readiness", (route) => route.fulfill({ json: { ok: true } }));
  await page.route("**/compute/modal/discover", async (route) => {
    const { token_id } = route.request().postDataJSON();
    if (token_id === "old-token") {
      oldResponse = oldRequest.then(() => route.fulfill({ json: {
        workspace_id: "ta-old", workspace_name: "Old account", environments: [{ name: "old" }],
      } }).catch(() => {}));
      markOldRequestStarted();
      await oldResponse;
      return;
    }
    await route.fulfill({ json: {
      workspace_id: "ta-current", workspace_name: "Current account",
      environments: token_id === "empty-token" ? [] : [
        { name: "used", bound_connection_id: "ccn_bound", bound_connection_name: "Existing account" },
        { name: "stage" }, { name: "production" },
      ],
    } });
  });
  const queriedEnvironments: string[] = [];
  await page.route("**/compute/modal/secrets", (route) => {
    const { environment_name, workspace_id } = route.request().postDataJSON();
    expect(workspace_id).toBe("ta-current");
    queriedEnvironments.push(environment_name);
    return environment_name === "production"
      ? route.fulfill({ status: 502, json: { error_category: "unknown" } })
      : route.fulfill({ json: { secret_names: ["registry-stage"] } });
  });
  await useAdminSession(page, baseURL!);
  await page.goto("/admin/compute");
  await page.getByRole("tab", { name: "Connections" }).click();
  await page.getByRole("button", { name: "Add Connection" }).click();
  const dialog = page.getByRole("dialog");
  const token = dialog.locator("#compute-conn-token-id");
  const discover = dialog.getByRole("button", { name: "Discover workspace and environments" });
  const save = dialog.getByRole("button", { name: "Save and verify" });
  await token.fill("old-token");
  await dialog.locator("#compute-conn-token-secret").fill("offline-secret");
  await discover.click();
  await oldRequestStarted;
  await token.fill("empty-token");
  await discover.click();
  await expect(dialog.getByText("This workspace returned no environments.")).toBeVisible();
  await expect(save).toBeDisabled();
  await token.fill("current-token");
  await dialog.locator("#compute-conn-name").fill("My chosen name");
  await discover.click();
  await expect(dialog.locator("#compute-conn-workspace")).toHaveValue("ta-current");
  releaseOldRequest();
  await oldResponse;
  await expect(dialog.locator("#compute-conn-workspace")).toHaveValue("ta-current");
  await expect(save).toBeDisabled();
  const environment = dialog.locator("#compute-conn-environment");
  await environment.click();
  await expect(page.getByRole("option", { name: "used · Bound to Existing account" })).toHaveAttribute("data-disabled", "");
  await page.getByRole("option", { name: "stage", exact: true }).click();
  await expect(dialog.locator("#compute-conn-name")).toHaveValue("My chosen name");
  await dialog.getByRole("button", { name: "Optional credentials" }).click();
  const secret = dialog.locator("#compute-conn-pull-ref");
  await expect(secret).toBeEnabled();
  await secret.click();
  await page.getByRole("option", { name: "registry-stage" }).click();
  await environment.click();
  await page.getByRole("option", { name: "production", exact: true }).click();
  await expect(dialog.getByText(/Could not list Secret names/)).toBeVisible();
  await expect(secret).not.toContainText("registry-stage");
  await expect(save).toBeEnabled();
  expect(queriedEnvironments).toEqual(["stage", "production"]);
  await token.fill("changed-token");
  await expect(dialog.locator("#compute-conn-workspace")).toHaveCount(0);
  await expect(save).toBeDisabled();
});
