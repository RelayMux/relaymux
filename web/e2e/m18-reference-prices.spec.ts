import { expect, test } from "@playwright/test";
import { useAdminSession } from "./m6-developer-fixtures";
import { chooseSelectOption } from "./select";
import { randomUUID } from "node:crypto";

const path = "/api/v1/admin/price-reference";

test("M18 live source review and independent retail binding", async ({ page, baseURL }) => {
  test.skip(process.env.RELAYMUX_TEST_LIVE_PRICE_REFERENCES !== "1", "live pricing feed is opt-in");
  const headers = await useAdminSession(page, baseURL!);
  const id = "m18-e2e-" + randomUUID().slice(0, 8);
  const created = await page.request.post("/api/v1/admin/models", { headers, data: {
    id, display_name: id, modality: "llm", billing_mode: "per_token", input_micro_per_1m: 4_800_000,
    access_mode: "public", enabled: true, visible_in_storefront: false,
  } });
  expect(created.ok(), await created.text()).toBeTruthy();
  await page.goto("/admin/models");
  await page.getByRole("button", { name: "Reference prices" }).click();
  const drawer = page.getByRole("dialog", { name: "Reference prices" });
  await drawer.getByTestId("price-ref-tab-sources").click();
  await expect(drawer.getByRole("button", { name: "Refresh now" })).toBeVisible();
  const refreshed = page.waitForResponse((response) =>
    response.url().endsWith(`${path}/sources/openai-standard/refresh`) && response.request().method() === "POST",
  );
  await drawer.getByRole("button", { name: "Refresh now" }).click();
  const refreshResponse = await refreshed;
  expect(refreshResponse.status()).toBe(204);
  await expect.poll(async () => {
    const { data: sources } = await (await page.request.get(`${path}/sources`, { headers })).json();
    return sources.find((item: { official: boolean }) => item.official)?.state.latest_id;
  }).toBeTruthy();
  const verify = drawer.getByRole("button", { name: "Verify reference version" });
  const published = drawer.getByRole("heading", { name: "Publish reference binding" });
  await expect(verify.or(published)).toBeVisible();
  if (await verify.isVisible()) {
    await drawer.getByRole("textbox", { name: "Review reason" }).fill("Checked the live standard table");
    await verify.click();
  }
  await expect(published).toBeVisible();
  const choices = drawer.getByRole("combobox", { name: "Choose exact billing model" });
  await choices.selectOption({ label: "openai · gpt-6.3-astra · global · standard · text · USD" });
  const form = drawer.getByRole("form", { name: "Publish reference binding" });
  await form.getByRole("textbox", { name: "Review reason" }).fill("Non-production publication");
  const catalog = form.getByRole("combobox", { name: "Choose catalog entry" });
  await catalog.selectOption(id);
  await expect(catalog).toHaveValue(id);
  const submit = form.getByRole("button", { name: "Publish reference binding" });
  await expect(submit).toBeEnabled();
  await submit.click();
  await expect(form.getByRole("status")).toContainText("Reference binding published");
  const bindings = await (await page.request.get(`${path}/bindings?purpose=retail`, { headers })).json();
  const binding = bindings.data.find((item: { id: string }) => item.id === id);
  expect(binding.active.selector.model).toBe("gpt-6.3-astra");
  expect(binding.active.version_id).toBeTruthy();
  const publicResponse = await (await page.request.get("/api/v1/public/models")).text();
  expect(publicResponse).not.toContain(binding.active.version_id);
});

for (const theme of ["light", "dark"]) {
  test(`M18 reference price review · ${theme}`, async ({ page, baseURL }) => {
    await useAdminSession(page, baseURL!);
    await page.goto(`/admin/models?theme=${theme}`);
    await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
    const initial = await page.request.get(`${path}/sources`);
    expect(initial.ok()).toBeTruthy();
    const { data } = await initial.json();
    expect(data.map(({ id, official }: { id: string; official: boolean }) => [id, official])).toEqual([
      ["openai-standard", true], ["litellm-discovery", false],
    ]);

    const version = {
      id: "fixture-version", digest: "a".repeat(64), parser_version: 1, entry_count: 1,
      observed_at: 1_798_099_200, reviewed_at: 0, effective_at: 0, review_reason: "",
    };
    const patchedSources = data.map((src: { official: boolean; state: object }) => src.official ? {
      ...src, stale: false, state: { ...src.state, latest_id: version.id, last_success: version.observed_at, last_error: "" }, versions: [version],
    } : src);
    await page.route(`**${path}/sources`, (route) => route.fulfill({ json: { data: patchedSources } }));
    await page.route(`**${path}/catalog?*`, async (route) => {
      const response = await route.fetch();
      const body = await response.json();
      await route.fulfill({ response, json: { ...body, sources: patchedSources } });
    });
    await page.route(`**${path}/versions/${version.id}?*`, (route) => route.fulfill({ json: {
      version, total: 1, offset: 0, summary: { raised: 1 }, entries: [{
        status: "raised", key: { vendor: "openai", model: "fixture-model", meter: "input_tokens", unit: "token" },
        before: { raw: "$8.00", state: "priced" }, after: { raw: "$9.00", state: "priced" },
      }],
    } }));
    await page.route(`**${path}/versions/${version.id}/verify`, async (route) => {
      expect(route.request().method()).toBe("POST");
      expect(route.request().postDataJSON()).toEqual({ digest: version.digest, reason: "Compared with standard price table", effective_at: 0 });
      version.reviewed_at = version.observed_at;
      version.effective_at = version.observed_at;
      version.review_reason = "Compared with standard price table";
      await route.fulfill({ status: 204 });
    });

    await page.getByRole("button", { name: "Reference prices" }).click();
    const drawer = page.getByRole("dialog", { name: "Reference prices" });
    await drawer.getByTestId("price-ref-tab-sources").click();
    await expect(drawer.getByText("Increased 1")).toBeVisible();
    const row = drawer.getByRole("row", { name: /fixture-model/ });
    await expect(row).toContainText("$8.00");
    await expect(row).toContainText("$9.00");
    const verify = drawer.getByRole("button", { name: "Verify reference version" });
    await expect(verify).toBeDisabled();
    await drawer.getByRole("textbox", { name: "Review reason" }).fill("Compared with standard price table");
    await verify.click();
    await expect(drawer.getByText("Verified", { exact: true })).toBeVisible();
    await expect(drawer.getByText("Official price effective time", { exact: false })).toBeVisible();
    await chooseSelectOption(page, drawer.getByRole("combobox", { name: "Source document" }), "LiteLLM · discovery");
    await expect(drawer.getByText("Awaiting the first successful check")).toBeVisible();
    await expect(verify).toHaveCount(0);
    await page.keyboard.press("Escape");
    await expect(drawer).toBeHidden();
  });
}
