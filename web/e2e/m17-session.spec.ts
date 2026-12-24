import { once } from "node:events";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { expect, test } from "@playwright/test";
import { chooseSelectOption } from "./select";
import {
  apiRequestWithSession, assertNoHorizontalOverflow, attachErrorCollector, getAdminSession,
  loginForSession, routeCostCurrency, seedUniqueUser, uniqueToken, useAdminSession,
} from "./m6-developer-fixtures";

for (const theme of ["dark", "light"]) {
  test(`M17 provider, cache rates and request detail · ${theme}`, async ({ page, baseURL }) => {
    const base = baseURL!;
    const headers = await useAdminSession(page, base);
    const errors = attachErrorCollector(page);
    const model = uniqueToken("m17");
    const admin = await getAdminSession(base);
    const currency = await routeCostCurrency(base, admin, "CNY");
    const user = await seedUniqueUser(base, admin, "m17");
    const session = await loginForSession(base, user.email, user.password, "M17 test");
    const issued = await apiRequestWithSession<{ key: { id: string }; secret: string }>(
      base, session, "POST", "/api/v1/portal/keys", { name: model },
    );
    expect(issued.status).toBe(201);
    const server = createServer((req, res) => {
      req.resume();
      if (req.url !== "/provider/v1/chat/completions" || !req.headers["commandcode-session-id"]) {
        res.writeHead(400).end();
        return;
      }
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(JSON.stringify({
        choices: [{ message: { role: "assistant", content: "ok" } }],
        usage: { prompt_tokens: 10, prompt_tokens_details: { cached_tokens: 6 }, completion_tokens: 1 },
      }));
    });
    server.listen(0, "127.0.0.1");
    await once(server, "listening");
    const { port } = server.address() as AddressInfo;
    let providerId = "";
    try {
      await page.goto(`/admin/providers?theme=${theme}`);
      await page.getByTestId("create-provider").click();
      const dialog = page.getByRole("dialog").filter({ has: page.locator("#provider-name") });
      await dialog.locator("#provider-name").fill(model);
      await chooseSelectOption(page, dialog.getByTestId("provider-outbound-preset"), "Command Code");
      await expect(dialog.locator("#provider-session-header")).toHaveValue("CommandCode-Session-Id");
      await expect(dialog.locator("#provider-base-url")).toHaveValue("https://api.commandcode.ai/provider/v1");
      await expect(dialog.locator("#provider-session-body")).toContainText("Remove");
      await dialog.locator("#provider-base-url").fill(`http://127.0.0.1:${port}/provider/v1`);
      await assertNoHorizontalOverflow(page);
      const pending = page.waitForResponse((r) => r.url().endsWith("/admin/providers") && r.request().method() === "POST");
      await dialog.getByRole("button", { name: "Add Provider", exact: true }).click();
      const created = await pending;
      expect(created.status()).toBe(201);
      const provider = await created.json();
      providerId = provider.id;
      expect(provider.outbound_profile).toMatchObject({
        session_id_header: "CommandCode-Session-Id", session_id_mode: "auto_fingerprint", session_body_isolation: "strip",
      });
      await expect(dialog).toBeHidden();
      const seeded = await page.request.post("/api/v1/admin/models", {
        headers, data: { id: model, modality: "llm", billing_mode: "per_call", fixed_micro: 200000, enabled: true },
      });
      expect(seeded.ok()).toBeTruthy();
      const route = await page.request.post(`/api/v1/admin/models/${model}/routes`, {
        headers, data: {
          provider_id: providerId, upstream_model: "local", priority: 1, weight: 100, enabled: true,
          cost_spec_json: JSON.stringify({ v: 1, currency, items: [
            { meter: "calls", basis: 1, tiers: [{ price_micro: 1 }] },
          ] }),
        },
      });
      expect(route.status(), await route.text()).toBe(201);
      for (const content of ["hello", "a long first user message that will be fingerprinted"]) {
        const response = await page.request.post("/v1/chat/completions", {
          headers: { Authorization: `Bearer ${issued.data.secret}` },
          data: { model, messages: [{ role: "user", content }] },
        });
        expect(response.status()).toBe(200);
      }

      await page.getByRole("button", { name: `Edit ${model}`, exact: true }).click();
      await chooseSelectOption(page, dialog.locator("#provider-session-mode"), "Off");
      await expect(dialog.locator("#provider-session-header")).toBeDisabled();
      const saved = page.waitForResponse((r) => r.url().endsWith(`/admin/providers/${providerId}`) && r.request().method() === "PUT");
      await dialog.getByRole("button", { name: "Update Provider", exact: true }).click();
      const result = await saved;
      expect(result.status()).toBe(200);
      const profile = result.request().postDataJSON().outbound_profile;
      expect(profile).not.toHaveProperty("session_id_header");
      expect(profile).toMatchObject({ session_id_mode: "off", session_body_isolation: "strip" });

      await page.goto(`/admin/logs?theme=${theme}`);
      const logs = page.getByTestId("admin-request-logs");
      await logs.getByRole("textbox", { name: "Model ID", exact: true }).fill(model);
      const rates = logs.getByTestId("logs-session-rates");
      await expect(rates.getByText("60.00%")).toHaveCount(2);
      await chooseSelectOption(page, logs.locator("#logs-session-filter"), "Fingerprint");
      await expect(rates.getByText("60.00%")).toHaveCount(1);
      await expect(rates).not.toContainText("Random");
      await assertNoHorizontalOverflow(page);
      await logs.locator("tbody tr").filter({ hasText: model }).getByText("Fingerprint", { exact: true }).click();
      await expect(page.getByRole("dialog").getByText("Fingerprint", { exact: true })).toBeVisible();
      await assertNoHorizontalOverflow(page);
      await page.keyboard.press("Escape");
      await logs.getByTestId("table-reset-filters").click();
      await expect(logs.locator("#logs-session-filter")).toContainText("All session sources");
      expect(errors).toEqual([]);
    } finally {
      server.closeAllConnections();
      server.close();
      await apiRequestWithSession(base, session, "DELETE", `/api/v1/portal/keys/${issued.data.key.id}`);
      await page.request.delete(`/api/v1/admin/models/${model}`, { headers });
      if (providerId) await page.request.delete(`/api/v1/admin/providers/${providerId}`, { headers });
    }
  });
}
