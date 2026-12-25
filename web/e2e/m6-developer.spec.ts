import { expect, test } from "@playwright/test";
import { grantClipboardAccess } from "./clipboard";
import { chooseSelectOption } from "./select";
import {
  ADMIN_EMAIL,
  ADMIN_PASS,
  FAKE_MODEL_IDS,
  adminLogin,
  assertNoHorizontalOverflow,
  attachErrorCollector,
  collectHealthProbeRequests,
  deleteAnnouncement,
  getAdminSession,
  headerValue,
  installFakeCatalogRoutes,
  loginForSession,
  readClipboard,
  restoreConsoleConfig,
  seedAnnouncement,
  seedUniqueUser,
  signInViaUI,
  snapshotConsoleConfig,
  sseBody,
  trackExternalRequests,
  uniqueToken,
  updateConsoleConfig,
} from "./m6-developer-fixtures";

const YUAN = "\u00a5";

function expectedClientTemplates(modelId: string, origin: string) {
  const openAiBase = `${origin}/v1`;
  const rootBase = origin;
  const key = "sk-rm-YOUR_API_KEY";
  const brand = "RelayMux";

  return [
    {
      id: "claude-code",
      label: "Claude Code",
      code: `# Claude Code — Anthropic-compatible endpoint
export ANTHROPIC_BASE_URL="${rootBase}"
export ANTHROPIC_AUTH_TOKEN="${key}"
export ANTHROPIC_MODEL="${modelId}"
claude`,
    },
    {
      id: "codex-cli",
      label: "Codex CLI",
      code: `# Codex CLI — OpenAI-compatible provider
export RELAYMUX_API_KEY="${key}"

cat >> ~/.codex/config.toml <<'EOF'
model = "${modelId}"
model_provider = "relaymux"

[model_providers.relaymux]
name = "${brand}"
base_url = "${openAiBase}"
env_key = "RELAYMUX_API_KEY"
wire_api = "responses"
EOF

codex`,
    },
    {
      id: "cursor",
      label: "Cursor",
      code: `# Cursor — Settings → Models
API Key: ${key}
Override OpenAI Base URL: ${openAiBase}
Model Name: ${modelId}`,
    },
    {
      id: "cherry-studio",
      label: "Cherry Studio",
      code: `# Cherry Studio — Settings → Model Providers → Add Provider
Provider Type: OpenAI Compatible
API Host: ${openAiBase}
API Key: ${key}
Model ID: ${modelId}`,
    },
    {
      id: "openai-sdk",
      label: "OpenAI SDK",
      code: `# pip install openai
from openai import OpenAI

client = OpenAI(
    base_url="${openAiBase}",
    api_key="${key}",
)
response = client.chat.completions.create(
    model="${modelId}",
    messages=[{"role": "user", "content": "Hello"}],
)
print(response.choices[0].message.content)`,
    },
    {
      id: "anthropic-sdk",
      label: "Anthropic SDK",
      code: `# pip install anthropic
from anthropic import Anthropic

client = Anthropic(
    base_url="${rootBase}",
    api_key="${key}",
)
message = client.messages.create(
    model="${modelId}",
    max_tokens=256,
    messages=[{"role": "user", "content": "Hello"}],
)
print(message.content[0].text)`,
    },
  ];
}

async function copyAndExpectClipboard(
  page: import("@playwright/test").Page,
  button: import("@playwright/test").Locator,
  expected: string,
) {
  await button.click();
  await expect(button).toContainText("Copied");
  await expect.poll(() => readClipboard(page)).toBe(expected);
}

async function expectKeyNotStored(page: import("@playwright/test").Page, key: string) {
  const state = await page.evaluate(() => ({
    local: JSON.stringify(window.localStorage),
    session: JSON.stringify(window.sessionStorage),
    cookie: document.cookie,
  }));
  expect(state.local).not.toContain(key);
  expect(state.session).not.toContain(key);
  expect(state.cookie).not.toContain(key);
}

async function sessionAuthenticated(baseURL: string, cookie: string): Promise<boolean> {
  const res = await fetch(`${baseURL}/api/v1/auth/session`, { headers: { Cookie: cookie } });
  expect(res.status).toBe(200);
  const data = (await res.json()) as { authenticated?: boolean };
  return Boolean(data.authenticated);
}

