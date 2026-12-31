import { expect, test } from "@playwright/test";
import { grantClipboardAccess } from "./clipboard";
import { assertNoHorizontalOverflow, attachErrorCollector, readClipboard } from "./m6-developer-fixtures";
import { chooseSelectOption } from "./select";

const groups = [
  {
    name: { en: "Text", "zh-CN": "文本" },
    operations: [
      ["Embeddings", "向量嵌入", "POST", "/v1/embeddings"],
      ["Rerank", "重排", "POST", "/v1/rerank"],
    ],
  },
  {
    name: { en: "Image", "zh-CN": "图像" },
    operations: [
      ["Generate images", "生成图像", "POST", "/v1/images/generations"],
      ["Edit images", "编辑图像", "POST", "/v1/images/edits"],
    ],
  },
  {
    name: { en: "Audio", "zh-CN": "音频" },
    operations: [
      ["Synthesize speech", "合成语音", "POST", "/v1/audio/speech"],
      ["Transcribe audio", "音频转写", "POST", "/v1/audio/transcriptions"],
      ["Translate audio", "音频翻译", "POST", "/v1/audio/translations"],
      ["Generate audio", "生成音频", "POST", "/v1/audio/generations"],
      ["Generate music", "生成音乐", "POST", "/v1/audio/music"],
    ],
  },
  {
    name: { en: "Video", "zh-CN": "视频" },
    operations: [
      ["Create video", "创建视频", "POST", "/v1/videos"],
      ["Get video status", "查询视频状态", "GET", "/v1/videos/VIDEO_ID"],
      ["Download video", "下载视频", "GET", "/v1/videos/VIDEO_ID/content"],
      ["Dub video (prep / mix)", "视频翻配（拆轨 / 混音）", "POST", "/v1/videos/dubbing"],
      ["Sync video lips", "视频改口型（Lip-Sync）", "POST", "/v1/videos/dubbing"],
    ],
  },
] as const;

for (const { theme, locale, question, developers, menu, navigation, hint, copy, copied } of [
  {
    theme: "light", locale: "en", question: "What do you want to do?", developers: "Developers",
    menu: "Open navigation menu", navigation: "Site navigation", hint: "Text / Media", copy: "Copy", copied: "Copied",
  },
  {
    theme: "dark", locale: "zh-CN", question: "你想做什么？", developers: "开发者",
    menu: "打开导航菜单", navigation: "站点导航", hint: "文本 / 多媒体", copy: "复制", copied: "已复制",
  },
] as const) {
  test(`Quickstart grouped API examples · ${theme}`, async ({ page, context, baseURL, browserName }, info) => {
    test.setTimeout(45_000);
    const errors = attachErrorCollector(page);
    await grantClipboardAccess(context, browserName, baseURL!);
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.addInitScript((lang) => localStorage.setItem("relaymux_locale", lang), locale);
    await page.goto(`/docs/quickstart?theme=${theme}&example=music#api-examples`);
    await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
    await expect(page.locator("html")).toHaveAttribute("lang", locale);

    const examples = page.getByTestId("docs-api-examples");
    await expect(examples.getByRole("tab")).toHaveText(["cURL", "Python", "TypeScript"]);
    await expect(examples.getByRole("combobox")).toHaveCount(1);
    const selector = examples.getByRole("combobox", { name: question, exact: true });
    const operationLabel = (operation: readonly [string, string, string, string]) => operation[locale === "en" ? 0 : 1];
    const music = operationLabel(groups[2].operations[4]);
    const embedding = operationLabel(groups[0].operations[0]);
    const download = operationLabel(groups[3].operations[2]);
    const activePanel = examples.getByRole("tabpanel");
    const code = activePanel.locator("pre code");
    await expect(selector).toHaveText(music);
    await expect(examples.getByText("POST /v1/audio/music", { exact: true })).toBeVisible();
    await expect(examples.getByText(/GET \/v1\/tasks\/\{id\}/)).toBeVisible();

    await selector.press("ArrowDown");
    const listbox = page.getByRole("listbox");
    await expect(listbox.getByRole("group")).toHaveCount(4);
    await expect(listbox.getByRole("option")).toHaveCount(14);
    for (const [index, group] of groups.entries()) {
      const namedGroup = listbox.getByRole("group", { name: group.name[locale], exact: true });
      await expect(listbox.getByRole("group").nth(index)).toHaveAccessibleName(group.name[locale]);
      await expect(namedGroup.getByRole("option")).toHaveText(group.operations.map(operationLabel));
    }
    await expect(listbox.getByRole("option", { name: music, exact: true })).toBeFocused();
    await page.keyboard.press("Home");
    await expect(listbox.getByRole("option", { name: embedding, exact: true })).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(listbox).toBeHidden();
    await expect(selector).toHaveText(embedding);
    await expect(selector).toBeFocused();

    for (const group of groups) {
      for (const operation of group.operations) {
        const [, , method, path] = operation;
        await chooseSelectOption(page, selector, operationLabel(operation));
        await expect(examples.getByText(`${method} ${path.replace("VIDEO_ID", "{id}")}`, { exact: true })).toBeVisible();
        await expect(code).toContainText(`-X ${method}`);
        await expect(code).toContainText(path);
      }
    }

    await chooseSelectOption(page, selector, download);

    for (const [language, request] of [
      ["cURL", "-X GET"], ["Python", "requests.get("], ["TypeScript", 'method: "GET"'],
    ]) {
      const tab = examples.getByRole("tab", { name: language, exact: true });
      await tab.click();
      await expect(tab).toHaveAttribute("aria-selected", "true");
      await expect(selector).toHaveText(download);
      await expect(code).toContainText(request);
      await expect(code).toContainText("/v1/videos/VIDEO_ID/content");
      await activePanel.getByRole("button", { name: copy, exact: true }).click();
      await expect(activePanel.getByRole("button", { name: copied, exact: true })).toBeVisible();
      expect(await readClipboard(page)).toBe(await code.textContent());
    }
    await chooseSelectOption(page, selector, embedding);
    await expect(examples.getByRole("tab", { name: "TypeScript" })).toHaveAttribute("aria-selected", "true");
    await expect(code).toContainText('method: "POST"');
    await expect(code).toContainText("/v1/embeddings");
    await activePanel.getByRole("button", { name: copy, exact: true }).click();
    await expect(activePanel.getByRole("button", { name: copied, exact: true })).toBeVisible();
    expect(await readClipboard(page)).toBe(await code.textContent());

    const mobile = info.project.name.endsWith("-mobile");
    if (mobile) {
      await page.getByRole("button", { name: menu, exact: true }).click();
      await page.getByRole("dialog", { name: navigation }).locator("summary").filter({ hasText: developers }).click();
    } else {
      await page.getByRole("button", { name: developers, exact: true }).press("ArrowDown");
    }
    const nav = mobile ? page.getByRole("dialog", { name: navigation }) : page.getByRole("menu");
    const link = nav.locator('a[href="/docs#api-examples"]');
    await expect(link).toContainText(hint);
    await expect(nav.getByText(/Track A\/B|轨道 A\s*\/\s*(轨道 )?B/)).toHaveCount(0);
    await link.click();
    await expect(page).toHaveURL((url) => url.pathname === "/docs" && url.hash === "#api-examples" && !url.searchParams.has("example"));
    await expect(selector).toBeInViewport();
    await expect(selector).toHaveText(embedding);
    await assertNoHorizontalOverflow(page);
    expect(errors).toEqual([]);
  });
}
