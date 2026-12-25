import { expect, test, type Page } from "@playwright/test";
import { chooseSelectOption } from "./select";
import { useAdminSession } from "./m6-developer-fixtures";

function trackErrors(page: Page) {
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("console", (message) => {
    if (message.type() === "error") errors.push(message.text());
  });
  return errors;
}

async function expectNoOverflow(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth))
    .toBeLessThanOrEqual(1);
}

for (const theme of ["light", "dark"]) {
  test(`outbound presets, write-only credentials and protocol examples · ${theme}`, async ({ page, baseURL }, info) => {
    const csrf = await useAdminSession(page, baseURL!);
    const errors = trackErrors(page);
    const name = `T5 profile ${info.project.name} ${theme}`;
    const model = `t5-rank-${info.project.name}-${theme}`;
    const synthetic = "offline-entra-fixture";
    let providerId = "";

    try {
      await page.goto(`/admin/providers?theme=${theme}`);
      await page.getByTestId("create-provider").click();
      const dialog = page.getByRole("dialog").filter({ has: page.locator("#provider-name") });
      await dialog.locator("#provider-name").fill(name);
      const preset = dialog.getByTestId("provider-outbound-preset");
      await chooseSelectOption(page, preset, /Baidu Qianfan/);
      await expect(dialog.locator("#provider-version-prefix")).toHaveValue("/v2");
      await chooseSelectOption(page, preset, /Zhipu/);
      await expect(dialog.locator("#provider-version-prefix")).toHaveValue("/api/paas/v4");
      await chooseSelectOption(page, preset, /vLLM/);
      await expect(dialog.getByRole("combobox", { name: "Streaming usage" })).toContainText("Omit stream_options");
      await chooseSelectOption(page, preset, /Volcengine Ark/);
      await expect(dialog.locator("#provider-version-prefix")).toHaveValue("/api/v3");
      await expect(dialog.locator("#provider-base-url")).toHaveValue("https://ark.cn-beijing.volces.com");
      const protocol = dialog.locator("#provider-protocol");
      await chooseSelectOption(page, protocol, "openai_responses");
      await chooseSelectOption(page, preset, /Baidu Qianfan/);
      await expect(protocol).toContainText("openai_responses");
      await expect(dialog.locator("#provider-version-prefix")).toHaveValue("/v2");
      await chooseSelectOption(page, preset, /Volcengine Ark/);
      await dialog.locator("#provider-base-url").fill("http://127.0.0.1:65534");
      const createdPromise = page.waitForResponse((res) => res.url().endsWith("/admin/providers") && res.request().method() === "POST");
      await dialog.getByRole("button", { name: "Add Provider", exact: true }).click();
      const created = await createdPromise;
      expect(created.status()).toBe(201);
      const row = await created.json() as { id: string; outbound_profile: unknown };
      providerId = row.id;
      expect(row).toMatchObject({
        protocol_type: "openai_responses",
        outbound_profile: { path_mode: "prefix", version_prefix: "/api/v3" },
      });
      await expect(dialog).toBeHidden();

      const edit = page.getByRole("button", { name: `Edit ${name}`, exact: true });
      await edit.click();
      await chooseSelectOption(page, preset, /Baidu Qianfan/);
      await expect(protocol).toContainText("openai_responses");
      await expect(dialog.locator("#provider-base-url")).toHaveValue("http://127.0.0.1:65534");
      const update = () => page.waitForResponse((res) => res.request().method() === "PUT" && res.url().endsWith("/admin/providers/" + providerId));
      const genericUpdate = update();
      await dialog.getByRole("button", { name: "Update Provider", exact: true }).click();
      const genericSaved = await genericUpdate;
      expect(genericSaved.status()).toBe(200);
      expect(await genericSaved.json()).toMatchObject({
        protocol_type: "openai_responses",
        outbound_profile: { path_mode: "prefix", version_prefix: "/v2" },
      });
      await expect(dialog).toBeHidden();
      await edit.click();
      await chooseSelectOption(page, preset, /AWS Bedrock/);
      await expect(protocol).toContainText("anthropic");
      await expect(dialog.locator("#provider-aws-region")).toBeVisible();
      await chooseSelectOption(page, preset, /Google Vertex AI/);
      await expect(protocol).toContainText("gemini");
      await expect(dialog.locator("#provider-vertex-project")).toBeVisible();
      await expect(dialog.locator("#provider-vertex-location")).toHaveValue("global");
      await chooseSelectOption(page, preset, /Azure OpenAI · Deployment/);
      await expect(protocol).toContainText("openai_chat");
      await chooseSelectOption(page, protocol, "openai_responses");
      await chooseSelectOption(page, preset, /Azure OpenAI · \/openai\/v1/);
      await expect(protocol).toContainText("openai_responses");
      await chooseSelectOption(page, preset, /Azure OpenAI · Deployment/);
      await expect(protocol).toContainText("openai_responses");
      await dialog.locator("#provider-azure-deployment").fill("offline-deployment");
      await dialog.locator("#provider-azure-version").fill("2024-10-21");
      await chooseSelectOption(page, dialog.getByRole("combobox", { name: "Cloud authentication mode" }), "entra");
      const credential = dialog.locator("#provider-auth-config");
      await expect(credential).toHaveAttribute("type", "password");
      await credential.fill(JSON.stringify({ access_token: synthetic }));
      await expectNoOverflow(page);
      const savedPromise = update();
      await dialog.getByRole("button", { name: "Update Provider", exact: true }).click();
      const saved = await savedPromise;
      expect(saved.status()).toBe(200);
      const responseText = await saved.text();
      expect(responseText).not.toContain(synthetic);
      expect(JSON.parse(responseText)).toMatchObject({
        has_auth_config: true,
        protocol_type: "openai_responses",
        outbound_profile: {
          cloud_provider: "azure", auth_mode: "entra",
          azure: { api: "deployment", deployment: "offline-deployment", api_version: "2024-10-21" },
        },
      });
      await expect(dialog).toBeHidden();

      await edit.click();
      await expect(credential).toHaveValue("");
      await expect(dialog.locator("#provider-azure-deployment")).toHaveValue("offline-deployment");
      await expect(dialog.getByText(/Leave blank to keep/)).toBeVisible();
      const keepPromise = update();
      await dialog.getByRole("button", { name: "Update Provider", exact: true }).click();
      const kept = await keepPromise;
      expect(kept.status()).toBe(200);
      expect(kept.request().postDataJSON()).not.toHaveProperty("auth_config");
      expect(await kept.json()).toMatchObject({ has_auth_config: true });
      await expect(dialog).toBeHidden();

      const seeded = await page.request.post("/api/v1/admin/models", {
        headers: csrf,
        data: { id: model, display_name: "T5 Offline Ranker", modality: "rerank", billing_mode: "per_call",
          fixed_micro: 1000, enabled: true, visible_in_storefront: true },
      });
      expect(seeded.ok()).toBe(true);
      await page.goto(`/models?theme=${theme}`);
      await page.getByRole("tab", { name: /^Rerank/ }).click();
      await page.getByTestId("docs-view-table").click();
      await expect(page.getByText(model, { exact: true }).first()).toBeVisible();
      await expect(page.getByText("POST /v1/rerank", { exact: true }).first()).toBeVisible();

      await page.goto(`/docs/quickstart?theme=${theme}&example=speech#api-examples`);
      const examples = page.getByTestId("docs-api-examples");
      await expect(examples).toContainText("POST /v1/audio/speech");
      await expect(examples).toContainText("speech.mp3");
      await expect(examples).toContainText("Accept: application/json");
      await chooseSelectOption(page, examples.getByTestId("docs-api-operation"), "Translate audio");
      await expect(examples).toContainText("file=@recording.wav");
      await chooseSelectOption(page, examples.getByTestId("docs-api-operation"), "Generate audio");
      await expect(examples).toContainText("POST /v1/audio/generations");
      await expect(examples).toContainText("/v1/tasks/{id}");
      await chooseSelectOption(page, examples.getByTestId("docs-api-operation"), "Generate music");
      await expect(examples).toContainText("POST /v1/audio/music");
      await expectNoOverflow(page);

      await page.goto(`/portal/playground?theme=${theme}`);
      const playground = page.getByTestId("portal-playground");
      await playground.getByRole("tab", { name: "Embeddings and rerank", exact: true }).click();
      await expect(playground.locator("#playground-retrieval-model")).toContainText(model);
      await page.route("**/v1/rerank", async (route) => {
        expect(route.request().postDataJSON()).toMatchObject({
          model, query: "account help", documents: ["Reset password", "Billing"],
        });
        await route.fulfill({ json: { model, results: [{ index: 0, relevance_score: 0.94 }] } });
      });
      await playground.getByTestId("playground-api-key").fill("sk-rm-t5-offline-fixture");
      await playground.locator("#playground-retrieval-query").fill("account help");
      await playground.locator("#playground-retrieval-input").fill("Reset password\nBilling");
      await playground.getByRole("button", { name: "Send", exact: true }).click();
      await expect(playground.getByLabel("Response")).toContainText("0.94");
      await playground.getByRole("tab", { name: "API examples", exact: true }).click();
      await expect(playground.getByRole("link", { name: /Download video/ })).toHaveAttribute(
        "href", "/docs/quickstart?example=video-content#api-examples",
      );
      await expectNoOverflow(page);
      expect(errors).toEqual([]);
    } finally {
      if (providerId) await page.request.delete(`/api/v1/admin/providers/${providerId}`, { headers: csrf });
      await page.request.delete(`/api/v1/admin/models/${model}`, { headers: csrf });
    }
  });
}
