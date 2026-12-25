import { execFile, spawn, type ChildProcess } from "node:child_process";
import { once } from "node:events";
import { mkdtemp, readFile, rm, stat } from "node:fs/promises";
import http from "node:http";
import { tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { expect, test, type Page } from "@playwright/test";

const repoRoot = fileURLToPath(new URL("../../", import.meta.url));
const latestVersion = "9.99.0";
const releaseNotes = "M11 test release.\nVerified local backup and restart.";
const email = "first-admin@relaymux.test";
const password = "M11LocalFirstRun!39";
let builtIn: string | undefined;
let binary: string;

test.beforeAll(async () => {
  if (process.env.RELAYMUX_BIN) {
    binary = path.resolve(process.env.RELAYMUX_BIN);
    return;
  }
  test.setTimeout(120_000);
  builtIn = await mkdtemp(path.join(tmpdir(), "relaymux-m11-bin-"));
  binary = path.join(builtIn, process.platform === "win32" ? "relaymux.exe" : "relaymux");
  await promisify(execFile)("go", ["build", "-trimpath", "-o", binary, "./cmd/server"], {
    cwd: repoRoot,
    env: { ...process.env, CGO_ENABLED: "0" },
    timeout: 110_000,
    windowsHide: true,
  });
});

test.afterAll(async () => {
  if (builtIn) await rm(builtIn, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 });
});

