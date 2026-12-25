import { expect, test, type Locator } from "@playwright/test";

import { apiRequestWithSession, getAdminSession, routeCostCurrency, useAdminSession } from "./m6-developer-fixtures";

const SHOT_DIR = process.env.M16_SCREENSHOT_DIR || "";

async function maybeShot(page: import("@playwright/test").Page, name: string) {
  if (!SHOT_DIR) return;
  await page.screenshot({ path: `${SHOT_DIR}/${name}.png`, fullPage: false });
}

async function assertVerticalNoOverlap(a: Locator, b: Locator, label: string) {
  await a.scrollIntoViewIfNeeded();
  await b.scrollIntoViewIfNeeded();
  const boxA = await a.boundingBox();
  const boxB = await b.boundingBox();
  expect(boxA, `${label}: first box missing`).not.toBeNull();
  expect(boxB, `${label}: second box missing`).not.toBeNull();
  expect(boxB!.y, `${label}: second control overlapped first`).toBeGreaterThanOrEqual(boxA!.y + boxA!.height - 1);
}

test.describe("RelayMux M16 Multi-Account Modal Isolation & Admin Ownership", () => {
  test("verifies Select layout, deploy account linkage, deployments/proxies/providers/routes ownership", async ({
    page,
    baseURL,
  }) => {
    const errors: string[] = [];
    page.on("pageerror", (err) => errors.push(`pageerror: ${err.message}`));
    page.on("console", (msg) => {
      if (msg.type() === "error") errors.push(`console: ${msg.text()}`);
    });

    const base = baseURL!;
    const session = await getAdminSession(base);
    await useAdminSession(page, base);

    const tag = Date.now().toString(36).slice(-5);
    const createdProxyIds: string[] = [];
    const createdConnIds: string[] = [];
    const createdProvIds: string[] = [];
    const createdModelIds: string[] = [];

    try {
      // Seed 2 socks5h proxies + 1 https proxy + 2 Modal connections + 2 providers + 1 multi-account model.
      const p1Res = await apiRequestWithSession<{ id: string }>(base, session, "POST", "/api/v1/admin/proxies", {
        name: `m16-hk-${tag}`,
        protocol: "socks5",
        host: "127.0.0.1",
        port: 10811,
        enabled: true,
      });
      expect(p1Res.status).toBe(201);
      const p1Id = p1Res.data!.id;
      createdProxyIds.push(p1Id);

      const p2Res = await apiRequestWithSession<{ id: string }>(base, session, "POST", "/api/v1/admin/proxies", {
        name: `m16-jp-${tag}`,
        protocol: "http",
        host: "127.0.0.1",
        port: 10812,
        enabled: true,
      });
      expect(p2Res.status).toBe(201);
      const p2Id = p2Res.data!.id;
      createdProxyIds.push(p2Id);

      const pHttpsRes = await apiRequestWithSession<{ id: string }>(base, session, "POST", "/api/v1/admin/proxies", {
        name: `m16-https-${tag}`,
        protocol: "https",
        host: "127.0.0.1",
        port: 10813,
        enabled: true,
      });
      expect(pHttpsRes.status).toBe(201);
      createdProxyIds.push(pHttpsRes.data!.id);

      const c1Res = await apiRequestWithSession<{ id: string; namespace_prefix: string }>(
        base,
        session,
        "POST",
        "/api/v1/admin/compute/connections",
        {
          name: `modal-alpha-${tag}`,
          driver: "modal",
          credential_json: JSON.stringify({ token_id: "ak-m16-a", token_secret: "as-m16-a" }),
          egress_mode: "proxy_required",
          proxy_id: p1Id,
          namespace_prefix: `m1a${tag}`,
          workspace_id: `ta-a-${tag}`, environment_name: "staging",
        },
      );
      expect(c1Res.status).toBe(201);
      const c1 = c1Res.data!;
      createdConnIds.push(c1.id);

      const c2Res = await apiRequestWithSession<{ id: string; namespace_prefix: string }>(
        base,
        session,
        "POST",
        "/api/v1/admin/compute/connections",
        {
          name: `modal-beta-${tag}`,
          driver: "modal",
          credential_json: JSON.stringify({ token_id: "ak-m16-b", token_secret: "as-m16-b" }),
          egress_mode: "proxy_required",
          proxy_id: p2Id,
          namespace_prefix: `m1b${tag}`,
          workspace_id: `ta-b-${tag}`, environment_name: "staging",
        },
      );
      expect(c2Res.status).toBe(201);
      const c2 = c2Res.data!;
      createdConnIds.push(c2.id);

      // Seed 1 deployment on modal-alpha so we verify both the Deployments Account column and slug disambiguation.
      const existing = await apiRequestWithSession<{ data: Array<{ slug: string }> }>(
        base, session, "GET", "/api/v1/admin/compute/deployments",
      );
      expect(existing.status).toBe(200);
      const baseSlug = "vllm-serverless-llm";
      const slug = existing.data!.data.some((item) => item.slug === baseSlug) ? baseSlug + "-" + tag : baseSlug;
      const depRes = await apiRequestWithSession<{ id: string }>(
        base,
        session,
        "POST",
        "/api/v1/admin/compute/deployments",
        {
          slug,
          connection_id: c1.id,
          artifact_id: "art-modal-vllm-serverless-llm-v2",
        },
      );
      expect(depRes.status, depRes.raw).toBe(201);
      const depId = depRes.data!.id;

      // Seed 2 Modal providers (bound to c1 and c2) + 1 model with both mounted for failover/weighted ownership view.
      const prov1Res = await apiRequestWithSession<{ id: string }>(base, session, "POST", "/api/v1/admin/providers", {
        name: `m16-prov-a-${tag}`,
        protocol_type: "openai_chat",
        base_url: `https://org--${c1.namespace_prefix}-vllm.modal.run`,
        api_key: "wk-e2e-a.ws-e2e-a",
        compute_connection_id: c1.id,
        enabled: true,
      });
      expect(prov1Res.status).toBe(201);
      createdProvIds.push(prov1Res.data!.id);

      const prov2Res = await apiRequestWithSession<{ id: string }>(base, session, "POST", "/api/v1/admin/providers", {
        name: `m16-prov-b-${tag}`,
        protocol_type: "openai_chat",
        base_url: `https://org--${c2.namespace_prefix}-vllm.modal.run`,
        api_key: "wk-e2e-b.ws-e2e-b",
        compute_connection_id: c2.id,
        enabled: true,
      });
      expect(prov2Res.status).toBe(201);
      createdProvIds.push(prov2Res.data!.id);

      const currency = await routeCostCurrency(base, session, "USD");

      const modelId = `m16-qwen-${tag}`;
      const modelRes = await apiRequestWithSession(base, session, "POST", "/api/v1/admin/models", {
        id: modelId,
        display_name: "M16 Multi-Modal Qwen",
        modality: "llm",
        access_mode: "public",
        billing_mode: "per_call",
        fixed_micro: 200_000,
        min_hold_micro: 200_000,
        enabled: true,
      });
      expect(modelRes.status).toBe(200);
      createdModelIds.push(modelId);

      const costSpec = JSON.stringify({
        v: 1,
        currency,
        items: [{ meter: "calls", basis: 1, tiers: [{ price_micro: 50_000 }] }],
      });
      const r1Res = await apiRequestWithSession<{ id: string }>(
        base,
        session,
        "POST",
        `/api/v1/admin/models/${modelId}/routes`,
        {
          provider_id: prov1Res.data!.id,
          upstream_model: "qwen2.5-7b",
          priority: 10,
          weight: 100,
          cost_spec_json: costSpec,
          enabled: true,
        },
      );
      expect(r1Res.status).toBe(201);
      const r2Res = await apiRequestWithSession<{ id: string }>(
        base,
        session,
        "POST",
        `/api/v1/admin/models/${modelId}/routes`,
        {
          provider_id: prov2Res.data!.id,
          upstream_model: "qwen2.5-7b",
          priority: 20,
          weight: 100,
          cost_spec_json: costSpec,
          enabled: true,
        },
      );
      expect(r2Res.status).toBe(201);

      // 1. Compute Deployments tab: verify Account column & screenshot.
      await page.goto("/admin/compute?theme=light", { waitUntil: "networkidle" });
      const depAccountCell = page.getByTestId(`compute-dep-account-${depId}`);
      await expect(depAccountCell).toBeVisible({ timeout: 15_000 });
      await expect(depAccountCell).toContainText(`modal-alpha-${tag}`);
      await expect(depAccountCell).toContainText(c1.namespace_prefix);
      await expect(depAccountCell).toContainText("proxy_required");
      await expect(depAccountCell).toContainText(`m16-hk-${tag}`);
      await maybeShot(page, "01-compute-deployments-account");

      // 2. New Deployment drawer: verify vertical <Select> non-overlap + account linkage + v2 default.
      await page.getByRole("button", { name: "New Deployment", exact: true }).click();
      const deployDialog = page.getByRole("dialog");
      await expect(deployDialog).toBeVisible();
      const connSelect = deployDialog.getByTestId("compute-deploy-connection");
      const artSelect = deployDialog.locator("#compute-dep-art");
      await expect(connSelect).toBeVisible();
      await expect(artSelect).toBeVisible();
      await assertVerticalNoOverlap(connSelect, artSelect, "Deploy drawer connection vs artifact Select");

      // Pick vLLM v2 artifact -> select modal-alpha first, then switch to modal-beta -> verify namespace-prefixed app_name!
      await artSelect.click();
      await page.getByRole("option", { name: /vLLM · Qwen2\.5-7B-Instruct v1\.1\.0/ }).click();
      await connSelect.click();
      await page.getByRole("option", { name: new RegExp(`modal-alpha-${tag}.*${c1.namespace_prefix}.*m16-hk-${tag}`) }).click();
      await expect(deployDialog.locator("#compute-dep-slug")).toHaveValue(`vllm-serverless-llm-${c1.namespace_prefix}`);
      await expect(deployDialog.locator("#compute-dep-app")).toHaveValue(
        `${c1.namespace_prefix}-vllm-serverless-llm-${c1.namespace_prefix}`,
      );
      await expect(deployDialog.locator("#compute-dep-app")).not.toHaveValue(/^rm-/);

      // Switch target account to modal-beta -> app_name switches to m1b... and slug disambiguates with -<ns>!
      await connSelect.click();
      await page.getByRole("option", { name: new RegExp(`modal-beta-${tag}.*${c2.namespace_prefix}.*m16-jp-${tag}`) }).click();
      await expect(deployDialog.locator("#compute-dep-slug")).toHaveValue(`vllm-serverless-llm-${c2.namespace_prefix}`);
      await expect(deployDialog.locator("#compute-dep-app")).toHaveValue(
        `${c2.namespace_prefix}-vllm-serverless-llm-${c2.namespace_prefix}`,
      );
      await maybeShot(page, "02-compute-deploy-drawer-linkage");

      // Toggle "Show legacy versions" -> v1.0.0 appears marked superseded by v1.1.0.
      await deployDialog.getByTestId("compute-deploy-show-legacy").click();
      await artSelect.click();
      await expect(page.getByRole("option", { name: /vLLM · Qwen2\.5-7B-Instruct v1\.0\.0.*superseded by v1\.1\.0/i })).toBeVisible();
      await page.keyboard.press("Escape");
      await deployDialog.getByRole("button", { name: "Cancel" }).click();

      // 3. Connections tab: verify namespace, workspace, proxy, counts + Add Connection drawer Select non-overlap.
      await page.getByRole("tab", { name: "Connections" }).click();
      await expect(page.getByTestId(`compute-conn-namespace-${c1.id}`)).toContainText(c1.namespace_prefix);
      await expect(page.getByText(`ta-a-${tag}`)).toBeVisible();
      await expect(page.getByText(`m16-hk-${tag} (socks5h)`)).toBeVisible();
      await maybeShot(page, "03-compute-connections-table");

      await page.route("**/compute/modal/readiness", (route) => route.fulfill({ json: { ok: true } }));
      await page.getByRole("button", { name: "Add Connection" }).click();
      const connDialog = page.getByRole("dialog");
      await expect(connDialog).toBeVisible();
      // Verify Driver Select + Token Input vertical stacking and disabled used/https proxies.
      await assertVerticalNoOverlap(
        connDialog.locator("#compute-conn-driver"),
        connDialog.locator("#compute-conn-token-id"),
        "Connection drawer driver vs token",
      );
      await connDialog.locator("#compute-conn-proxy").click();
      await expect(page.getByRole("option", { name: new RegExp(`m16-hk-${tag}.*modal-alpha-${tag}`) })).toHaveAttribute(
        "data-disabled",
        "",
      );
      await expect(page.getByRole("option", { name: new RegExp(`m16-https-${tag}.*socks5h/http`, "i") })).toHaveAttribute(
        "data-disabled",
        "",
      );
      await page.keyboard.press("Escape");
      await connDialog.getByRole("button", { name: "Cancel" }).click();

      // 4. Providers & Proxies view: verify Bound Account column in Proxies and Ownership column in Providers.
      await page.goto("/admin/providers?theme=light", { waitUntil: "networkidle" });
      await expect(page.getByTestId(`provider-ownership-${prov1Res.data!.id}`)).toContainText(`modal-alpha-${tag}`);
      await expect(page.getByTestId(`provider-ownership-${prov1Res.data!.id}`)).toContainText(`m16-hk-${tag}`);
      await expect(page.getByTestId(`proxy-bound-account-${p1Id}`)).toContainText(`modal-alpha-${tag}`);
      await maybeShot(page, "04-providers-and-proxies-ownership");

      // 5. Models & Routes view: select model -> verify mounted routes show Modal account badge + proxy name!
      await page.goto("/admin/models?theme=light", { waitUntil: "networkidle" });
      await page.getByText("M16 Multi-Modal Qwen", { exact: true }).click();
      const routeBadge1 = page.getByTestId(`route-ownership-${r1Res.data!.id}`);
      const routeBadge2 = page.getByTestId(`route-ownership-${r2Res.data!.id}`);
      await expect(routeBadge1).toBeVisible({ timeout: 10_000 });
      await expect(routeBadge1).toContainText(`modal-alpha-${tag}`);
      await expect(routeBadge1).toContainText(c1.namespace_prefix);
      await expect(routeBadge1).toContainText(`m16-hk-${tag}`);
      await expect(routeBadge2).toContainText(`modal-beta-${tag}`);
      await expect(routeBadge2).toContainText(c2.namespace_prefix);
      await expect(routeBadge2).toContainText(`m16-jp-${tag}`);
      await maybeShot(page, "05-model-routes-ownership");

      expect(errors).toEqual([]);
    } finally {
      for (const id of createdModelIds) {
        await apiRequestWithSession(base, session, "DELETE", `/api/v1/admin/models/${id}`).catch(() => {});
      }
      for (const id of createdProvIds) {
        await apiRequestWithSession(base, session, "DELETE", `/api/v1/admin/providers/${id}`).catch(() => {});
      }
      for (const id of createdConnIds) {
        await apiRequestWithSession(base, session, "PUT", `/api/v1/admin/compute/connections/${id}`, {
          name: `cleanup-${id}`,
          egress_mode: "direct",
          proxy_id: null,
        }).catch(() => {});
        await apiRequestWithSession(base, session, "DELETE", `/api/v1/admin/compute/connections/${id}`).catch(() => {});
      }
      for (const id of createdProxyIds) {
        await apiRequestWithSession(base, session, "DELETE", `/api/v1/admin/proxies/${id}`).catch(() => {});
      }
    }
  });
});
