import { expect, test } from "@playwright/test";
import { useAdminSession } from "./m6-developer-fixtures";
import { chooseSelectOption } from "./select";

const path = "/api/v1/admin/price-reference";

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
      observed_at: 1_798_099_200, reviewed_at: 0, review_reason: "",
    };
    await page.route(`**${path}/sources`, (route) => route.fulfill({ json: {
      data: data.map((src: { official: boolean; state: object }) => src.official ? {
        ...src, stale: false, state: { ...src.state, latest_id: version.id, last_success: version.observed_at }, versions: [version],
      } : src),
    } }));
    await page.route(`**${path}/versions/${version.id}?*`, (route) => route.fulfill({ json: {
      version, total: 1, offset: 0, summary: { raised: 1 }, entries: [{
        status: "raised", key: { vendor: "openai", model: "fixture-model", meter: "input_tokens", unit: "token" },
        before: { raw: "$8.00", state: "priced" }, after: { raw: "$9.00", state: "priced" },
      }],
    } }));
    await page.route(`**${path}/versions/${version.id}/verify`, async (route) => {
      expect(route.request().method()).toBe("POST");
      expect(route.request().postDataJSON()).toEqual({ digest: version.digest, reason: "Compared with standard price table" });
      version.reviewed_at = version.observed_at;
      version.review_reason = "Compared with standard price table";
      await route.fulfill({ status: 204 });
    });

    await page.getByRole("button", { name: "Reference prices" }).click();
    const drawer = page.getByRole("dialog", { name: "Reference prices" });
    await expect(drawer.getByText("Increased 1")).toBeVisible();
    const row = drawer.getByRole("row", { name: /fixture-model/ });
    await expect(row).toContainText("$8.00");
    await expect(row).toContainText("$9.00");
    const verify = drawer.getByRole("button", { name: "Verify reference version" });
    await expect(verify).toBeDisabled();
    await drawer.getByRole("textbox", { name: "Review reason" }).fill("Compared with standard price table");
    await verify.click();
    await expect(drawer.getByText("Verified", { exact: true })).toBeVisible();
    await chooseSelectOption(page, drawer.getByRole("combobox", { name: "Source document" }), "LiteLLM · discovery");
    await expect(drawer.getByText("Awaiting the first successful check")).toBeVisible();
    await expect(verify).toHaveCount(0);
    await page.keyboard.press("Escape");
    await expect(drawer).toBeHidden();
  });
}
