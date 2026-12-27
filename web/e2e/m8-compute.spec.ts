import { expect, test, type Page } from "@playwright/test";

import { useAdminSession } from "./m6-developer-fixtures";

async function assertNoHorizontalOverflow(page: Page) {
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  );
  expect(overflow).toBeLessThanOrEqual(1);
}

async function assertHeaderInsets(page: Page) {
  const title = page.getByRole("heading", { name: "Managed Compute", exact: true });
  const create = page.getByRole("button", { name: "New Deployment", exact: true });
  await expect(title).toBeVisible();
  await expect(create).toBeVisible();
  const bounds = await page.locator("main").boundingBox();
  expect(bounds).not.toBeNull();
  for (const element of [title, create]) {
    const box = await element.boundingBox();
    expect(box!.x - bounds!.x).toBeGreaterThanOrEqual(24);
    expect(bounds!.x + bounds!.width - box!.x - box!.width).toBeGreaterThanOrEqual(24);
  }
}

test.describe("RelayMux M8 Managed Compute Admin Console (Light / Dark / Mobile)", () => {
  test("renders Managed Compute section in light and dark themes with zero overflow or console errors", async ({
    page,
    baseURL,
    isMobile,
  }) => {
    const errors: string[] = [];
    page.on("pageerror", (err) => errors.push(`pageerror: ${err.message}`));
    page.on("console", (msg) => {
      if (msg.type() === "error") errors.push(`console: ${msg.text()}`);
    });

    await useAdminSession(page, baseURL!);
    await page.goto("/admin/compute?theme=light", { waitUntil: "networkidle" });

    await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
    const hasBrand = await page.evaluate(() => Boolean((window as unknown as { __BRAND__?: unknown }).__BRAND__));
    expect(hasBrand).toBe(true);

    await expect(page.getByText("Compute Disabled")).toBeVisible({ timeout: 15_000 });
    await expect(page.getByText(/RELAYMUX_COMPUTE_ENABLED=false/)).toBeVisible();
    await assertHeaderInsets(page);
    await assertNoHorizontalOverflow(page);

    // Switch to Jobs & Artifacts tab and verify the embedded trusted ACE-Step 1.5 artifact appears.
    const jobsTab = page.getByRole("tab", { name: "Jobs & Artifacts" });
    await jobsTab.click();
    await expect(jobsTab).toHaveAttribute("aria-selected", "true");
    await expect(page.getByText("ACE-Step 1.5 Text-to-Music")).toBeVisible();
    await expect(page.getByText(/Modal Volume/)).toBeInViewport();
    await expect(page.getByText("Script SHA-256")).toBeInViewport();
    await expect(page.getByRole("button", { name: "Copy", exact: true })).toBeInViewport();
    await assertNoHorizontalOverflow(page);

    const search = page.getByPlaceholder("Search by model, GPU or modality");
    await expect(page.getByText("Built-in Deployment Scripts (16)")).toBeVisible();
    await search.fill("h3");
    await expect(page.getByText(/^MiniMax-H3 (Highspeed|Lite|Pro)$/)).toHaveCount(3);
    await search.fill("Lokarts");
    await expect(page.getByText("Lokarts 4-in-1 ONNX CV", { exact: true })).toBeVisible();
    await expect(page.getByText("Whitelist only", { exact: true })).toBeVisible();
    await search.fill("YuE2");
    await expect(page.getByText("YuE2-3B + SheetSage2", { exact: true })).toBeVisible();
    await page.getByRole("button", { name: "Create from script" }).click();
    const create = page.getByRole("dialog");
    await expect(create.locator("#compute-dep-slug")).toHaveValue("yue2");
    await expect(create.locator("#compute-dep-app")).toHaveValue(/^(?:[a-z0-9-]+-)?yue2$/);
    await expect(create.locator("#compute-dep-app")).not.toHaveValue(/^rm-/);
    await create.getByRole("button", { name: "Cancel" }).click();
    await expect(create).toBeHidden();
    await search.fill("SheetSage2 Music");
    await expect(page.getByText("SheetSage2 Music Transcription", { exact: true })).toBeVisible();
    await page.getByRole("button", { name: "Create from script" }).click();
    await expect(create.locator("#compute-dep-slug")).toHaveValue("sheetsage2");
    await expect(create.locator("#compute-dep-app")).toHaveValue(/^(?:[a-z0-9-]+-)?sheetsage2$/);
    await expect(create.locator("#compute-dep-app")).not.toHaveValue(/^rm-/);
    await create.getByRole("button", { name: "Cancel" }).click();
    await expect(create).toBeHidden();
    await search.fill("");
    await assertNoHorizontalOverflow(page);

    await page.route("**/compute/modal/readiness", (route) => route.fulfill({ json: { ok: true } }));
    await page.route("**/compute/modal/discover", (route) => route.fulfill({ json: {
      workspace_id: "ta-m8-" + Date.now(), workspace_name: "M8 fixture", environments: [{ name: "staging" }],
    } }));
    await page.route("**/compute/connections/*/verify", (route) => route.fulfill({ json: { job: { status: "succeeded" } } }));

    // Switch to Connections tab and open Add Connection drawer.
    await page.getByRole("tab", { name: "Connections" }).click();
    await page.getByRole("button", { name: "Add Connection" }).click();
    const drawer = page.getByRole("dialog");
    await expect(drawer).toBeVisible();
    const connName = `e2e-modal-${Date.now()}`;
    await drawer.locator("#compute-conn-name").fill(connName);
    await drawer.locator("#compute-conn-token-id").fill("ak-e2e-ui-secret-id");
    await drawer.locator("#compute-conn-token-secret").fill("as-e2e-ui-secret-val");
    await drawer.getByRole("button", { name: "Discover workspace and environments" }).click();
    await drawer.getByRole("button", { name: "Save and verify", exact: true }).click();
    await expect(drawer).toBeHidden({ timeout: 10_000 });
    await expect(page.getByText(connName, { exact: true })).toBeVisible();

    // Ensure plaintext secrets never appear anywhere in rendered DOM.
    const bodyText = await page.locator("body").innerText();
    expect(bodyText).not.toContain("ak-e2e-ui-secret-id");
    expect(bodyText).not.toContain("as-e2e-ui-secret-val");

    // Toggle to Dark mode and confirm clean layout with zero overflow.
    await page.getByTestId("theme-toggle").click();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
    await assertNoHorizontalOverflow(page);

    if (!isMobile) {
      await page.setViewportSize({ width: 2560, height: 960 });
      await page.getByTestId("locale-toggle").click();
      await page.getByRole("tab", { name: "任务与制品" }).click();
      const script = page.getByText("ACE-Step 1.5 Text-to-Music", { exact: true });
      const weights = page.getByText(/Modal 云端存储卷/);
      await expect(weights).toBeInViewport();
      // Script metadata should remain grouped even on an ultrawide display.
      const scriptBox = await script.boundingBox();
      const weightsBox = await weights.boundingBox();
      expect(Math.abs(weightsBox!.x - scriptBox!.x)).toBeLessThan(200);
      await assertNoHorizontalOverflow(page);
    }

    expect(errors).toEqual([]);
  });

  test("handles async 202 deploy auto-polling and distinguishes running vs needs_reconcile", async ({
    page,
    baseURL,
  }) => {
    const errors: string[] = [];
    page.on("pageerror", (err) => errors.push(`pageerror: ${err.message}`));
    page.on("console", (msg) => {
      if (msg.type() === "error") errors.push(`console: ${msg.text()}`);
    });

    await useAdminSession(page, baseURL!);

    let deployPhase: "draft" | "running" | "deployed" = "draft";
    let pollHitsAfterStart = 0;

    await page.route("**/api/v1/admin/compute/status", (route) =>
      route.fulfill({ json: { enabled: true, capabilities: [] } }),
    );
    await page.route("**/api/v1/admin/compute/connections", (route) =>
      route.fulfill({
        json: {
          data: [
            {
              id: "ccn-async",
              name: "modal-prod",
              driver: "modal",
              has_credentials: true,
              egress_mode: "proxy_required",
              namespace_prefix: "m40wner",
              metadata_json: "{}",
              status: "verified",
              last_error: "",
              enabled: true,
              created_at: "2026-12-27T00:00:00Z",
              updated_at: "2026-12-27T00:00:00Z",
            },
          ],
        },
      }),
    );
    await page.route("**/api/v1/admin/compute/deployments", (route) => {
      if (deployPhase === "running") {
        pollHitsAfterStart += 1;
        if (pollHitsAfterStart >= 2) {
          deployPhase = "deployed";
        }
      }
      const asyncDep = {
        id: "cdp-async",
        slug: "ace-async",
        connection_id: "ccn-async",
        artifact_id: "art-modal-ace-step-1-5-v1",
        driver: "modal",
        revision: 1,
        app_name: "m40wner-ace-async",
        remote_app_id: deployPhase === "deployed" ? "ap-async-1" : "",
        base_url: deployPhase === "deployed" ? "https://m40wner--ace-async.modal.run" : "",
        has_inference_secret: deployPhase === "deployed",
        lifecycle_state: deployPhase === "draft" ? "draft" : deployPhase === "running" ? "deploying" : "deployed",
        health_status: deployPhase === "deployed" ? "pending" : "unknown",
        last_error: "",
        created_at: "2026-12-27T00:00:00Z",
        updated_at: "2026-12-27T00:00:00Z",
      };
      const stuckDep = {
        id: "cdp-stuck",
        slug: "ace-stuck",
        connection_id: "ccn-async",
        artifact_id: "art-modal-ace-step-1-5-v1",
        driver: "modal",
        revision: 1,
        app_name: "m40wner-ace-stuck",
        remote_app_id: "",
        base_url: "",
        has_inference_secret: false,
        lifecycle_state: "deploying",
        health_status: "unknown",
        last_error: "lost launcher reply: interrupted by gateway restart",
        created_at: "2026-12-27T00:00:00Z",
        updated_at: "2026-12-27T00:00:00Z",
      };
      return route.fulfill({ json: { data: [asyncDep, stuckDep] } });
    });
    await page.route("**/api/v1/admin/compute/jobs*", (route) => {
      const jobs = [
        {
          id: "cjb-stuck",
          deployment_id: "cdp-stuck",
          connection_id: "ccn-async",
          revision: 1,
          action: "deploy",
          idempotency_key: "deploy:cdp-stuck:r1",
          status: "needs_reconcile",
          attempts: 1,
          remote_ref: "",
          sanitized_log: "",
          result_json: "{}",
          error_message: "lost launcher reply: interrupted by gateway restart",
          created_at: "2026-12-27T00:00:00Z",
          updated_at: "2026-12-27T00:01:00Z",
        },
      ];
      if (deployPhase !== "draft") {
        jobs.unshift({
          id: "cjb-async",
          deployment_id: "cdp-async",
          connection_id: "ccn-async",
          revision: 1,
          action: "deploy",
          idempotency_key: "deploy:cdp-async:r1",
          status: deployPhase === "running" ? "running" : "succeeded",
          attempts: 1,
          remote_ref: deployPhase === "deployed" ? "ap-async-1" : "",
          sanitized_log: "",
          result_json: "{}",
          error_message: "",
          lease_until: deployPhase === "running" ? new Date(Date.now() + 600_000).toISOString() : null,
          created_at: "2026-12-27T00:02:00Z",
          updated_at: "2026-12-27T00:02:00Z",
        } as (typeof jobs)[number]);
      }
      return route.fulfill({ json: { data: jobs } });
    });
    await page.route("**/api/v1/admin/compute/deployments/cdp-async/deploy", (route) => {
      deployPhase = "running";
      return route.fulfill({
        status: 202,
        json: {
          job: {
            id: "cjb-async",
            deployment_id: "cdp-async",
            connection_id: "ccn-async",
            revision: 1,
            action: "deploy",
            idempotency_key: "deploy:cdp-async:r1",
            status: "running",
            attempts: 1,
            remote_ref: "",
            sanitized_log: "",
            result_json: "{}",
            error_message: "",
            lease_until: new Date(Date.now() + 600_000).toISOString(),
            created_at: "2026-12-27T00:02:00Z",
            updated_at: "2026-12-27T00:02:00Z",
          },
        },
      });
    });

    await page.goto("/admin/compute?theme=light", { waitUntil: "networkidle" });

    // Stuck row immediately distinguishes needs_reconcile with enabled Reconcile action.
    const stuckRow = page.getByRole("row").filter({ hasText: "ace-stuck" });
    await expect(stuckRow).toContainText("Needs Reconcile");
    await expect(stuckRow.getByRole("button", { name: "Reconcile", exact: true })).toBeEnabled();

    // Clicking Deploy on draft row receives 202 Accepted, shows background banner, then auto-polls to deployed.
    const asyncRow = page.getByRole("row").filter({ hasText: "ace-async" });
    await asyncRow.getByRole("button", { name: "Deploy", exact: true }).click();
    await expect(page.getByText(/Deployment started in background/)).toBeVisible();
    await expect(asyncRow).toContainText("Running in background");
    await expect(asyncRow.getByRole("button", { name: "Reconcile", exact: true })).toBeDisabled();

    // Auto-polling converges the row to deployed with zero manual refresh.
    await expect(asyncRow).toContainText("deployed", { timeout: 10_000 });
    await expect(asyncRow).not.toContainText("Running in background");
    await assertNoHorizontalOverflow(page);
    expect(errors).toEqual([]);
  });
});