async function listeningURL(child: ChildProcess) {
  return await new Promise<string>((resolve, reject) => {
    let logs = "";
    const timer = setTimeout(() => finish(new Error(`RelayMux start timed out\n${logs}`)), 15_000);
    function finish(error: Error | null, url?: string) {
      clearTimeout(timer);
      child.stdout?.off("data", read);
      child.stderr?.off("data", read);
      child.off("error", finish);
      child.off("exit", exited);
      if (error) reject(error);
      else resolve(url!);
    }
    function exited(code: number | null, signal: string | null) {
      finish(new Error(`RelayMux exited during startup (${code ?? signal})\n${logs}`));
    }
    function read(chunk: Buffer) {
      logs = (logs + chunk.toString()).slice(-8192);
      const address = logs.match(/relaymux server listening" addr=(127\.0\.0\.1:\d+)/)?.[1];
      if (address) finish(null, `http://${address}`);
    }
    child.stdout?.on("data", read);
    child.stderr?.on("data", read);
    child.once("exit", exited);
    child.once("error", finish);
  });
}

async function expectNoHorizontalOverflow(page: Page) {
  await expect.poll(() => page.evaluate(() =>
    Math.max(document.documentElement.scrollWidth, document.body.scrollWidth) <= document.documentElement.clientWidth,
  )).toBe(true);
}

for (const theme of ["light", "dark"] as const) {
  test(`M11 first-run setup and release discovery in ${theme} mode`, async ({ page }, testInfo) => {
    test.setTimeout(60_000);
    const dataDir = await mkdtemp(path.join(tmpdir(), "relaymux-m11-data-"));
    let releaseChecks = 0;
    const releaseServer = http.createServer((request, response) => {
      if (request.url !== "/repos/RelayMux/relaymux/releases/latest") {
        response.writeHead(404).end();
        return;
      }
      releaseChecks++;
      response.writeHead(200, { "Content-Type": "application/json" }).end(JSON.stringify({
        tag_name: `v${latestVersion}`,
        html_url: `https://github.com/RelayMux/relaymux/releases/tag/v${latestVersion}`,
        published_at: "2026-12-21T00:00:00Z",
        body: releaseNotes,
        assets: [],
      }));
    });
    let child: ChildProcess | undefined;
    let closed: Promise<void> | undefined;

    try {
      const ready = once(releaseServer, "listening");
      releaseServer.listen(0, "127.0.0.1");
      await ready;
      const address = releaseServer.address();
      if (!address || typeof address === "string") throw new Error("No mock release API port");
      const env = Object.fromEntries(Object.entries(process.env).filter(([key]) => !/^RELAYMUX_/i.test(key)));
      child = spawn(binary, ["serve", "--addr", "127.0.0.1:0", "--db-driver", "sqlite", "--db-dsn", path.join(dataDir, "relaymux.db")], {
        cwd: dataDir,
        env: {
          ...env,
          RELAYMUX_ENV: "production",
          RELAYMUX_EGRESS_ALLOW_CIDRS: "127.0.0.1/32",
          RELAYMUX_UPDATE_API_BASE: `http://127.0.0.1:${address.port}`,
        },
        windowsHide: true,
        stdio: ["ignore", "pipe", "pipe"],
      });
      closed = new Promise<void>((resolve) => child!.once("close", () => resolve()));
      const baseURL = await listeningURL(child);
      child.stdout?.resume();
      child.stderr?.resume();
      const keyPath = path.join(dataDir, ".relaymux.key");
      const keyInfo = await stat(keyPath);
      expect(keyInfo.size).toBe(64);
      expect(/^[0-9a-f]{64}$/.test(await readFile(keyPath, "utf8"))).toBe(true);
      if (process.platform !== "win32") expect(keyInfo.mode & 0o777).toBe(0o600);
      const health = await page.request.get(`${baseURL}/health`);
      expect(health.ok()).toBe(true);
      const { version } = await health.json() as { version: string };

      const errors: string[] = [];
      page.on("console", (message) => {
        if (message.type() === "error") errors.push(message.text());
      });
      page.on("pageerror", (error) => errors.push(error.message));
      await page.addInitScript((mode) => localStorage.setItem("relaymux-theme", mode), theme);

      await page.goto(`${baseURL}/admin`);
      await expect(page).toHaveURL(`${baseURL}/setup`);
      await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
      await expect(page.getByRole("heading", { name: "Create your administrator" })).toBeVisible();
      await expectNoHorizontalOverflow(page);
      await page.getByLabel("Administrator email").fill(email);
      await page.getByLabel("Password", { exact: true }).fill(password);
      await page.getByLabel("Confirm password").fill(password);
      await page.getByRole("button", { name: "Create administrator and continue" }).click();

      await expect(page.getByRole("heading", { name: "Set up your site" })).toBeVisible();
      await expect(page.getByRole("note")).toContainText("Back up .relaymux.key");
      await expectNoHorizontalOverflow(page);
      await page.getByLabel("Site name").fill("M11 Test Gateway");
      await page.getByLabel("Base currency").selectOption("CNY");
      await page.getByRole("button", { name: "Save and continue" }).click();
      await expect(page.getByRole("heading", { name: "Add two-factor authentication" })).toBeVisible();
      await expectNoHorizontalOverflow(page);
      const initialUpdate = page.waitForResponse((response) =>
        response.url() === `${baseURL}/api/v1/admin/ops/update/status` && response.ok(),
      );
      await page.getByRole("button", { name: "Skip and enter dashboard" }).click();

      await expect(page).toHaveURL(`${baseURL}/admin/dashboard`);
      const session = await (await page.request.get(`${baseURL}/api/v1/auth/session`)).json();
      expect(session).toMatchObject({ authenticated: true, user: { email, role: "admin" } });
      const settings = await (await page.request.get(`${baseURL}/api/v1/admin/settings`)).json();
      expect(settings.settings.base_currency).toBe("CNY");
      const brand = await (await page.request.get(`${baseURL}/api/v1/brand`)).json();
      expect(brand.brandName).toBe("M11 Test Gateway");
      // The mobile sidebar only mounts when its menu opens.
      expect(await (await initialUpdate).json()).toMatchObject({ has_update: true, latest_version: latestVersion });
      await page.goto(`${baseURL}/setup`);
      await expect(page).toHaveURL(`${baseURL}/admin/dashboard`);

      if (testInfo.project.use.isMobile || (page.viewportSize()?.width ?? 0) < 768) {
        await page.getByTestId("mobile-menu-trigger").click();
      }
      const versionLink = page.getByTestId("sidebar-version");
      await expect(versionLink).toHaveText(version);
      await expect(versionLink.getByTestId("update-available-dot")).toBeVisible();
      await versionLink.click();
      await expect(page).toHaveURL(`${baseURL}/admin/ops/upgrade`);
      await expect(page.getByRole("tab", { name: "System Upgrade", selected: true })).toBeVisible();
      await expect(page.getByText(latestVersion, { exact: true })).toBeVisible();
      await expect(page.getByText("Release Notes", { exact: true })).toBeVisible();
      await expect(page.getByText(/Verified local backup and restart/)).toBeVisible();
      await expectNoHorizontalOverflow(page);
      await expect(page.locator("html")).toHaveAttribute("data-theme", theme);

      const previousChecks = releaseChecks;
      await page.getByRole("button", { name: "Check for updates" }).click();
      await expect.poll(() => releaseChecks).toBeGreaterThan(previousChecks);

      const statusPattern = "**/api/v1/admin/ops/update/status*";
      const jobPattern = "**/api/v1/admin/ops/update/job";
      const applyPattern = "**/api/v1/admin/ops/update/apply";
      const failed = {
        id: "failed-upgrade",
        target_version: latestVersion,
        started_at: new Date().toISOString(),
        stage: "failed",
        failed_stage: "checking_launcher",
        rollback_status: "succeeded",
      };
      const retry = { id: "retry-upgrade", target_version: latestVersion, started_at: failed.started_at, stage: "restarting" };
      await page.route(statusPattern, async (route) => {
        const response = await route.fetch();
        await route.fulfill({ response, json: {
          ...await response.json(), deploy_mode: "docker_updater", can_one_click_upgrade: true,
          grouped_upgrade: true, updater_self_upgrade: true, last_job: failed,
        } });
      });
      await page.route(jobPattern, (route) => route.fulfill({ json: retry }));
      await page.route(applyPattern, (route) => route.fulfill({ status: 202, json: retry }));
      await page.reload();
      await expect(page.getByText("Failed stage · Verifying the launcher connection")).toBeVisible();
      await expect(page.getByText("The previous deployment was restored.")).toBeVisible();

      let prematureHealthChecks = 0;
      await page.route("**/health", (route) => {
        prematureHealthChecks++;
        return route.fulfill({ json: { status: "ok", version: latestVersion } });
      });
      const apply = page.waitForRequest((request) => request.url().endsWith("/update/apply"));
      const poll = page.waitForResponse((response) => response.url().endsWith("/update/job") && response.ok());
      await page.getByRole("button", { name: "Retry upgrade" }).click();
      expect((await apply).postDataJSON()).toMatchObject({ target_version: latestVersion, skip_backup: false });
      await poll;
      await expect(page.getByText("Waiting for the target version to become healthy")).toBeVisible();
      expect(prematureHealthChecks).toBe(0);
      await page.unroute("**/health");
      await page.unroute(statusPattern);
      await page.unroute(jobPattern);
      await page.unroute(applyPattern);
      await page.getByRole("tab", { name: "S3 Backups & Audit" }).click();
      await expect(page).toHaveURL(`${baseURL}/admin/ops`);
      await expect(page.getByText("S3 Backup Runs (SHA-256 Verified)", { exact: true })).toBeVisible();
      expect(errors).toEqual([]);
    } finally {
      child?.kill();
      await closed;
      if (releaseServer.listening) {
        await new Promise<void>((resolve, reject) => {
          releaseServer.close((error) => error ? reject(error) : resolve());
          releaseServer.closeAllConnections();
        });
      }
      await rm(dataDir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 });
    }
  });
}