test.describe("RelayMux M6-3 developer & customer surfaces", () => {
  test("Docs catalog cards/table/unit, copy ID, six templates, drawer, FAQ, onboarding, configured /health latency", async ({
    page,
    context,
    browserName,
    baseURL,
  }) => {
    test.setTimeout(120_000);
    const base = baseURL!;
    const runId = uniqueToken("m6-docs");
    const faqItems = [
      {
        question: `M6 FAQ ${runId}: How do I call the gateway?`,
        answer: `Send requests to ${base}/v1 with a virtual key; probe ${base}/health for local latency.`,
      },
      {
        question: `M6 FAQ ${runId}: Where are client templates?`,
        answer: "Open Quickstart and use Client Quick Config for six ready-to-run templates.",
      },
    ];
    const endpointName = `Same-Origin Health Probe ${runId}`;

    const admin = await getAdminSession(base);
    const snapshot = await snapshotConsoleConfig(base, admin);
    const errors = attachErrorCollector(page);
    const externalRequests = trackExternalRequests(page);
    const healthRequests = collectHealthProbeRequests(page);

    await installFakeCatalogRoutes(page);
    await grantClipboardAccess(context, browserName, base);

    try {
      await updateConsoleConfig(base, admin, {
        faq_items: faqItems,
        gateway_endpoints: [
          {
            name: endpointName,
            description: "Local same-origin /health latency target",
            url: `${base}/health`,
          },
        ],
      });

      await page.goto("/models?theme=light", { waitUntil: "networkidle" });
      await assertNoHorizontalOverflow(page);

      const catalog = page.locator("#catalog-table");
      await expect(catalog.getByTestId("docs-view-cards")).toHaveAttribute("aria-pressed", "true");
      await catalog.getByTestId("docs-view-table").click();
      await expect(catalog.locator("tbody tr")).toHaveCount(3);
      const alphaRow = catalog.locator("tbody tr").filter({ hasText: FAKE_MODEL_IDS.llm });
      await expect(alphaRow).toContainText("M6 Alpha LLM");
      await expect(alphaRow).toContainText("POST /v1/chat/completions");
      await expect(alphaRow).toContainText(`${YUAN}12.00`);
      await expect(alphaRow).toContainText(`${YUAN}60.00`);
      await expect(alphaRow).toContainText("per 1M");
      await expect(alphaRow).toContainText("99.5%");
      await expect(alphaRow).toContainText("420 ms");
      await expect(alphaRow).toContainText("42.5 tok/s");

      await page.getByTestId("docs-unit-1k").click();
      await expect(page.getByTestId("docs-unit-1k")).toHaveAttribute("aria-pressed", "true");
      await expect(alphaRow).toContainText(`${YUAN}0.012`);
      await expect(alphaRow).toContainText(`${YUAN}0.06`);
      await expect(alphaRow).toContainText("per 1K");
      await page.getByTestId("docs-unit-1m").click();
      await expect(page.getByTestId("docs-unit-1m")).toHaveAttribute("aria-pressed", "true");
      await expect(alphaRow).toContainText("per 1M");

      await copyAndExpectClipboard(
        page,
        alphaRow.getByTestId(`docs-copy-model-${FAKE_MODEL_IDS.llm}`),
        FAKE_MODEL_IDS.llm,
      );

      await alphaRow.getByTestId(`docs-model-detail-${FAKE_MODEL_IDS.llm}`).click();
      const docsDrawer = page.getByTestId("docs-model-drawer");
      await expect(docsDrawer).toBeVisible();
      await expect(docsDrawer).toContainText(FAKE_MODEL_IDS.llm);
      await expect(docsDrawer).toContainText("POST /v1/chat/completions");
      await expect(docsDrawer).toContainText(`${YUAN}12.00`);
      await expect(docsDrawer).toContainText("per 1M");
      await expect(docsDrawer).toContainText("Streaming");
      const detailMetrics = docsDrawer.getByTestId("docs-detail-metrics");
      await expect(detailMetrics).toContainText("99.5%");
      await expect(detailMetrics).toContainText("420 ms");
      await expect(detailMetrics).toContainText("42.5 tok/s");
      await copyAndExpectClipboard(
        page,
        docsDrawer.locator("button").filter({ hasText: /Copy ID|Copied/ }),
        FAKE_MODEL_IDS.llm,
      );
      // Keep the closing layer mounted while switching views and opening the card drawer.
      const drawerExit = await page.addStyleTag({ content: '.rm-drawer[data-state="closed"] { animation-duration: 5s; }' });
      await page.getByRole("button", { name: "Close drawer" }).click();
      await expect(docsDrawer).toBeHidden();

      await page.getByTestId("docs-view-cards").click();
      await expect(page.getByTestId("docs-view-cards")).toHaveAttribute("aria-pressed", "true");
      const cards = page.getByTestId("docs-model-cards");
      await expect(cards.getByTestId(`docs-model-card-${FAKE_MODEL_IDS.llm}`)).toBeVisible();
      await expect(cards.getByTestId(`docs-model-card-${FAKE_MODEL_IDS.video}`)).toContainText(
        `${YUAN}1.80`,
      );
      await expect(cards.getByTestId(`docs-model-card-${FAKE_MODEL_IDS.image}`)).toBeVisible();
      await page.getByTestId("docs-unit-1k").click();
      const alphaCard = cards.getByTestId(`docs-model-card-${FAKE_MODEL_IDS.llm}`);
      await expect(alphaCard).toContainText(`${YUAN}0.012`);
      await expect(alphaCard).toContainText("per 1K");
      await copyAndExpectClipboard(
        page,
        alphaCard.getByTestId(`docs-copy-model-${FAKE_MODEL_IDS.llm}`),
        FAKE_MODEL_IDS.llm,
      );
      await alphaCard.getByTestId(`docs-model-detail-${FAKE_MODEL_IDS.llm}`).click();
      await expect(docsDrawer).toBeVisible();
      await expect(docsDrawer).toContainText(FAKE_MODEL_IDS.llm);
      await expect(docsDrawer).toContainText(`${YUAN}0.012`);
      await expect(docsDrawer).toContainText("per 1K");
      await drawerExit.evaluate((style) => style.parentNode?.removeChild(style));
      await page.getByRole("button", { name: "Close drawer" }).click();
      await expect(docsDrawer).toBeHidden();
      await page.getByTestId("docs-view-table").click();
      await expect(catalog.locator("tbody tr")).toHaveCount(3);

      await page.goto("/?theme=light#faq", { waitUntil: "networkidle" });
      const docsFaq = page.getByTestId("docs-faq");
      await expect(docsFaq).toContainText(faqItems[0].question);
      const firstQuestion = docsFaq.getByRole("button", { name: faqItems[0].question });
      await firstQuestion.scrollIntoViewIfNeeded();
      await firstQuestion.click();
      await expect(firstQuestion).toHaveAttribute("aria-expanded", "true");
      const firstFaqRegion = docsFaq.getByRole("region", { name: faqItems[0].question });
      await expect(firstFaqRegion).toBeVisible();
      await expect(firstFaqRegion).toContainText(faqItems[0].answer);
      const secondQuestion = docsFaq.getByRole("button", { name: faqItems[1].question });
      await secondQuestion.click();
      await expect(firstQuestion).toHaveAttribute("aria-expanded", "false");
      await expect(secondQuestion).toHaveAttribute("aria-expanded", "true");
      await expect(firstFaqRegion).toBeHidden();
      await expect(docsFaq.getByRole("region", { name: faqItems[1].question })).toContainText(faqItems[1].answer);
      await assertNoHorizontalOverflow(page);

      await page.goto("/docs/quickstart?theme=light", { waitUntil: "networkidle" });
      await assertNoHorizontalOverflow(page);

      const onboarding = page.getByTestId("docs-quickstart-onboarding");
      await expect(onboarding).toBeVisible();
      await expect(page.getByTestId("docs-onboarding-step-1")).toBeVisible();
      await expect(page.getByTestId("docs-onboarding-step-2")).toBeVisible();
      await expect(page.getByTestId("docs-onboarding-step-3")).toBeVisible();
      const onboardingToggle = page.getByTestId("docs-onboarding-toggle");
      await expect(onboardingToggle).toHaveAttribute("aria-expanded", "true");
      await onboardingToggle.click();
      await expect(onboardingToggle).toHaveAttribute("aria-expanded", "false");
      await expect(page.getByTestId("docs-onboarding-step-1")).toHaveCount(0);
      await onboardingToggle.click();
      await expect(page.getByTestId("docs-onboarding-step-1")).toBeVisible();

      const clientConfig = page.getByTestId("docs-client-quick-config");
      await expect(clientConfig).toBeVisible();
      const templates = expectedClientTemplates(FAKE_MODEL_IDS.llm, base);
      for (const template of templates) {
        await clientConfig.getByRole("tab", { name: template.label, exact: true }).click();
        const content = clientConfig.getByTestId(`docs-client-template-${template.id}`);
        await expect(content).toBeVisible();
        expect(await content.locator("code").textContent()).toBe(template.code);
        await expect(content.getByRole("button", { name: "Copy", exact: true })).toBeVisible();
      }
      await clientConfig.getByRole("tab", { name: "Claude Code", exact: true }).click();
      const firstTemplate = clientConfig.getByTestId("docs-client-template-claude-code");
      await copyAndExpectClipboard(page, firstTemplate.locator("button").first(), templates[0].code);

      await page.goto("/status?theme=light#latency", { waitUntil: "networkidle" });
      const latencyTester = page.getByTestId("docs-latency-tester");
      await expect(latencyTester).toBeVisible();
      const latencyRow = latencyTester
        .locator('[data-testid^="docs-latency-row-"]')
        .filter({ hasText: endpointName });
      await expect(latencyRow).toContainText(`${base}/health`);
      const healthCountBefore = healthRequests.length;
      await latencyRow.locator('[data-testid^="docs-latency-test-"]').click();
      const latencyResult = latencyRow.locator('[data-testid^="docs-latency-result-"]');
      await expect(latencyResult).toHaveAttribute("data-state", "success");
      await expect(latencyResult).toContainText(/HTTP 200/);
      await expect(latencyResult).toContainText(/\d+ ms/);
      await expect.poll(() => healthRequests.length).toBeGreaterThan(healthCountBefore);
      const probe = healthRequests[healthRequests.length - 1];
      expect(probe.url).toBe(`${base}/health`);
      expect(headerValue(probe.headers, "cookie")).toBe("");
      expect(headerValue(probe.headers, "authorization")).toBe("");

      expect(errors).toEqual([]);
      expect(externalRequests).toEqual([]);
    } finally {
      await restoreConsoleConfig(base, snapshot);
    }
  });

  test("Portal models cards/table/unit, copy ID, drawer, FAQ, bell, onboarding, multi-turn SSE chat without credentials", async ({
    page,
    context,
    browserName,
    baseURL,
  }) => {
    test.setTimeout(150_000);
    const base = baseURL!;
    const runId = uniqueToken("m6-portal");
    const faqItems = [
      {
        question: `M6 Portal FAQ ${runId}: How do I use the Playground?`,
        answer: "Paste a virtual key in memory, pick a model, and stream a chat request.",
      },
    ];
    const endpointName = `Portal Health Probe ${runId}`;
    const announcementTitle = `M6 Announcement ${runId}`;
    const announcementBody = `Maintenance notice ${runId}: devices remain available.`;

    const admin = await getAdminSession(base);
    const snapshot = await snapshotConsoleConfig(base, admin);
    let announcementId = "";
    let user: Awaited<ReturnType<typeof seedUniqueUser>> | null = null;
    const errors = attachErrorCollector(page);
    const externalRequests = trackExternalRequests(page);
    const healthRequests = collectHealthProbeRequests(page);

    await installFakeCatalogRoutes(page);
    await grantClipboardAccess(context, browserName, base);

    try {
      user = await seedUniqueUser(base, admin, "portal");
      await updateConsoleConfig(base, admin, {
        faq_items: faqItems,
        gateway_endpoints: [
          {
            name: endpointName,
            description: "Local same-origin /health latency target",
            url: `${base}/health`,
          },
        ],
      });
      announcementId = await seedAnnouncement(
        base,
        admin,
        announcementTitle,
        announcementBody,
      );

      await page.goto("/portal?theme=light", { waitUntil: "networkidle" });
      await signInViaUI(page, user.email, user.password);
      await expect(page.getByTestId("portal-wallet-balance")).toBeVisible({ timeout: 15_000 });
      await assertNoHorizontalOverflow(page);

      const bell = page.getByTestId("portal-notification-bell");
      await expect(bell).toBeVisible();
      await expect(page.getByTestId("portal-notification-count")).toHaveText(/^[1-9]\d*$/);
      await bell.click();
      const popover = page.getByTestId("portal-notification-popover");
      await expect(popover).toBeVisible();
      await expect(popover).toContainText(announcementTitle);
      await expect(popover).toContainText(announcementBody);
      await expect(popover).toContainText("Pinned");
      const popoverBox = await popover.boundingBox();
      const viewport = page.viewportSize();
      expect(popoverBox).not.toBeNull();
      expect(viewport).not.toBeNull();
      expect(popoverBox!.x).toBeGreaterThanOrEqual(0);
      expect(popoverBox!.y).toBeGreaterThanOrEqual(0);
      expect(popoverBox!.x + popoverBox!.width).toBeLessThanOrEqual(viewport!.width + 1);
      expect(popoverBox!.y + popoverBox!.height).toBeLessThanOrEqual(viewport!.height + 1);
      await page.keyboard.press("Escape");
      await expect(popover).toBeHidden();
      await expect(bell).toBeFocused();

      const onboarding = page.getByTestId("portal-onboarding");
      await expect(onboarding).toBeVisible({ timeout: 15_000 });
      const progress = page.getByTestId("portal-onboarding-progress");
      await expect(progress).toContainText("0 of 3 completed");
      const onboardingModel = page.getByTestId("portal-onboarding-model-select");
      await expect(onboardingModel).toHaveAttribute("role", "combobox");
      await chooseSelectOption(page, onboardingModel, FAKE_MODEL_IDS.llm);
      await expect(onboardingModel).toContainText(FAKE_MODEL_IDS.llm);
      await expect(progress).toContainText("1 of 3 completed");
      await expect(onboarding).toContainText("Selected model:");
      await expect(onboarding).toContainText(FAKE_MODEL_IDS.llm);
      await expect
        .poll(() =>
          page.evaluate(() => window.localStorage.getItem("relaymux_portal_onboarding_model")),
        )
        .toBe(FAKE_MODEL_IDS.llm);
      const onboardingToggle = page.getByTestId("portal-onboarding-toggle");
      await expect(onboardingToggle).toHaveAttribute("aria-expanded", "true");
      await onboardingToggle.click();
      await expect(onboardingToggle).toHaveAttribute("aria-expanded", "false");
      await expect(page.locator("#portal-onboarding-steps")).toHaveCount(0);
      await expect
        .poll(() =>
          page.evaluate(() => window.localStorage.getItem("relaymux_portal_onboarding_collapsed")),
        )
        .toBe("1");
      await page.reload({ waitUntil: "networkidle" });
      await expect(page.getByTestId("portal-wallet-balance")).toBeVisible({ timeout: 15_000 });
      await expect(page.getByTestId("portal-onboarding-progress")).toContainText(
        "1 of 3 completed",
      );
      await expect(page.getByTestId("portal-onboarding-toggle")).toHaveAttribute(
        "aria-expanded",
        "false",
      );
      await expect(page.locator("#portal-onboarding-steps")).toHaveCount(0);
      await page.getByTestId("portal-onboarding-toggle").click();
      await expect(page.getByTestId("portal-onboarding-model-select")).toContainText(
        FAKE_MODEL_IDS.llm,
      );

      const portalFaq = page.getByTestId("portal-faq");
      await expect(portalFaq).toContainText(faqItems[0].question);
      const portalFaqTrigger = portalFaq.getByRole("button", { name: faqItems[0].question });
      await portalFaqTrigger.scrollIntoViewIfNeeded();
      await portalFaqTrigger.click();
      await expect(portalFaqTrigger).toHaveAttribute("aria-expanded", "true");
      const portalFaqRegion = portalFaq.getByRole("region", { name: faqItems[0].question });
      await expect(portalFaqRegion).toBeVisible();
      await expect(portalFaqRegion).toContainText(faqItems[0].answer);

      const endpointCards = page.getByTestId("portal-gateway-endpoints");
      await expect(endpointCards).toBeVisible();
      const endpointCard = endpointCards
        .locator('[data-testid="portal-gateway-endpoint"]')
        .filter({ hasText: endpointName });
      await expect(endpointCard).toContainText(`${base}/health`);
      const portalHealthBefore = healthRequests.length;
      await endpointCard.getByTestId("portal-endpoint-latency-test").click();
      const endpointResult = endpointCard.getByTestId("portal-endpoint-latency-result");
      await expect(endpointResult).toContainText(/\d+ ms/);
      await expect.poll(() => healthRequests.length).toBeGreaterThan(portalHealthBefore);
      const portalProbe = healthRequests[healthRequests.length - 1];
      expect(portalProbe.url).toBe(`${base}/health`);
      expect(headerValue(portalProbe.headers, "cookie")).toBe("");
      expect(headerValue(portalProbe.headers, "authorization")).toBe("");
      await assertNoHorizontalOverflow(page);

      await page.goto("/portal/models?theme=light", { waitUntil: "networkidle" });
      const modelsSection = page.getByTestId("portal-models-section");
      await expect(modelsSection).toBeVisible();
      await expect(modelsSection.getByTestId("portal-market-cards")).toHaveAttribute("aria-pressed", "true");
      await modelsSection.getByTestId("portal-market-table").click();
      await expect(modelsSection.locator("tbody tr")).toHaveCount(3);
      await expect(modelsSection).toContainText("Access Tier: M6 Dev Tier");
      const portalRow = modelsSection
        .locator("tbody tr")
        .filter({ hasText: FAKE_MODEL_IDS.llm });
      await expect(portalRow).toContainText("M6 Alpha LLM");
      await expect(portalRow).toContainText("Available");
      await expect(portalRow).toContainText(`${YUAN}12.00`);
      await expect(portalRow).toContainText(`${YUAN}60.00`);
      await expect(portalRow).toContainText("per 1M");
      await expect(portalRow).toContainText("99.5%");
      await expect(portalRow).toContainText("420 ms");
      await expect(portalRow).toContainText("42.5 tok/s");

      const unitButton = page.getByTestId("portal-market-unit");
      await expect(unitButton).toContainText("/1M");
      await unitButton.click();
      await expect(unitButton).toContainText("/1K");
      await expect(portalRow).toContainText(`${YUAN}0.012`);
      await expect(portalRow).toContainText(`${YUAN}0.06`);
      await expect(portalRow).toContainText("per 1K");

      await copyAndExpectClipboard(
        page,
        portalRow.getByTestId("portal-model-copy"),
        FAKE_MODEL_IDS.llm,
      );
      await expect(page.getByRole("dialog")).toHaveCount(0);

      await page.getByTestId("portal-market-cards").click();
      await expect(page.getByTestId("portal-market-cards")).toHaveAttribute("aria-pressed", "true");
      await expect(modelsSection.getByRole("heading", { name: "M6 Alpha LLM" })).toBeVisible();
      await expect(modelsSection.getByRole("heading", { name: "M6 Beta Video" })).toBeVisible();
      await expect(modelsSection.getByRole("heading", { name: "M6 Gamma Image" })).toBeVisible();
      await expect(modelsSection).toContainText("99.5%");
      await expect(modelsSection).toContainText("42.5 tok/s");
      await expect(modelsSection).toContainText(`${YUAN}0.012`);
      await expect(modelsSection).toContainText("per 1K");
      await expect(modelsSection.getByTestId("portal-model-copy")).toHaveCount(3);
      await expect(modelsSection.getByTestId("portal-model-detail")).toHaveCount(3);
      await copyAndExpectClipboard(
        page,
        modelsSection.getByTestId("portal-model-copy").first(),
        FAKE_MODEL_IDS.llm,
      );
      await modelsSection.getByTestId("portal-model-detail").first().click();
      const portalDrawer = page.getByTestId("portal-model-detail-drawer");
      await expect(portalDrawer).toBeVisible();
      await expect(portalDrawer).toContainText(FAKE_MODEL_IDS.llm);
      await expect(portalDrawer).toContainText("M6 Alpha LLM");
      await expect(portalDrawer).toContainText("M6 Dev Tier");
      await expect(portalDrawer).toContainText("Token-based");
      await expect(portalDrawer).toContainText(`${YUAN}0.012`);
      await expect(portalDrawer).toContainText(`${YUAN}0.06`);
      await expect(portalDrawer).toContainText("per 1K");
      await expect(portalDrawer).toContainText("99.5%");
      await expect(portalDrawer).toContainText("420 ms");
      await expect(portalDrawer).toContainText("42.5 tok/s");
      await copyAndExpectClipboard(
        page,
        portalDrawer.getByTestId("portal-model-detail-copy"),
        FAKE_MODEL_IDS.llm,
      );
      await page.getByRole("button", { name: "Close drawer" }).click();
      await expect(portalDrawer).toBeHidden();
      await page.getByTestId("portal-market-table").click();
      await expect(modelsSection.locator("tbody tr")).toHaveCount(3);
      await assertNoHorizontalOverflow(page);

      const chatRequests: Array<{
        headers: Record<string, string>;
        body: Record<string, unknown>;
      }> = [];
      let chatTurn = 0;
      await page.route(
        (url) => url.pathname === "/v1/chat/completions",
        async (route) => {
          const request = route.request();
          const headers = await request.allHeaders();
          const body = request.postDataJSON() as Record<string, unknown>;
          chatRequests.push({ headers, body });
          chatTurn += 1;
          await new Promise((resolve) => setTimeout(resolve, 90));
          const responseBody =
            chatTurn === 1
              ? sseBody(["Hello", " from", " SSE"], {
                  prompt_tokens: 11,
                  completion_tokens: 7,
                  total_tokens: 18,
                })
              : sseBody(["Second", " answer"], {
                  prompt_tokens: 17,
                  completion_tokens: 9,
                  total_tokens: 26,
                });
          await route.fulfill({
            status: 200,
            headers: {
              "content-type": "text/event-stream; charset=utf-8",
              "cache-control": "no-store",
            },
            body: responseBody,
          });
        },
      );

      await page.goto("/portal/playground?theme=light", { waitUntil: "networkidle" });
      const playground = page.getByTestId("portal-playground");
      await expect(playground).toBeVisible();
      await expect(page.getByTestId("playground-memory-note")).toContainText("Memory-only key");
      const playgroundModel = page.getByTestId("playground-chat-model");
      await expect(playgroundModel).toHaveAttribute("role", "combobox");
      await expect(playgroundModel).toContainText(FAKE_MODEL_IDS.llm);

      const memoryKey = `sk-rm-${runId}-memory-only`;
      await page.getByTestId("playground-api-key").fill(memoryKey);
      await expectKeyNotStored(page, memoryKey);
      await page.getByTestId("playground-system").fill("M6 system prompt");
      await page.getByTestId("playground-temperature").fill("0.3");
      await page.getByTestId("playground-max-tokens").fill("128");

      const promptInput = page.locator("#playground-chat-prompt");
      const sendButton = page.getByTestId("playground-send");
      await promptInput.fill("M6 first turn");
      await sendButton.click();
      const chatOutput = page.getByTestId("playground-chat-output");
      await expect(chatOutput).toBeVisible();
      const history = chatOutput.getByRole("log", { name: "Conversation" });
      await expect(history).toContainText("M6 first turn");
      await expect(history).toContainText("Hello from SSE");
      await expect(sendButton).toBeEnabled();
      const ttftOne = page.getByTestId("playground-ttft");
      await expect(ttftOne).toContainText(/\d+ ms/);
      const ttftOneMs = Number((await ttftOne.innerText()).match(/(\d+) ms/)?.[1] ?? "0");
      expect(ttftOneMs).toBeGreaterThan(0);
      const tokensOne = page.getByTestId("playground-tokens");
      expect(await tokensOne.innerText()).toMatch(/Tokens:\s*7$/);
      await expect.poll(() => chatRequests.length).toBe(1);
      const firstRequest = chatRequests[0];
      expect(headerValue(firstRequest.headers, "authorization")).toBe(`Bearer ${memoryKey}`);
      expect(headerValue(firstRequest.headers, "cookie")).toBe("");
      expect(headerValue(firstRequest.headers, "x-csrf-token")).toBe("");
      expect(firstRequest.body).toEqual({
        model: FAKE_MODEL_IDS.llm,
        stream: true,
        messages: [
          { role: "system", content: "M6 system prompt" },
          { role: "user", content: "M6 first turn" },
        ],
        temperature: 0.3,
        max_tokens: 128,
      });
      await expectKeyNotStored(page, memoryKey);

      await promptInput.fill("M6 second turn");
      await sendButton.click();
      await expect(history).toContainText("M6 second turn");
      await expect(history).toContainText("Second answer");
      await expect(sendButton).toBeEnabled();
      const ttftTwo = page.getByTestId("playground-ttft");
      await expect(ttftTwo).toContainText(/\d+ ms/);
      const ttftTwoMs = Number((await ttftTwo.innerText()).match(/(\d+) ms/)?.[1] ?? "0");
      expect(ttftTwoMs).toBeGreaterThan(0);
      const tokensTwo = page.getByTestId("playground-tokens");
      expect(await tokensTwo.innerText()).toMatch(/Tokens:\s*9$/);
      await expect.poll(() => chatRequests.length).toBe(2);
      const secondRequest = chatRequests[1];
      expect(headerValue(secondRequest.headers, "authorization")).toBe(`Bearer ${memoryKey}`);
      expect(headerValue(secondRequest.headers, "cookie")).toBe("");
      expect(headerValue(secondRequest.headers, "x-csrf-token")).toBe("");
      expect(secondRequest.body).toEqual({
        model: FAKE_MODEL_IDS.llm,
        stream: true,
        messages: [
          { role: "system", content: "M6 system prompt" },
          { role: "user", content: "M6 first turn" },
          { role: "assistant", content: "Hello from SSE" },
          { role: "user", content: "M6 second turn" },
        ],
        temperature: 0.3,
        max_tokens: 128,
      });
      await expectKeyNotStored(page, memoryKey);
      await assertNoHorizontalOverflow(page);

      const clearButton = page.getByTestId("playground-clear");
      await expect(clearButton).toBeEnabled();
      await clearButton.click();
      await expect(page.getByTestId("playground-chat-output")).toHaveCount(0);
      await expect(clearButton).toBeDisabled();
      await expectKeyNotStored(page, memoryKey);

      expect(errors).toEqual([]);
      expect(externalRequests).toEqual([]);
    } finally {
      if (announcementId) {
        await deleteAnnouncement(base, announcementId);
      }
      await restoreConsoleConfig(base, snapshot);
    }
  });

  test("Portal account shows real current/sibling sessions with single delete and revoke-others", async ({
    page,
    baseURL,
  }) => {
    test.setTimeout(90_000);
    const base = baseURL!;
    const admin = await getAdminSession(base);
    const user = await seedUniqueUser(base, admin, "portal-sessions");
    const siblingOneUA = `M6-Portal-Sibling-One/${uniqueToken("ua")}`;
    const siblingTwoUA = `M6-Portal-Sibling-Two/${uniqueToken("ua")}`;
    const siblingOne = await loginForSession(base, user.email, user.password, siblingOneUA);
    const siblingTwo = await loginForSession(base, user.email, user.password, siblingTwoUA);
    const errors = attachErrorCollector(page);
    const externalRequests = trackExternalRequests(page);

    await page.goto("/portal/account?theme=light", { waitUntil: "networkidle" });
    await signInViaUI(page, user.email, user.password);
    const account = page.getByTestId("portal-account-section");
    await expect(account).toBeVisible({ timeout: 15_000 });
    await expect(account).toContainText(user.email);
    const devices = page.getByTestId("session-devices");
    await expect(devices).toBeVisible();
    const sessionList = devices.getByRole("list", { name: "Active sessions" });
    await expect(sessionList).toBeVisible({ timeout: 15_000 });
    await expect(sessionList.locator("li")).toHaveCount(3);

    const currentRow = page.getByTestId("session-current");
    await expect(currentRow).toBeVisible();
    await expect(currentRow).toContainText("Current session");
    await expect(currentRow.getByTestId("session-revoke")).toHaveCount(0);
    const siblingOneRow = sessionList.locator("li").filter({ hasText: siblingOneUA });
    const siblingTwoRow = sessionList.locator("li").filter({ hasText: siblingTwoUA });
    await expect(siblingOneRow).toBeVisible();
    await expect(siblingTwoRow).toBeVisible();
    await expect(siblingOneRow.getByTestId("session-revoke")).toBeVisible();
    await expect(siblingTwoRow.getByTestId("session-revoke")).toBeVisible();

    const deleteResponsePromise = page.waitForResponse((res) => {
      const url = new URL(res.url());
      return (
        res.request().method() === "DELETE" &&
        url.pathname.startsWith("/api/v1/portal/sessions/")
      );
    });
    await siblingOneRow.getByTestId("session-revoke").click();
    const deleteResponse = await deleteResponsePromise;
    expect(deleteResponse.status()).toBe(200);
    await expect(devices.getByRole("status")).toContainText("Session revoked.");
    await expect(sessionList.locator("li")).toHaveCount(2);
    await expect(siblingOneRow).toHaveCount(0);
    await expect(siblingTwoRow).toBeVisible();
    await expect(currentRow).toBeVisible();
    expect(await sessionAuthenticated(base, siblingOne.cookie)).toBe(false);
    expect(await sessionAuthenticated(base, siblingTwo.cookie)).toBe(true);
    await assertNoHorizontalOverflow(page);

    const revokeOthersPromise = page.waitForResponse((res) => {
      const url = new URL(res.url());
      return (
        res.request().method() === "POST" &&
        url.pathname === "/api/v1/portal/sessions/revoke-others"
      );
    });
    await devices.getByTestId("session-revoke-others").click();
    const revokeOthersResponse = await revokeOthersPromise;
    expect(revokeOthersResponse.status()).toBe(200);
    const revokedBody = (await revokeOthersResponse.json()) as { revoked: number };
    expect(revokedBody.revoked).toBeGreaterThanOrEqual(1);
    await expect(devices.getByRole("status")).toContainText(/Signed out \d+ other session/);
    await expect(sessionList.locator("li")).toHaveCount(1);
    await expect(currentRow).toBeVisible();
    await expect(devices.getByTestId("session-revoke")).toHaveCount(0);
    expect(await sessionAuthenticated(base, siblingTwo.cookie)).toBe(false);
    await assertNoHorizontalOverflow(page);

    expect(errors).toEqual([]);
    expect(externalRequests).toEqual([]);
  });

  test("Admin security shows real current/sibling sessions with single delete and revoke-others", async ({
    page,
    baseURL,
  }) => {
    test.setTimeout(90_000);
    const base = baseURL!;
    const siblingOneUA = `M6-Admin-Sibling-One/${uniqueToken("ua")}`;
    const siblingTwoUA = `M6-Admin-Sibling-Two/${uniqueToken("ua")}`;
    const siblingOne = await adminLogin(base, siblingOneUA);
    const siblingTwo = await adminLogin(base, siblingTwoUA);
    const errors = attachErrorCollector(page);
    const externalRequests = trackExternalRequests(page);

    await page.goto("/admin/settings/security?theme=light", { waitUntil: "networkidle" });
    await signInViaUI(page, ADMIN_EMAIL, ADMIN_PASS);
    const devices = page.getByTestId("session-devices");
    await expect(devices).toBeVisible({ timeout: 15_000 });
    const sessionList = devices.getByRole("list", { name: "Active sessions" });
    await expect(sessionList).toBeVisible({ timeout: 15_000 });

    const currentRow = page.getByTestId("session-current");
    await expect(currentRow).toBeVisible();
    await expect(currentRow).toContainText("Current session");
    await expect(currentRow.getByTestId("session-revoke")).toHaveCount(0);
    const siblingOneRow = sessionList.locator("li").filter({ hasText: siblingOneUA });
    const siblingTwoRow = sessionList.locator("li").filter({ hasText: siblingTwoUA });
    await expect(siblingOneRow).toBeVisible();
    await expect(siblingTwoRow).toBeVisible();

    const deleteResponsePromise = page.waitForResponse((res) => {
      const url = new URL(res.url());
      return (
        res.request().method() === "DELETE" &&
        url.pathname.startsWith("/api/v1/admin/auth/sessions/")
      );
    });
    await siblingOneRow.getByTestId("session-revoke").click();
    const deleteResponse = await deleteResponsePromise;
    expect(deleteResponse.status()).toBe(200);
    await expect(devices.getByRole("status")).toContainText("Session revoked.");
    await expect(siblingOneRow).toHaveCount(0);
    await expect(siblingTwoRow).toBeVisible();
    await expect(currentRow).toBeVisible();
    expect(await sessionAuthenticated(base, siblingOne.cookie)).toBe(false);
    expect(await sessionAuthenticated(base, siblingTwo.cookie)).toBe(true);
    await assertNoHorizontalOverflow(page);

    const revokeOthersPromise = page.waitForResponse((res) => {
      const url = new URL(res.url());
      return (
        res.request().method() === "POST" &&
        url.pathname === "/api/v1/admin/auth/sessions/revoke-others"
      );
    });
    await devices.getByTestId("session-revoke-others").click();
    const revokeOthersResponse = await revokeOthersPromise;
    expect(revokeOthersResponse.status()).toBe(200);
    const revokedBody = (await revokeOthersResponse.json()) as { revoked: number };
    expect(revokedBody.revoked).toBeGreaterThanOrEqual(1);
    await expect(devices.getByRole("status")).toContainText(/Signed out \d+ other session/);
    await expect(sessionList.locator("li")).toHaveCount(1);
    await expect(currentRow).toBeVisible();
    await expect(devices.getByTestId("session-revoke")).toHaveCount(0);
    expect(await sessionAuthenticated(base, siblingTwo.cookie)).toBe(false);
    await assertNoHorizontalOverflow(page);

    expect(errors).toEqual([]);
    expect(externalRequests).toEqual([]);
  });
});
