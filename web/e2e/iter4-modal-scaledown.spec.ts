import { expect, test } from "@playwright/test";
import { useAdminSession } from "./m6-developer-fixtures";
import type { ComputeDeployment } from "../src/apps/admin/types-compute";

test("edits, retries after mismatch, reads back, and restores Modal GPU keep-warm time", async ({ page, baseURL }) => {
  const conn = {
    id: "conn-modal-a",
    name: "Studio stage",
    driver: "modal",
    enabled: true,
    status: "verified",
    egress_mode: "direct",
    namespace_prefix: "nsa",
  };
  let dep: ComputeDeployment = {
    id: "dep-h3-lite",
    slug: "h3-lite-stage",
    connection_id: conn.id,
    artifact_id: "art-modal-minimax-h3-lite-v1",
    driver: "modal",
    revision: 1,
    app_name: "nsa-h3-lite",
    remote_app_id: "ap-h3-lite",
    base_url: "https://h3-lite.example.test",
    has_inference_secret: true,
    lifecycle_state: "deployed",
    drain_deadline_at: null,
    health_status: "healthy",
    last_health_at: null,
    published_provider_id: null,
    published_model_id: null,
    published_route_id: null,
    last_error: "",
    created_at: "2026-01-01T00:00:00Z",
    updated_at: "2026-01-01T00:00:00Z",
    scaledown_window_override: null,
    scaledown_window_observed: 60,
    scaledown_sync_status: "inherited",
    scaledown_sync_error: "",
    scaledown_synced_at: "2026-01-01T00:05:00Z",
    artifact_default_scaledown_window: 60,
    effective_scaledown_window: 60,
    scaledown_source: "inherited",
    scaledown_supports_hot_update: true,
  };
  const nonHot: ComputeDeployment = {
    ...dep,
    id: "dep-runpod",
    slug: "runpod-worker",
    driver: "runpod",
    scaledown_supports_hot_update: false,
    scaledown_window_observed: null,
    scaledown_synced_at: null,
  };

  let setCalls = 0;
  let syncCalls = 0;
  let readCalls = 0;
  const pageErrors: string[] = [];
  const consoleErrors: string[] = [];

  page.on("pageerror", (err) => pageErrors.push(err.message));
  page.on("console", (msg) => {
    if (msg.type() === "error") consoleErrors.push(msg.text());
  });

  await page.route("**/compute/status", (route) => route.fulfill({ json: { enabled: true, capabilities: [] } }));
  await page.route("**/compute/connections", (route) => route.fulfill({ json: { data: [conn] } }));
  await page.route(/\/compute\/billing(?:\?.*)?$/, (route) => route.fulfill({ json: { accounts: [], leases: {} } }));
  await page.route("**/compute/deployments", (route) => route.fulfill({ json: { data: [dep, nonHot] } }));
  await page.route(`**/compute/deployments/${dep.id}/scaledown`, (route) => {
    const body = route.request().postDataJSON() as { scaledown_window_override: number | null };
    setCalls++;
    if (body.scaledown_window_override === 15) {
      dep = {
        ...dep,
        scaledown_window_override: 15,
        effective_scaledown_window: 15,
        scaledown_source: "override",
        scaledown_window_observed: null,
        scaledown_sync_status: "failed",
        scaledown_sync_error: "Modal autoscaler RPC timed out",
        scaledown_synced_at: null,
      };
    } else if (body.scaledown_window_override === 20) {
      dep = {
        ...dep,
        scaledown_window_override: 20,
        effective_scaledown_window: 20,
        scaledown_source: "override",
        scaledown_window_observed: 60,
        scaledown_sync_status: "mismatch",
        scaledown_sync_error: "GPU worker readback differs from the desired window",
        scaledown_synced_at: "2026-01-01T00:10:00Z",
      };
    } else if (body.scaledown_window_override === null) {
      dep = {
        ...dep,
        scaledown_window_override: null,
        effective_scaledown_window: 60,
        scaledown_source: "inherited",
        scaledown_window_observed: 60,
        scaledown_sync_status: "synced",
        scaledown_sync_error: "",
        scaledown_synced_at: "2026-01-01T00:15:00Z",
      };
    }
    return route.fulfill({ json: { deployment: dep } });
  });
  await page.route(`**/compute/deployments/${dep.id}/scaledown/sync`, (route) => {
    syncCalls++;
    dep = {
      ...dep,
      scaledown_window_observed: 20,
      scaledown_sync_status: "synced",
      scaledown_sync_error: "",
      scaledown_synced_at: "2026-01-01T00:12:00Z",
    };
    return route.fulfill({ json: { deployment: dep } });
  });
  await page.route(`**/compute/deployments/${dep.id}/scaledown/read`, (route) => {
    readCalls++;
    return route.fulfill({ json: { deployment: dep } });
  });

  await useAdminSession(page, baseURL!);
  await page.goto("/admin/compute");

  const h3Row = page.getByRole("row").filter({ hasText: "h3-lite-stage" });
  const runpodRow = page.getByRole("row").filter({ hasText: "runpod-worker" });
  await expect(h3Row).toContainText("Inherits artifact default");
  await expect(h3Row).toContainText("Last readback 60");
  await expect(h3Row).toContainText("Inherited");
  await expect(runpodRow).toContainText("—");
  await expect(runpodRow.getByRole("button", { name: "Edit keep-warm time" })).toHaveCount(0);

  await h3Row.getByRole("button", { name: "Edit keep-warm time" }).click();
  const drawer = page.getByRole("dialog");
  await expect(drawer).toContainText("GPU keep-warm time (seconds)");
  await expect(drawer.locator("dt", { hasText: /^Artifact default$/ }).locator("+ dd")).toHaveText("60");
  await expect(drawer.locator("dt", { hasText: /^Desired window$/ }).locator("+ dd")).toHaveText("60");
  await expect(drawer).toContainText("Last readback 60");
  await drawer.locator("#compute-scaledown-seconds").fill("1");
  await drawer.getByRole("button", { name: "Save and apply" }).click();
  await expect(drawer.getByRole("alert")).toContainText("2 to 3600");
  expect(setCalls).toBe(0);

  await drawer.locator("#compute-scaledown-seconds").fill("15");
  await drawer.getByRole("button", { name: "Save and apply" }).click();
  await expect(drawer).toContainText("Sync failed");
  await expect(drawer).toContainText("Modal autoscaler RPC timed out");
  await expect(drawer.locator("dt", { hasText: /^Artifact default$/ }).locator("+ dd")).toHaveText("60");
  await expect(drawer.locator("dt", { hasText: /^Desired window$/ }).locator("+ dd")).toHaveText("15");
  await expect(drawer.locator("dt", { hasText: /^Last readback time$/ }).locator("+ dd")).toHaveText("Unknown");
  await expect(drawer).toContainText("Last readback Unknown");
  await expect(drawer.getByRole("button", { name: "Retry sync" })).toBeVisible();
  expect(setCalls).toBe(1);

  await drawer.locator("#compute-scaledown-seconds").fill("20");
  await drawer.getByRole("button", { name: "Save and apply" }).click();
  await expect(drawer).toContainText("Readback mismatch");
  await expect(drawer).toContainText("GPU worker readback differs from the desired window");
  await expect(drawer.locator("dt", { hasText: /^Artifact default$/ }).locator("+ dd")).toHaveText("60");
  await expect(drawer.locator("dt", { hasText: /^Desired window$/ }).locator("+ dd")).toHaveText("20");
  await expect(drawer).toContainText("Last readback 60");
  await expect(drawer).toContainText("Confirmed window Unknown");
  expect(setCalls).toBe(2);

  // Reloading keeps the saved vs confirmed distinction intact.
  await page.reload();
  const reloadedRow = page.getByRole("row").filter({ hasText: "h3-lite-stage" });
  await expect(reloadedRow).toContainText("Readback mismatch");
  await expect(reloadedRow).toContainText("Deployment override");
  await expect(reloadedRow).toContainText("Last readback 60");
  await expect(reloadedRow).toContainText("Confirmed window Unknown");
  await reloadedRow.getByRole("button", { name: "Edit keep-warm time" }).click();

  await drawer.getByRole("button", { name: "Retry sync" }).click();
  await expect(drawer).toContainText("Applied");
  await expect(drawer.getByText("Confirmed window 20")).toBeVisible();
  await expect(drawer).toContainText("Last readback 20");
  expect(syncCalls).toBe(1);

  await drawer.getByRole("button", { name: "Read current settings" }).click();
  await expect(drawer).toContainText("Applied");
  await expect(drawer.getByText("Confirmed window 20")).toBeVisible();
  expect(readCalls).toBe(1);

  await drawer.getByRole("button", { name: "Restore artifact default" }).click();
  await expect(drawer).toContainText("Inherits artifact default");
  await expect(drawer.locator("dt", { hasText: /^Desired window$/ }).locator("+ dd")).toHaveText("60");
  await expect(drawer).toContainText("Applied");
  await expect(drawer.getByText("Confirmed window 60")).toBeVisible();
  await expect(drawer).toContainText("Last readback 60");
  expect(setCalls).toBe(3);

  expect(pageErrors).toEqual([]);
  expect(consoleErrors).toEqual([]);
});
