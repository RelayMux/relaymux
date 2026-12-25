import { expect, test } from "@playwright/test";
import { useAdminSession } from "./m6-developer-fixtures";

test("publishes YuE2 from an exact catalog match with a reviewed audio-second cost", async ({ page, baseURL }) => {
  const deployment = {
    id: "cdp-publish-auto", slug: "yue2-review", app_name: "yue2-review", artifact_id: "art-modal-yue2-v1",
    connection_id: "ccn-fixture", driver: "modal", revision: 1, health_status: "healthy",
    lifecycle_state: "healthy", base_url: "https://fixture.example.test",
    published_model_id: null as string | null, published_route_id: null as string | null,
  };
  const newDeployment = { ...deployment, id: "cdp-publish-new", slug: "yue2-new", app_name: "yue2-new" };
  const cost = (price: number) => JSON.stringify({
    v: 1, currency: "USD", items: [{ meter: "audio_ms", basis: 1000, tiers: [{ price_micro: price }] }],
  });
  const specCost = JSON.stringify({
    v: 1, currency: "USD", specs: [{ quality: "standard" }, { quality: "high" }],
    items: ["standard", "high"].map((quality, i) => ({
      meter: "audio_ms", basis: 1000, when: { quality },
      tiers: [{ price_micro: i ? 750 : 650 }],
    })),
  });
  const routes = [
    { id: "old-a", provider_name: "Historic A", priority: 3, weight: 25, enabled: true, drain_state: "active", cost_compatible: true, cost_spec_json: cost(500) },
    { id: "old-b", provider_name: "Historic B", priority: 7, weight: 12, enabled: true, drain_state: "active", cost_compatible: true, cost_spec_json: specCost },
  ];
  const model = {
    id: "yue2", display_name: "YuE2 Catalog", modality: "audio", access_mode: "public",
    billing_mode: "items", visible_in_storefront: true, enabled: true,
  };
  const policy = { model_id: "yue2", access_mode: "public", commercial_use_allowed: true, endpoint_protocol: "/v1/audio/music" };
  let changed = false;
  let submitted = 0;
  let storedCost: string | undefined;
  await page.route("**/compute/status", (route) => route.fulfill({ json: { enabled: true, capabilities: [] } }));
  await page.route("**/compute/deployments", (route) => route.fulfill({ json: { data: [deployment, newDeployment] } }));
  await page.route("**/compute/deployments/*/publish-preview*", (route) => {
    const path = new URL(route.request().url()).pathname;
    const isNew = path.includes(newDeployment.id);
    const existing = storedCost ? routes.concat({
      ...routes[0], id: "route-published", cost_spec_json: storedCost,
    }) : routes;
    return route.fulfill({ json: {
      match_kind: isNew ? "none" : storedCost ? "deployment_bound" : "artifact_exact",
      matched_model: isNew ? null : model, target_model_id: isNew ? "" : "yue2", compatible_models: [model],
      existing_routes: isNew ? [] : existing, base_currency: "USD", fx_rate_ppm: 0, margin_floor_bps: 0,
      model_fingerprint: changed ? "review-v2" : "review-v1", min_hold_micro: "19000", artifact_policy: policy,
      retail_items: isNew ? [] : [{ meter: "audio_ms", basis: 1000, tiers: [
        { through: "60000", price_micro: changed ? "8000" : "7000" }, { through: "0", price_micro: "6000" },
      ] }],
    } });
  });
  await page.route("**/compute/deployments/*/publish", (route) => {
    const payload = route.request().postDataJSON();
    if (route.request().url().includes(newDeployment.id)) {
      expect(payload).toMatchObject({
        model_id: "yue2-explicit-new", expect_existing_model: false, min_hold_micro: 20000,
        billing_mode: "items", access_mode: "whitelist_only", visible_in_storefront: false,
      });
      expect(JSON.parse(payload.retail_spec_json).items).toEqual([
        { meter: "audio_ms", basis: 1000, tiers: [{ price_micro: 9000 }] },
      ]);
      expect(payload.cost_spec_json).toBe(cost(500));
      return route.fulfill({ json: {} });
    }
    submitted++;
    expect(payload).toMatchObject({
      model_id: "yue2", expect_existing_model: true, expected_model_fingerprint: changed ? "review-v2" : "review-v1",
      replace_deployment_id: "",
    });
    expect(payload).not.toHaveProperty("fixed_micro");
    expect(payload).not.toHaveProperty("retail_spec_json");
    expect(payload).not.toHaveProperty("access_mode");
    expect(payload.cost_spec_json).toBe(cost(500));
    if (!changed) {
      changed = true;
      return route.fulfill({ status: 409, json: { error: { code: "model_changed_since_preview", message: "stale" } } });
    }
    storedCost = payload.cost_spec_json;
    deployment.published_model_id = "yue2";
    deployment.published_route_id = "route-published";
    deployment.lifecycle_state = "published";
    return route.fulfill({ json: {} });
  });

  await useAdminSession(page, baseURL!);
  await page.goto("/admin/compute");
  await page.getByRole("tab", { name: "Deployments" }).click();
  const open = (slug: string) => page.getByRole("row").filter({ has: page.getByText(slug, { exact: true }) })
    .getByRole("button", { name: "Publish", exact: true }).click();
  await open(deployment.slug);
  const dialog = page.getByRole("dialog");
  const retail = dialog.getByTestId("compute-publish-retail");
  const amount = dialog.locator("#compute-pub-cost-0-0");
  const submit = dialog.getByRole("button", { name: "Validate & Publish" });

  await expect(retail).toContainText("Matched the artifact model ID");
  await expect(retail).toContainText("YuE2 Catalog");
  await expect(retail).toContainText("0.019 USD");
  await expect(retail).toContainText("0.007 USD per second of output audio");
  await expect(retail).toContainText("0.006 USD per second of output audio");
  await expect(dialog.locator("#compute-pub-fixed")).toHaveCount(0);
  await expect(dialog.locator("#compute-replace")).toContainText("Keep other routes");
  await expect(amount).toHaveValue("");
  await submit.click();
  await expect(dialog.getByRole("alert")).toContainText("exact decimal");
  expect(submitted).toBe(0);

  await dialog.locator("#compute-pub-cost-source").click();
  await page.getByRole("option", { name: /Historic B.*USD.*audio/ }).click();
  await expect(amount).toHaveValue("0.00065");
  await expect(dialog.locator("#compute-pub-cost-1-0")).toHaveValue("0.00075");
  await dialog.getByText("Advanced cost specification", { exact: true }).click();
  const rawCost = dialog.locator("#compute-pub-cost");
  expect(JSON.parse(await rawCost.inputValue())).toEqual(JSON.parse(specCost));
  await dialog.getByText("Advanced cost specification", { exact: true }).click();
  await dialog.locator("#compute-pub-cost-source").click();
  await page.getByRole("option", { name: /Historic A.*USD.*audio/ }).click();
  await expect(amount).toHaveValue("0.0005");
  await amount.fill("0.0000001");
  await submit.click();
  await expect(dialog.getByRole("alert")).toContainText("exact decimal");
  expect(submitted).toBe(0);
  await amount.fill("0.0005");
  await expect(dialog.getByText("Estimated cost for 60 seconds of output audio is 0.03 USD.")).toBeVisible();
  await submit.click();
  await expect(dialog.getByRole("alert")).toContainText("The catalog changed");
  await expect(submit).toBeDisabled();
  await dialog.getByRole("button", { name: "Refresh preview and confirm again" }).click();
  await expect(retail).toContainText("0.008 USD per second of output audio");
  await expect(amount).toHaveValue("");
  await amount.fill("0.0005");
  await submit.click();
  await expect(dialog).toBeHidden();
  expect(submitted).toBe(2);

  await open(deployment.slug);
  await expect(retail).toContainText("Matched the deployment's bound model");
  await expect(amount).toHaveValue("0.0005");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await open(newDeployment.slug);
  await expect(dialog.getByText("No exact catalog model matched this deployment.")).toBeVisible();
  await dialog.locator("#compute-pub-mode").click();
  await page.getByRole("option", { name: "Create a new model" }).click();
  await dialog.locator("#compute-pub-model-id").fill("yue2-explicit-new");
  await dialog.locator("#compute-pub-access").click();
  await page.getByRole("option", { name: /whitelist/i }).click();
  await dialog.locator("#compute-pub-audio-sec").fill("0.009");
  await amount.fill("0.0005");
  await submit.click();
  await expect(dialog.getByRole("alert")).toContainText("exact decimal");
  await dialog.locator("#compute-pub-min-hold").fill("0.02");
  await submit.click();
  await expect(dialog).toBeHidden();
});
