import { execFile, spawn, type ChildProcess } from "node:child_process";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { expect, test, type Page } from "@playwright/test";
import {
  apiRequestWithSession,
  assertNoHorizontalOverflow,
  attachErrorCollector,
  loginForSession,
  uniqueToken,
  useSession,
  type LoginSession,
} from "./m6-developer-fixtures";

const repoRoot = fileURLToPath(new URL("../../", import.meta.url));
const ADMIN_EMAIL = "issue34-admin@relaymux.test";
const ADMIN_PASS = "Issue34Pass123!@#";
const REF_API = "/api/v1/admin/price-reference";

const INTERNAL_PUBLIC_LEAK_TOKENS = [
  "reference_pricing",
  "reference_model",
  "reference_source",
  "multiplier_ppm",
  "litellm",
  "breaker_status",
  "pending_version_id",
  "breaker_alerts",
  "source_id",
  "resolved_source",
];

const fxQuotePayload = {
  currency: "USD",
  generation: "2",
  fx: {
    rate_ppm: "7200000",
    source: "fixture",
    quoted_at: "2026-12-26T00:00:00Z",
    stale: false,
  },
};

const brandSeed = JSON.stringify([
  {
    host: "kestrel.example.test",
    brandName: "Kestrel AI",
    subtitle: "Enterprise Inference Cloud",
    description: "Dedicated multi-model API fabric for engineering teams.",
    accentDark: "#3B82A6",
    accentLight: "#1F5A7A",
    defaultTheme: "light",
    apiBaseUrl: "https://api.kestrel.example.test/v1",
    commercialLicense: true,
  },
]);

let builtInDir: string | undefined;
let serverChild: ChildProcess | undefined;
let serverClosed: Promise<void> | undefined;
let isoBaseURL = "";
let adminSession: LoginSession;

