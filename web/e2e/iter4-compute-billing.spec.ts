import { expect, test } from "@playwright/test";
import { useAdminSession } from "./m6-developer-fixtures";
import type { ComputeBillingSnapshot } from "../src/apps/admin/types-compute";

test("shares one platform account bill, distinguishes zero and preserves a failed sync", async ({ page, baseURL }) => {
  const current = new Date().toISOString().slice(0, 7);
  const lastSuccess = current + "-01T01:20:00Z";
  const pending: ComputeBillingSnapshot = {
    driver: "modal", billing_account_id: "ta-shared", period: current, is_current_period: true, settled: false,
    detail_status: "unavailable", sync_state: "pending", summary: null,
  };
  const synced: ComputeBillingSnapshot = {
    ...pending, detail_status: "no_permission", sync_state: "synced", last_synced_at: lastSuccess,
    last_attempt_at: lastSuccess, summary: {
      currency: "USD", amount_basis: "adjusted", metered_micro: "0", adjustments_micro: "0", adjusted_micro: "0",
    },
  };
  const previous: ComputeBillingSnapshot = {
    ...synced, period: "2025-01", is_current_period: false, detail_status: "available",
    summary: { currency: "USD", amount_basis: "adjusted", metered_micro: "700000", adjustments_micro: "-50000", adjusted_micro: "650000" },
    resources: [{ resource_kind: "app", resource_id: "ap-fixture", environment: "stage", metered_micro: "500000" },
      { resource_kind: "unattributed", metered_micro: "200000" }],
  };
  const runpod: ComputeBillingSnapshot = {
    ...synced, driver: "runpod", billing_account_id: "org-runpod", detail_status: "available",
    summary: { currency: "USD", amount_basis: "metered", metered_micro: "500000", adjustments_micro: "0", adjusted_micro: "500000" },
  };
  let snapshot = pending;
  let attempts = 0;
  const stage = { id: "billing-stage", name: "Studio stage", driver: "modal", enabled: true, status: "verified", egress_mode: "direct" };
  const prod = { ...stage, id: "billing-prod", name: "Studio prod" };
  const pod = { ...stage, id: "billing-pod", name: "Render account", driver: "runpod" };
  await page.route("**/compute/status", (route) => route.fulfill({ json: { enabled: true, capabilities: [] } }));
  await page.route("**/compute/deployments", (route) => route.fulfill({ json: { data: [
    { id: "bill-deployment", slug: "Render worker", driver: "runpod", revision: 1, health_status: "healthy",
      lifecycle_state: "deployed", connection_id: pod.id, billing: { detail_status: "available", metered_micro: "125000" } },
    { id: "bill-no-access", slug: "Studio worker", driver: "modal", revision: 1, health_status: "healthy",
      lifecycle_state: "deployed", connection_id: stage.id, billing: { detail_status: "no_permission" } },
  ] } }));
  await page.route("**/compute/connections", (route) => route.fulfill({
    json: { data: [{ ...stage, billing: snapshot }, { ...prod, billing: snapshot }, { ...pod, billing: runpod }] },
  }));
  await page.route("**/compute/billing", (route) => route.fulfill({
    json: { accounts: snapshot.summary ? [snapshot, runpod] : [runpod], leases: {} },
  }));
  await page.route("**/compute/connections/*/billing?*", (route) => {
    const url = new URL(route.request().url());
    const currentBill = url.pathname.includes(pod.id) ? runpod : snapshot;
    return route.fulfill({ json: {
      snapshot: url.searchParams.get("period") === "2025-01" ? previous : currentBill,
      account_connection_count: currentBill.driver === "modal" ? 2 : 1,
    } });
  });
  await page.route("**/compute/connections/*/billing/sync", (route) => {
    expect(route.request().postDataJSON()).toEqual({ period: current });
    attempts++;
    if (attempts === 1) {
      snapshot = synced;
      return route.fulfill({ json: { snapshot, account_connection_count: 2 } });
    }
    snapshot = { ...synced, sync_state: "failed", last_error: "Fixture billing request failed." };
    return route.fulfill({
      status: 502, json: { snapshot, error: { code: "compute_billing_sync_failed", message: "Fixture sync failed." } },
    });
  });

  await useAdminSession(page, baseURL!);
  await page.goto("/admin/compute");
  await expect(page.getByRole("row").filter({ hasText: "Render worker" })).toContainText("$0.125 USD");
  await expect(page.getByRole("row").filter({ hasText: "Studio worker" })).toContainText("No deployment details");
  await page.getByRole("tab", { name: "Connections" }).click();
  const open = (name: string) => page.getByRole("row").filter({ has: page.getByText(name, { exact: true }) })
    .getByRole("button", { name: "View billing" }).click();
  await open(stage.name);
  const drawer = page.getByRole("dialog");
  const amount = drawer.getByTestId("billing-account-total");
  await expect(drawer.getByText("Awaiting first sync")).toBeVisible();
  await expect(amount).toHaveCount(0);
  await expect(drawer.getByText(/Current period · Unsettled/)).toBeVisible();
  await drawer.getByRole("button", { name: "Sync billing" }).click();
  await expect(amount).toHaveText("$0.00 USD");
  await expect(drawer.getByText(/No resource detail permission/)).toBeVisible();
  await expect(drawer.getByText(/2 connections share this billing account/)).toBeVisible();
  const successful = await drawer.getByText(/^Last successful sync/).textContent();

  await drawer.getByRole("button", { name: "Sync billing" }).click();
  await expect(drawer.getByRole("alert")).toContainText("Showing the last successful snapshot.");
  await expect(amount).toHaveText("$0.00 USD");
  await expect(drawer.getByText(/^Last successful sync/)).toHaveText(successful!);

  await drawer.locator("#compute-billing-period").fill("2025-01");
  await expect(amount).toHaveText("$0.65 USD");
  await expect(drawer.getByText(/App · ap-fixture · stage/)).toBeVisible();
  await expect(drawer.getByText(/Unattributed account costs · \$0.20/)).toBeVisible();
  await expect(drawer.getByText(/Current period · Unsettled/)).toHaveCount(0);
  await drawer.getByRole("button", { name: "Cancel" }).click();
  await expect(page.getByTestId("compute-billing-accounts").getByText(/ta-shared/)).toHaveCount(1);

  await open(pod.name);
  await expect(amount).toHaveText("$0.50 USD");
  await expect(drawer.getByText("Metered usage", { exact: true })).toBeVisible();
  await expect(drawer.getByText(/Customer retail charges use a separate ledger/)).toBeVisible();
});
