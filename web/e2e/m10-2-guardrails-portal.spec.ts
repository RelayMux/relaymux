import { once } from "node:events";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { expect, test, type Page } from "@playwright/test";
import { chooseSelectOption } from "./select";
import {
  ADMIN_EMAIL,
  ADMIN_PASS,
  assertNoHorizontalOverflow,
  attachErrorCollector,
  uniqueToken,
} from "./m6-developer-fixtures";

const settingsPath = "/api/v1/admin/settings";
const rulesPath = "/api/v1/admin/guardrails/rules";
const announcementsPath = "/api/v1/admin/announcements";

async function signIn(page: Page): Promise<Record<string, string>> {
  const login = await page.request.post("/api/v1/auth/login", {
    data: { email: ADMIN_EMAIL, password: ADMIN_PASS },
  });
  expect(login.ok()).toBeTruthy();
  const { csrf_token } = await login.json();
  return { "X-CSRF-Token": csrf_token };
}

async function adminWrite(
  page: Page, headers: Record<string, string>, path: string, method: string, data?: unknown,
) {
  const response = await page.request.fetch(path, { method, headers, data });
  expect(response.ok(), `${method} ${path} returned ${response.status()}`).toBeTruthy();
  return response.json();
}

async function openSurface(page: Page, path: string, theme: string) {
  await page.goto(`${path}?theme=${theme}`);
  await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
}