function waitForListeningURL(child: ChildProcess): Promise<string> {
  return new Promise<string>((resolve, reject) => {
    let logs = "";
    const timer = setTimeout(() => finish(new Error(`RelayMux start timed out\n${logs}`)), 20_000);
    function finish(error: Error | null, url?: string) {
      clearTimeout(timer);
      child.stdout?.off("data", onData);
      child.stderr?.off("data", onData);
      child.off("exit", onExit);
      child.off("error", finish);
      if (error) reject(error);
      else resolve(url!);
    }
    function onExit(code: number | null, signal: string | null) {
      finish(new Error(`RelayMux exited during startup (${code ?? signal})\n${logs}`));
    }
    function onData(chunk: Buffer) {
      logs = (logs + chunk.toString()).slice(-8192);
      const match = logs.match(/relaymux server listening" addr=(127\.0\.0\.1:\d+)/);
      if (match) finish(null, `http://${match[1]}`);
    }
    child.stdout?.on("data", onData);
    child.stderr?.on("data", onData);
    child.once("exit", onExit);
    child.once("error", finish);
  });
}

async function waitForHealth(baseURL: string): Promise<void> {
  const deadline = Date.now() + 15_000;
  while (Date.now() < deadline) {
    try {
      const res = await fetch(`${baseURL}/health`);
      if (res.ok) return;
    } catch {
      // Wait until listener accepts connections.
    }
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error(`Timed out waiting for ${baseURL}/health`);
}

async function assertBrandInjected(page: Page): Promise<void> {
  const hasBrand = await page.evaluate(() => {
    const win = window as unknown as Record<string, unknown>;
    return Boolean(win.__BRAND__ && typeof win.__BRAND__ === "object");
  });
  expect(hasBrand, "window.__BRAND__ must be injected").toBe(true);
}

test.beforeAll(async () => {
  test.setTimeout(120_000);
  let binary: string;
  if (process.env.RELAYMUX_BIN) {
    binary = path.resolve(process.env.RELAYMUX_BIN);
  } else {
    builtInDir = await mkdtemp(path.join(tmpdir(), "relaymux-issue34-bin-"));
    binary = path.join(builtInDir, process.platform === "win32" ? "relaymux.exe" : "relaymux");
    await promisify(execFile)("go", ["build", "-trimpath", "-o", binary, "./cmd/server"], {
      cwd: repoRoot,
      env: { ...process.env, CGO_ENABLED: "0" },
      timeout: 110_000,
      windowsHide: true,
    });
  }

  const baseEnv = Object.fromEntries(Object.entries(process.env).filter(([k]) => !/^RELAYMUX_/i.test(k)));
  serverChild = spawn(
    binary,
    ["serve", "--addr", "127.0.0.1:0", "--db-driver", "sqlite", "--db-dsn", ":memory:"],
    {
      cwd: repoRoot,
      env: {
        ...baseEnv,
        RELAYMUX_BRAND_SEED_JSON: brandSeed,
        RELAYMUX_EGRESS_ALLOW_CIDRS: "127.0.0.1/32",
        RELAYMUX_ADMIN_EMAIL: ADMIN_EMAIL,
        RELAYMUX_ADMIN_PASSWORD: ADMIN_PASS,
      },
      windowsHide: true,
      stdio: ["ignore", "pipe", "pipe"],
    },
  );
  serverClosed = new Promise<void>((resolve) => serverChild!.once("close", () => resolve()));
  isoBaseURL = await waitForListeningURL(serverChild);
  serverChild.stdout?.resume();
  serverChild.stderr?.resume();
  await waitForHealth(isoBaseURL);

  adminSession = await loginForSession(isoBaseURL, ADMIN_EMAIL, ADMIN_PASS, "RelayMux Issue34 E2E");
  const settingsRes = await apiRequestWithSession<{ settings: { revision: number } }>(
    isoBaseURL, adminSession, "GET", "/api/v1/admin/settings",
  );
  expect(settingsRes.status).toBe(200);
  const saved = await apiRequestWithSession(
    isoBaseURL, adminSession, "PUT", "/api/v1/admin/settings",
    {
      revision: settingsRes.data.settings.revision,
      base_currency: "USD",
      margin_floor_bps: 0,
      sync_fx: false,
    },
  );
  expect(saved.status, saved.raw).toBe(200);
});

test.afterAll(async () => {
  if (serverChild && serverChild.exitCode === null) {
    serverChild.kill();
    await serverClosed;
  }
  if (builtInDir) {
    await rm(builtInDir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 });
  }
});

interface AdminModelRow {
  id: string;
  input_micro_per_1m: number;
  output_micro_per_1m: number;
  cache_read_micro_per_1m: number;
  reference_pricing?: {
    pricing_mode: string;
    reference_model: string;
    multiplier_ppm: number;
  };
}

for (const theme of ["light", "dark"] as const) {
  test(`Issue #34 reference pricing catalog, breaker release, follow mode, and FX hints · ${theme}`, async ({ page }, testInfo) => {
    test.setTimeout(90_000);
    const errors = attachErrorCollector(page);
    const isMobile = testInfo.project.name.endsWith("mobile");
    const width = isMobile ? 390 : 1440;
    const height = isMobile ? 844 : 900;
    await page.setViewportSize({ width, height });

    const modelId = "gpt-4o-mini";
    const providerName = uniqueToken("issue34-prov");
    let createdProviderId = "";
    let initialAutoSync: boolean | null = null;
    let modelCreated = false;

    try {
      await useSession(page, isoBaseURL, adminSession);

      // Record initial auto-sync state so we restore it cleanly in finally.
      const initCat = await apiRequestWithSession<{ auto_sync_enabled: boolean }>(
        isoBaseURL, adminSession, "GET", `${REF_API}/catalog?scope=active`,
      );
      expect(initCat.status, initCat.raw).toBe(200);
      initialAutoSync = initCat.data.auto_sync_enabled;

      // Seed a provider for the RouteMarginPreview check.
      const provRes = await apiRequestWithSession<{ id?: string }>(
        isoBaseURL, adminSession, "POST", "/api/v1/admin/providers",
        {
          name: providerName,
          protocol_type: "openai_chat",
          base_url: "http://127.0.0.1:1/v1",
          api_key: "sk-issue34-test-key",
          enabled: true,
        },
      );
      expect(provRes.status, provRes.raw).toBe(201);
      createdProviderId = provRes.data.id ?? "";
      expect(createdProviderId).toBeTruthy();

      // Supply deterministic USD/CNY FX quote for display currency switching while preserving real generation.
      await page.route("**/api/v1/public/display-currency", async (route) => {
        const response = await route.fetch();
        const body = await response.json() as Record<string, unknown>;
        await route.fulfill({ response, json: { ...body, fx: fxQuotePayload.fx } });
      });

      // 1. Open /admin/models, verify brand injection, theme, zero overflow.
      await page.goto(`${isoBaseURL}/admin/models?theme=${theme}`, { waitUntil: "domcontentloaded" });
      await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
      await assertBrandInjected(page);
      await assertNoHorizontalOverflow(page);

      // 2. Create model via UI ModelFormPanel with 1-step Follow benchmark × multiplier.
      await page.getByTestId("create-model").click();
      const modelDialog = page.getByRole("dialog");
      await expect(modelDialog).toBeVisible();
      await page.locator("#model-id").fill(modelId);
      await page.locator("#model-display-name").fill("GPT-4o mini E2E");
      await expect(page.getByTestId("model-pricing-mode-fixed")).toBeVisible();
      await expect(page.getByTestId("model-pricing-mode-follow")).toBeVisible();

      // Switch to Follow benchmark × multiplier and verify auto-recommended match + live preview.
      await page.getByTestId("model-pricing-mode-follow").click();
      const preview = page.getByTestId("reference-price-preview");
      await expect(preview).toBeVisible({ timeout: 10_000 });
      await expect(preview).toContainText("gpt-4o-mini");
      // Default 1x built-in fallback price: $0.15 / $0.60 / $0.075
      await expect(preview).toContainText("$0.15");
      await expect(preview).toContainText("$0.60");

      // Change multiplier to 1.5x and confirm live recomputed preview ($0.225 -> $0.23 formatted, $0.90).
      await page.getByTestId("multiplier-preset-1.5").click();
      await expect(page.getByTestId("model-multiplier-input")).toHaveValue("1.5");
      await expect(preview).toContainText("$0.23");
      await expect(preview).toContainText("$0.90");
      await assertNoHorizontalOverflow(page);

      // Save model against real Go backend.
      const saveReq = page.waitForResponse((res) =>
        res.url().endsWith("/api/v1/admin/models") && res.request().method() === "POST",
      );
      await page.getByRole("button", { name: "Save Model" }).click();
      const saveRes = await saveReq;
      if (saveRes.ok()) modelCreated = true;
      expect(saveRes.status(), await saveRes.text()).toBe(200);
      await expect(modelDialog).toBeHidden();

      // 3. Reload page & verify real backend persistence + zero leak on /api/v1/public/models.
      await page.reload({ waitUntil: "domcontentloaded" });
      await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
      await assertBrandInjected(page);

      const adminModelsRes = await apiRequestWithSession<{ data: AdminModelRow[] }>(
        isoBaseURL, adminSession, "GET", "/api/v1/admin/models",
      );
      expect(adminModelsRes.status).toBe(200);
      const savedModel = adminModelsRes.data.data.find((m) => m.id === modelId);
      expect(savedModel).toBeTruthy();
      expect(savedModel!.input_micro_per_1m).toBe(225_000);
      expect(savedModel!.output_micro_per_1m).toBe(900_000);
      expect(savedModel!.cache_read_micro_per_1m).toBe(112_500);
      expect(savedModel!.reference_pricing?.pricing_mode).toBe("follow_reference");
      expect(savedModel!.reference_pricing?.reference_model).toBe("gpt-4o-mini");
      expect(savedModel!.reference_pricing?.multiplier_ppm).toBe(1_500_000);

      const publicRes = await fetch(`${isoBaseURL}/api/v1/public/models`);
      expect(publicRes.ok).toBe(true);
      const publicRaw = await publicRes.text();
      expect(publicRaw).toContain(modelId);
      for (const token of INTERNAL_PUBLIC_LEAK_TOKENS) {
        expect(publicRaw, `public /models leaked internal field "${token}"`).not.toContain(token);
      }

      // 4. Open Reference Prices drawer: 1-row default active view, toggle to all benchmarks & search.
      await page.getByRole("button", { name: "Reference prices" }).click();
      const refDrawer = page.getByRole("dialog", { name: "Reference prices" });
      await expect(refDrawer).toBeVisible();
      await expect(refDrawer.getByTestId("price-ref-sync-now")).toBeVisible();
      await expect(refDrawer.getByTestId("price-ref-auto-sync")).toBeVisible();

      const activeTable = refDrawer.getByTestId("price-ref-table-active");
      await expect(activeTable).toBeVisible();
      const modelRow = activeTable.locator(`[data-testid="price-ref-row"][data-model-id="${modelId}"]`);
      await expect(modelRow).toHaveCount(1);
      await expect(modelRow).toContainText("gpt-4o-mini");
      await expect(modelRow).toContainText("Fallback");
      await expect(modelRow).toContainText("$0.15");
      await expect(modelRow).toContainText("$0.60");
      await expect(modelRow).toContainText("$0.0750");
      await expect(modelRow).toContainText("$0.23");
      await expect(modelRow).toContainText("$0.90");
      await expect(modelRow).toContainText("1.5×");
      await expect(modelRow).toContainText("Following");
      await assertNoHorizontalOverflow(page);

      // Toggle auto-sync switch against real backend and verify persistence.
      const autoSwitch = refDrawer.getByTestId("price-ref-auto-sync");
      const beforeChecked = await autoSwitch.getAttribute("aria-checked");
      const toggleWait = page.waitForResponse((res) =>
        res.url().endsWith(`${REF_API}/auto-sync`) && res.request().method() === "PUT",
      );
      await autoSwitch.click();
      const toggleRes = await toggleWait;
      expect(toggleRes.status(), await toggleRes.text()).toBe(200);
      await expect(autoSwitch).toHaveAttribute("aria-checked", beforeChecked === "true" ? "false" : "true");

      // Switch to "All benchmarks" and search cross-vendor model.
      await refDrawer.getByTestId("price-ref-scope-all").click();
      const allTable = refDrawer.getByTestId("price-ref-table-all");
      await expect(allTable).toBeVisible();
      await refDrawer.getByTestId("price-ref-search").fill("deepseek");
      await expect(allTable.getByText("deepseek-chat")).toBeVisible();
      await assertNoHorizontalOverflow(page);

      await page.keyboard.press("Escape");
      await expect(refDrawer).toBeHidden();

      // 5. Verify circuit breaker banner & manual release flow (route-scoped mock).
      let breakerTripped = true;
      const catalogMock = async (route: import("@playwright/test").Route) => {
        const response = await route.fetch();
        const body = await response.json() as { sources: Array<{ id: string; state: Record<string, unknown> }> };
        const sources = body.sources.map((src) =>
          src.id === "openai-standard" && breakerTripped
            ? {
                ...src,
                state: {
                  ...src.state,
                  breaker_status: "tripped",
                  pending_version_id: "cand-breaker-v2",
                  breaker_reason: "price_spike: gpt-4o-mini input_tokens changed > 50%",
                  breaker_alerts: [
                    {
                      kind: "price_spike",
                      model: "gpt-4o-mini",
                      meter: "input_tokens",
                      previous: "$0.15",
                      candidate: "$0.45",
                      message: "+200% exceeds ±50% guard",
                    },
                  ],
                },
              }
            : src,
        );
        await route.fulfill({ response, json: { ...body, sources } });
      };
      await page.route(`**${REF_API}/catalog?*`, catalogMock);
      await page.route(`**${REF_API}/sources/openai-standard/release`, async (route) => {
        expect(route.request().method()).toBe("POST");
        expect(route.request().postDataJSON()).toEqual({
          version_id: "cand-breaker-v2",
          reason: "Verified vendor price notice",
        });
        breakerTripped = false;
        await route.fulfill({
          json: {
            source_id: "openai-standard",
            version_id: "cand-breaker-v2",
            breaker_status: "normal",
            recalculated_models: 1,
          },
        });
      });

      await page.getByRole("button", { name: "Reference prices" }).click();
      const breakerDrawer = page.getByRole("dialog", { name: "Reference prices" });
      const banner = breakerDrawer.getByTestId("price-ref-breaker-banner");
      await expect(banner).toBeVisible();
      await expect(banner).toContainText("price_spike");
      await expect(banner).toContainText("$0.15");
      await expect(banner).toContainText("$0.45");
      const releaseBtn = breakerDrawer.getByTestId("price-ref-breaker-release");
      await expect(releaseBtn).toBeDisabled();
      await breakerDrawer.locator("#breaker-reason-openai-standard").fill("Verified vendor price notice");
      await expect(releaseBtn).toBeEnabled();
      await releaseBtn.click();
      await expect(banner).toBeHidden();
      await expect(breakerDrawer.getByRole("status")).toContainText("released");
      await page.keyboard.press("Escape");
      await expect(breakerDrawer).toBeHidden();

      await page.unroute(`**${REF_API}/catalog?*`, catalogMock);
      await page.unroute(`**${REF_API}/sources/openai-standard/release`);

      // 6. Toggle header display currency USD -> CNY and verify FX hints in ModelFormPanel & RouteMarginPreview.
      const currencyToggle = page.locator("header").getByRole("button", { name: "Switch display currency" }).first();
      await expect(currencyToggle).toHaveAttribute("title", /^USD/);
      await currencyToggle.click();
      await expect(currencyToggle).toHaveAttribute("title", /^CNY/);

      // Open ModelRoutesInspectorDrawer for the model, then open Edit Retail Pricing.
      await page.getByRole("row", { name: new RegExp(modelId) }).click();
      const inspector = page.getByRole("dialog", { name: modelId });
      await expect(inspector).toBeVisible();
      await inspector.getByRole("button", { name: "Edit Retail Pricing" }).click();

      // Verify persisted follow_reference state and FX conversion hint (≈ ¥1.62 for $0.225 × 7.2).
      const editDialog = page.getByRole("dialog", { name: new RegExp(modelId) }).last();
      const editPreview = editDialog.getByTestId("reference-price-preview");
      await expect(editPreview).toBeVisible();
      await expect(editPreview.getByTestId("currency-conversion-hint").filter({ hasText: "≈ ¥1.62" }).first()).toBeVisible();

      // Switch to fixed mode to confirm input stays in USD ledger currency while FX hint shows ≈ ¥...
      await editDialog.getByTestId("model-pricing-mode-fixed").click();
      await expect(editDialog.locator("#model-input-price")).toHaveValue("0.225");
      await expect(editDialog.getByTestId("currency-conversion-hint").filter({ hasText: "≈ ¥1.62" }).first()).toBeVisible();
      await assertNoHorizontalOverflow(page);

      // Cancel edit without overwriting persisted follow_reference mode.
      await editDialog.getByRole("button", { name: "Cancel" }).click();
      await expect(inspector).toBeVisible();

      // Open Attach Provider Route and verify RouteMarginPreview displays FX hint (≈ ¥...).
      await inspector.getByTestId("create-route").click();
      const routeDrawer = page.getByRole("dialog", { name: new RegExp(`Attach.*${modelId}|${modelId}`) }).last();
      await expect(routeDrawer.locator("#cost-builder-input_tokens")).toBeVisible();
      await routeDrawer.locator("#cost-builder-input_tokens").fill("0.10");
      await routeDrawer.locator("#cost-builder-output_tokens").fill("0.40");
      const marginPreview = routeDrawer.getByTestId("route-margin-preview");
      await expect(marginPreview).toBeVisible();
      const marginFx = marginPreview.getByTestId("route-margin-fx-hint");
      await expect(marginFx).toBeVisible();
      await expect(marginFx.getByTestId("route-margin-fx-retail")).toContainText("≈ ¥");
      await expect(marginFx.getByTestId("route-margin-fx-cost")).toContainText("≈ ¥");
      await assertNoHorizontalOverflow(page);

      expect(errors).toEqual([]);
    } finally {
      if (modelCreated) {
        await apiRequestWithSession(
          isoBaseURL, adminSession, "DELETE", `/api/v1/admin/models/${encodeURIComponent(modelId)}`,
        );
      }
      if (createdProviderId) {
        await apiRequestWithSession(
          isoBaseURL, adminSession, "DELETE", `/api/v1/admin/providers/${encodeURIComponent(createdProviderId)}`,
        );
      }
      if (initialAutoSync !== null) {
        await apiRequestWithSession(
          isoBaseURL, adminSession, "PUT", `${REF_API}/auto-sync`, { enabled: initialAutoSync },
        );
      }
    }
  });
}