async function startModerationFixture() {
  const calls = { primary: 0, backup: 0 };
  const server = createServer((req, res) => {
    req.resume();
    if (req.method === "POST" && req.url === "/primary") {
      calls.primary++;
      res.writeHead(500).end();
    } else if (req.method === "POST" && req.url === "/backup") {
      calls.backup++;
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(JSON.stringify({ results: [{ flagged: calls.backup % 2 === 0 }] }));
    } else {
      res.writeHead(404).end();
    }
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const { port } = server.address() as AddressInfo;
  return {
    url: `http://127.0.0.1:${port}`,
    calls,
    close: () => new Promise<void>((resolve, reject) => {
      server.close((error) => error ? reject(error) : resolve());
      server.closeAllConnections();
    }),
  };
}

async function addEndpoint(page: Page, name: string, url: string, priority: number) {
  await page.getByTestId("create-guardrails-endpoint").click();
  const drawer = page.getByRole("dialog");
  await drawer.locator("#guardrails-endpoint-name").fill(name);
  await drawer.locator("#guardrails-endpoint-url").fill(url);
  await drawer.locator("#guardrails-endpoint-priority").fill(String(priority));
  await drawer.getByTestId("save-guardrails-endpoint").click();
  await expect(drawer).toBeHidden();
  await expect(page.getByRole("row").filter({ has: page.getByText(name, { exact: true }) })).toBeVisible();
}

for (const theme of ["light", "dark"]) {
  test(`M10.2 custom guardrail categories · ${theme}`, async ({ page }) => {
    const headers = await signIn(page);
    const { guardrails } = await (await page.request.get(settingsPath)).json();
    const previous = guardrails.rule_categories ?? [];
    expect(previous).toEqual([]);
    const category = `业务风控 ${uniqueToken("category")}`;
    const rule = uniqueToken("categorized");
    const control = uniqueToken("uncategorized");
    const ids: string[] = [];
    const errors = attachErrorCollector(page);

    try {
      const uncategorized = await adminWrite(page, headers, rulesPath, "POST", {
        name: control, kind: "keyword", pattern: control, scope: "both", action: "enforce",
      });
      ids.push(uncategorized.id);
      await openSurface(page, "/admin/guardrails", theme);
      const manager = page.getByRole("region", { name: "Rule Categories" });
      await expect(manager).toContainText("No categories yet");
      await expect(manager.getByRole("button", { name: /^Delete/ })).toHaveCount(0);
      await manager.locator("#guardrails-category-name").fill(category);
      await manager.getByRole("button", { name: "Add Category" }).click();
      await expect(manager.getByText(category, { exact: true })).toBeVisible();
      const saved = await (await page.request.get(settingsPath)).json();
      expect(saved.guardrails.rule_categories).toEqual([category]);

      await page.getByTestId("create-rule").click();
      const drawer = page.getByRole("dialog");
      await expect(drawer.locator("#rule-pattern")).toHaveAttribute("placeholder", /FORBIDDEN_TOKEN/);
      await expect(drawer.locator("#rule-pattern")).not.toHaveAttribute("placeholder", /\bregex\b/i);
      await drawer.locator("#rule-name").fill(rule);
      await drawer.locator("#rule-pattern").fill(rule);
      await chooseSelectOption(page, drawer.getByRole("combobox", { name: "Category", exact: true }), category);
      const created = page.waitForResponse((response) =>
        new URL(response.url()).pathname === rulesPath && response.request().method() === "POST",
      );
      await drawer.getByTestId("add-guardrail-rule-btn").click();
      const response = await created;
      expect(response.ok()).toBeTruthy();
      const newRule = await response.json();
      ids.push(newRule.id);
      expect(newRule.category).toBe(category);
      await expect(drawer).toBeHidden();

      const ruleRow = page.getByRole("row").filter({ has: page.getByText(rule, { exact: true }) });
      const controlRow = page.getByRole("row").filter({ has: page.getByText(control, { exact: true }) });
      await expect(ruleRow).toContainText(category);
      await expect(controlRow).toHaveCount(1);
      await chooseSelectOption(page, page.locator("#rule-filter-category"), category);
      await expect(ruleRow).toHaveCount(1);
      await expect(controlRow).toHaveCount(0);
      await assertNoHorizontalOverflow(page);
      expect(errors).toEqual([]);
    } finally {
      try {
        for (const id of ids) await adminWrite(page, headers, `${rulesPath}/${id}`, "DELETE");
      } finally {
        await adminWrite(page, headers, settingsPath, "PUT", { guardrails: { rule_categories: previous } });
      }
    }
  });

  test(`M10.2 moderation failover and circuit health · ${theme}`, async ({ page }) => {
    const headers = await signIn(page);
    const { guardrails } = await (await page.request.get(settingsPath)).json();
    const previous = { cache_ttl_sec: guardrails.cache_ttl_sec, external_endpoints: guardrails.external_endpoints ?? [] };
    const fixture = await startModerationFixture();
    const primary = uniqueToken("primary");
    const backup = uniqueToken("backup");
    const errors = attachErrorCollector(page);

    try {
      await adminWrite(page, headers, settingsPath, "PUT", {
        guardrails: { cache_ttl_sec: 0, external_endpoints: [] },
      });
      await openSurface(page, "/admin/guardrails", theme);
      await addEndpoint(page, primary, `${fixture.url}/primary`, 0);
      await addEndpoint(page, backup, `${fixture.url}/backup`, 10);
      const run = page.getByRole("button", { name: "Run Moderation Test" });
      const result = page.getByTestId("guardrails-test-result");
      for (let attempt = 1; attempt <= 4; attempt++) {
        await page.locator("#guardrails-test-text").fill(`Moderation fixture attempt ${attempt}`);
        await run.click();
        await expect(result).toContainText(backup);
        await expect(result).toContainText(attempt % 2 === 0 ? "Blocked" : "Allowed");
      }

      expect(fixture.calls).toEqual({ primary: 3, backup: 4 });
      const primaryRow = page.getByRole("row").filter({ has: page.getByText(primary, { exact: true }) });
      await expect(primaryRow).toContainText(/Circuit open · \d+s/);
      await expect(primaryRow).toContainText("external moderation returned HTTP 500");
      await assertNoHorizontalOverflow(page);
      expect(errors).toEqual([]);
    } finally {
      try {
        await adminWrite(page, headers, settingsPath, "PUT", { guardrails: previous });
      } finally {
        await fixture.close();
      }
    }
  });

  test(`M10.2 Portal dismiss, mark all and edited announcement reminder · ${theme}`, async ({ page }) => {
    const headers = await signIn(page);
    const { data: previousAnnouncements } = await (await page.request.get("/api/v1/public/announcements")).json();
    const total = previousAnnouncements.length + 2;
    const title = uniqueToken("news");
    const other = uniqueToken("update");
    const ids: string[] = [];
    const errors = attachErrorCollector(page);

    try {
      const first = await adminWrite(page, headers, announcementsPath, "POST", {
        title, body: "First announcement", level: "info",
      });
      ids.push(first.id);
      const second = await adminWrite(page, headers, announcementsPath, "POST", {
        title: other, body: "Second announcement", level: "info",
      });
      ids.push(second.id);
      await openSurface(page, "/portal", theme);

      const banner = page.getByTestId("portal-announcements");
      const count = page.getByTestId("portal-notification-count");
      const bell = page.getByTestId("portal-notification-bell");
      await expect(banner).toContainText(title);
      await expect(banner).toContainText(other);
      await expect(count).toHaveText(String(total));
      const card = banner.locator(":scope > div").filter({ has: page.getByText(title, { exact: true }) });
      await card.getByTestId("dismiss-announcement").click();
      await expect(banner).not.toContainText(title);
      await expect(count).toHaveText(String(total - 1));

      await page.reload();
      await expect(banner).toContainText(other);
      await expect(banner).not.toContainText(title);
      await expect(count).toHaveText(String(total - 1));
      await bell.click();
      const popover = page.getByTestId("portal-notification-popover");
      await expect(popover).toContainText(other);
      await expect(popover.getByRole("listitem").filter({ hasText: title })).toContainText("Read");
      await assertNoHorizontalOverflow(page);
      await popover.getByTestId("portal-announcements-mark-all-read").click();
      await expect(count).toHaveText("0");
      await expect(banner).toHaveCount(0);
      await expect(popover).toContainText(title);
      await expect(popover).toContainText(other);

      const changed = await adminWrite(page, headers, `${announcementsPath}/${first.id}`, "PUT", {
        title, body: "Edited announcement", level: "info",
      });
      expect(changed.updated_at).not.toBe(first.updated_at);
      await page.reload();
      await expect(banner).toContainText("Edited announcement");
      await expect(banner).not.toContainText(other);
      await expect(count).toHaveText("1");
      await assertNoHorizontalOverflow(page);
      expect(errors).toEqual([]);
    } finally {
      for (const id of ids) await adminWrite(page, headers, `${announcementsPath}/${id}`, "DELETE");
    }
  });
}
