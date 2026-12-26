import { expect, test, type Page } from "@playwright/test";
import { chooseSelectOption } from "./select";
import {
  assertNoHorizontalOverflow,
  attachErrorCollector,
  getAdminSession,
  headerValue,
  seedUniqueUser,
  signInViaUI,
  trackExternalRequests,
  uniqueToken,
} from "./m6-developer-fixtures";

// Minimal valid WAV header (44 bytes + 16 samples silence) so <audio> recognizes the blob cleanly.
function tinyWavBuffer(): Buffer {
  const numSamples = 160;
  const dataSize = numSamples * 2;
  const buf = Buffer.alloc(44 + dataSize);
  buf.write("RIFF", 0);
  buf.writeUInt32LE(36 + dataSize, 4);
  buf.write("WAVE", 8);
  buf.write("fmt ", 12);
  buf.writeUInt32LE(16, 16);
  buf.writeUInt16LE(1, 20);
  buf.writeUInt16LE(1, 22);
  buf.writeUInt32LE(8000, 24);
  buf.writeUInt32LE(16000, 28);
  buf.writeUInt16LE(2, 32);
  buf.writeUInt16LE(16, 34);
  buf.write("data", 36);
  buf.writeUInt32LE(dataSize, 40);
  return buf;
}

async function makePlayableWebmBytes(page: Page): Promise<Buffer> {
  const b64 = await page.evaluate(async () => {
    const canvas = document.createElement("canvas");
    canvas.width = 64;
    canvas.height = 64;
    const ctx = canvas.getContext("2d");
    const colors = ["#2563eb", "#0ea5e9", "#10b981", "#f59e0b", "#ef4444"];
    const drawFrame = (frameIndex: number) => {
      if (!ctx) return;
      ctx.fillStyle = colors[frameIndex % colors.length];
      ctx.fillRect(0, 0, 64, 64);
      ctx.fillStyle = "#ffffff";
      ctx.fillRect((frameIndex * 6) % 48, 20, 16, 24);
    };

    drawFrame(0);
    const stream = canvas.captureStream(30);
    const videoTrack = stream.getVideoTracks()[0] as (MediaStreamTrack & { requestFrame?: () => void }) | undefined;
    const mime = MediaRecorder.isTypeSupported("video/webm;codecs=vp8")
      ? "video/webm;codecs=vp8"
      : "video/webm";
    const recorder = new MediaRecorder(stream, { mimeType: mime });
    const chunks: Blob[] = [];
    let recordedBytes = 0;
    recorder.ondataavailable = (ev) => {
      if (ev.data.size > 0) {
        chunks.push(ev.data);
        recordedBytes += ev.data.size;
      }
    };
    const done = new Promise<Blob>((resolve) => {
      recorder.onstop = () => resolve(new Blob(chunks, { type: "video/webm" }));
    });

    recorder.start(50);
    const startedAt = performance.now();
    let frameIndex = 1;
    const timer = window.setInterval(() => {
      drawFrame(frameIndex++);
      videoTrack?.requestFrame?.();
    }, 30);

    try {
      while (performance.now() - startedAt < 250 || chunks.length === 0 || (frameIndex < 9 && recordedBytes <= 512)) {
        if (performance.now() - startedAt > 2000) break;
        await new Promise((r) => setTimeout(r, 30));
      }
      // Draw one final distinct frame before flushing the recorder.
      drawFrame(frameIndex);
      videoTrack?.requestFrame?.();
      await new Promise((r) => setTimeout(r, 40));
    } finally {
      window.clearInterval(timer);
      if (recorder.state !== "inactive") {
        recorder.stop();
      }
    }

    const blob = await done;
    stream.getTracks().forEach((t) => t.stop());
    const bytes = new Uint8Array(await blob.arrayBuffer());
    let bin = "";
    for (const byte of bytes) bin += String.fromCharCode(byte);
    return btoa(bin);
  });
  const buf = Buffer.from(b64, "base64");
  if (buf.length <= 512) {
    throw new Error(`makePlayableWebmBytes produced too-small WebM (${buf.length} bytes)`);
  }
  return buf;
}

const MEDIA_MODELS = [
  {
    id: "iter5-tts-audio",
    display_name: "Iter5 Audio Model",
    modality: "audio",
    access_mode: "public",
    billing_mode: "per_call",
    input_micro_per_1m: 0,
    output_micro_per_1m: 0,
    cache_read_micro_per_1m: 0,
    cache_write_micro_per_1m: 0,
    fixed_micro: 100_000,
    retail_spec_json: "",
  },
  {
    id: "iter5-video-gen",
    display_name: "Iter5 Video Model",
    modality: "video",
    access_mode: "public",
    billing_mode: "per_call",
    input_micro_per_1m: 0,
    output_micro_per_1m: 0,
    cache_read_micro_per_1m: 0,
    cache_write_micro_per_1m: 0,
    fixed_micro: 1_500_000,
    retail_spec_json: "",
  },
];

async function expectKeyNotStored(page: Page, key: string) {
  const state = await page.evaluate(() => ({
    local: JSON.stringify(window.localStorage),
    session: JSON.stringify(window.sessionStorage),
    cookie: document.cookie,
  }));
  expect(state.local).not.toContain(key);
  expect(state.session).not.toContain(key);
  expect(state.cookie).not.toContain(key);
}

async function expectNoKeyInUrlOrDom(page: Page, key: string) {
  const html = await page.evaluate(() => ({
    url: window.location.href,
    videos: Array.from(document.querySelectorAll("video")).map((el) => el.getAttribute("src") ?? ""),
    audios: Array.from(document.querySelectorAll("audio")).map((el) => el.getAttribute("src") ?? ""),
    links: Array.from(document.querySelectorAll("a")).map((el) => el.getAttribute("href") ?? ""),
    bodyText: document.body.innerText,
  }));
  expect(html.url).not.toContain(key);
  for (const src of [...html.videos, ...html.audios, ...html.links]) {
    expect(src).not.toContain(key);
  }
  expect(html.bodyText).not.toContain(key);
}

async function installMediaModelsRoute(page: Page) {
  await page.route(
    (url) => url.pathname === "/api/v1/public/models",
    async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ base_currency: "CNY", data: MEDIA_MODELS }),
      });
    },
  );
}

for (const theme of ["light", "dark"] as const) {
  test(`Playground audio (speech, music, async generations) & video with resume polling and zero key leakage · ${theme}`, async ({
    page,
    baseURL,
  }, info) => {
    if (info.project.name.includes("mobile") && theme === "dark") {
      test.skip();
    }
    test.setTimeout(120_000);
    const base = baseURL!;
    const admin = await getAdminSession(base);
    const user = await seedUniqueUser(base, admin, `iter5-pg-${theme}`);
    const memoryKey = `sk-rm-${uniqueToken("iter5")}-memonly`;
    const errors = attachErrorCollector(page);
    const externalRequests = trackExternalRequests(page);
    const requestUrls: string[] = [];

    page.on("request", (req) => {
      requestUrls.push(req.url());
    });

    await installMediaModelsRoute(page);

    // Track calls for all media endpoints.
    const speechBodies: Array<Record<string, unknown>> = [];
    const musicPosts: Array<Record<string, unknown>> = [];
    let musicPollCount = 0;
    const genPosts: Array<Record<string, unknown>> = [];
    let genPollCount = 0;
    let genCancelCount = 0;
    const videoPosts: Array<Record<string, unknown>> = [];
    let videoPollCount = 0;
    let videoContentCount = 0;
    let videoContentAuth = "";

    let speechMode: "binary" | "json" = "binary";
    let videoFailMode: "none" | "expired" = "none";
    let playableVideoBytes: Buffer = Buffer.alloc(0);

    await page.route(
      (url) => url.pathname === "/v1/audio/speech",
      async (route) => {
        expect(headerValue(await route.request().allHeaders(), "authorization")).toBe(`Bearer ${memoryKey}`);
        speechBodies.push(route.request().postDataJSON() as Record<string, unknown>);
        if (speechMode === "json") {
          await route.fulfill({
            status: 200,
            contentType: "application/json",
            body: JSON.stringify({
              url: "/v1/media/asset-speech-json?exp=9999999999&sig=ok",
              mime_type: "audio/wav",
              url_expires_at: Math.floor(Date.now() / 1000) + 3600,
            }),
          });
          return;
        }
        await route.fulfill({
          status: 200,
          headers: { "content-type": "audio/wav" },
          body: tinyWavBuffer(),
        });
      },
    );

    await page.route(
      (url) => url.pathname === "/v1/media/asset-speech-json",
      async (route) => {
        await route.fulfill({
          status: 200,
          headers: { "content-type": "audio/wav" },
          body: tinyWavBuffer(),
        });
      },
    );

    await page.route(
      (url) => url.pathname === "/v1/audio/music",
      async (route) => {
        expect(headerValue(await route.request().allHeaders(), "authorization")).toBe(`Bearer ${memoryKey}`);
        musicPosts.push(route.request().postDataJSON() as Record<string, unknown>);
        await new Promise((r) => setTimeout(r, 120));
        await route.fulfill({
          status: 202,
          contentType: "application/json",
          body: JSON.stringify({ id: "music-task-01", object: "audio.music", status: "queued" }),
        });
      },
    );

    await page.route(
      (url) => url.pathname === "/v1/audio/music/music-task-01",
      async (route) => {
        expect(headerValue(await route.request().allHeaders(), "authorization")).toBe(`Bearer ${memoryKey}`);
        if (route.request().method() === "DELETE") {
          await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ deleted: true, status: "cancelled" }) });
          return;
        }
        musicPollCount += 1;
        if (musicPollCount === 1) {
          await route.fulfill({
            status: 200,
            contentType: "application/json",
            body: JSON.stringify({ id: "music-task-01", status: "in_progress" }),
          });
          return;
        }
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            id: "music-task-01",
            status: "completed",
            mime_type: "audio/wav",
            outputs: [
              {
                asset_id: "asset-music-01",
                url: "/v1/media/asset-speech-json?exp=9999999999&sig=ok",
                content_type: "audio/wav",
                size_bytes: 2048,
                expires_at: Math.floor(Date.now() / 1000) + 3600,
              },
            ],
          }),
        });
      },
    );

    await page.route(
      (url) => url.pathname === "/v1/audio/generations",
      async (route) => {
        expect(headerValue(await route.request().allHeaders(), "authorization")).toBe(`Bearer ${memoryKey}`);
        const body = route.request().postDataJSON() as Record<string, unknown>;
        genPosts.push(body);
        if (Array.isArray(body.content) && body.content.some((it) => typeof it === "object" && it !== null && "text" in it && String((it as { text?: string }).text).includes("TRIGGER_400"))) {
          await route.fulfill({
            status: 400,
            contentType: "application/json",
            body: JSON.stringify({
              error: { code: "invalid_audio_request", message: "output_format must be one of mp3, wav, pcm, or ogg_opus." },
            }),
          });
          return;
        }
        await route.fulfill({
          status: 202,
          contentType: "application/json",
          body: JSON.stringify({ id: "audio-gen-42", status: "queued", modality: "audio" }),
        });
      },
    );

    await page.route(
      (url) => url.pathname === "/v1/tasks/audio-gen-42",
      async (route) => {
        expect(headerValue(await route.request().allHeaders(), "authorization")).toBe(`Bearer ${memoryKey}`);
        genPollCount += 1;
        // First poll simulates a transient network drop / 502 error.
        if (genPollCount === 1) {
          await route.fulfill({
            status: 502,
            contentType: "application/json",
            body: JSON.stringify({ error: { code: "temporary_unavailable", message: "Temporary gateway error" } }),
          });
          return;
        }
        if (genPollCount === 2) {
          await route.fulfill({
            status: 200,
            contentType: "application/json",
            body: JSON.stringify({ id: "audio-gen-42", status: "completed", media_expired: true, outputs: [] }),
          });
          return;
        }
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ id: "audio-gen-42", status: "failed", error_code: "audio_failed", error_message: "Audio synthesis failed." }),
        });
      },
    );

    await page.route(
      (url) => url.pathname === "/v1/tasks/audio-gen-42/cancel",
      async (route) => {
        genCancelCount += 1;
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ id: "audio-gen-42", status: "cancelled" }) });
      },
    );

    await page.route(
      (url) => url.pathname === "/v1/videos",
      async (route) => {
        expect(headerValue(await route.request().allHeaders(), "authorization")).toBe(`Bearer ${memoryKey}`);
        videoPosts.push(route.request().postDataJSON() as Record<string, unknown>);
        await new Promise((r) => setTimeout(r, 80));
        await route.fulfill({
          status: 202,
          contentType: "application/json",
          body: JSON.stringify({ id: "vid-iter5-99", object: "video", status: "queued", progress: 10 }),
        });
      },
    );

    await page.route(
      (url) => url.pathname === "/v1/videos/vid-iter5-99",
      async (route) => {
        expect(headerValue(await route.request().allHeaders(), "authorization")).toBe(`Bearer ${memoryKey}`);
        videoPollCount += 1;
        if (videoPollCount === 1) {
          await route.abort("failed");
          return;
        }
        if (videoPollCount === 2) {
          await route.fulfill({
            status: 200,
            contentType: "application/json",
            body: JSON.stringify({ id: "vid-iter5-99", status: "in_progress", progress: 55 }),
          });
          return;
        }
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ id: "vid-iter5-99", status: "completed", progress: 100 }),
        });
      },
    );

    await page.route(
      (url) => url.pathname === "/v1/videos/vid-iter5-99/content",
      async (route) => {
        const headers = await route.request().allHeaders();
        videoContentAuth = headerValue(headers, "authorization");
        videoContentCount += 1;
        if (videoFailMode === "expired") {
          await route.fulfill({
            status: 410,
            contentType: "application/json",
            body: JSON.stringify({ error: { code: "media_expired", message: "Video expired" } }),
          });
          return;
        }
        await route.fulfill({
          status: 200,
          headers: { "content-type": "video/webm" },
          body: playableVideoBytes,
        });
      },
    );

    await page.goto(`/portal/playground?theme=${theme}`, { waitUntil: "networkidle" });
    await signInViaUI(page, user.email, user.password);
    await expect(page.getByTestId("portal-playground")).toBeVisible({ timeout: 15_000 });
    playableVideoBytes = await makePlayableWebmBytes(page);
    await page.getByTestId("playground-api-key").fill(memoryKey);
    await expectKeyNotStored(page, memoryKey);

    // 1. Audio tab — Speech (binary blob + JSON hosted URL)
    await page.getByTestId("playground-tab-audio").click();
    await expect(page.getByTestId("playground-audio-form-speech")).toBeVisible();
    await assertNoHorizontalOverflow(page);
    await page.getByTestId("playground-speech-input").fill("Hello from speech test");
    await page.getByTestId("playground-speech-speed").fill("1.2");
    await page.getByTestId("playground-audio-submit").click();
    await expect(page.getByTestId("playground-audio-result-0").locator("audio")).toBeVisible();
    const audioSrc = await page.getByTestId("playground-audio-result-0").locator("audio").getAttribute("src");
    expect(audioSrc).toMatch(/^blob:/);
    expect(speechBodies[0]).toMatchObject({
      model: "iter5-tts-audio",
      input: "Hello from speech test",
      voice: "alloy",
      response_format: "mp3",
      speed: 1.2,
    });
    speechMode = "json";
    await page.getByTestId("playground-audio-submit").click();
    await expect(page.getByTestId("playground-audio-result-0").locator("audio")).toHaveAttribute(
      "src",
      /\/v1\/media\/asset-speech-json/,
    );

    // 2. Audio tab — Music generation + double-submit guard
    await chooseSelectOption(page, page.getByTestId("playground-audio-mode"), /Music generation/);
    await expect(page.getByTestId("playground-audio-form-music")).toBeVisible();
    await page.getByTestId("playground-music-prompt").fill("Ambient synthwave loop");
    await page.getByTestId("playground-music-duration").fill("15");
    await page.getByTestId("playground-audio-submit").click();
    await expect(page.getByTestId("playground-audio-submit")).toBeDisabled();
    await expect(page.getByTestId("playground-audio-result-0").locator("audio")).toBeVisible({ timeout: 10_000 });
    expect(musicPosts).toHaveLength(1);
    expect(musicPosts[0]).toMatchObject({
      model: "iter5-tts-audio",
      prompt: "Ambient synthwave loop",
      duration_seconds: 15,
      is_instrumental: true,
      audio_format: "mp3",
    });

    // 3. Audio tab — Async audio generations (#29 contract + 400 error + transient drop resume + media_expired)
    await chooseSelectOption(page, page.getByTestId("playground-audio-mode"), /Async audio generation/);
    await expect(page.getByTestId("playground-audio-form-generations")).toBeVisible();
    await page.getByTestId("playground-audiogen-text").fill("TRIGGER_400 check");
    await page.getByTestId("playground-audio-submit").click();
    await expect(page.getByTestId("playground-audio-error")).toContainText("invalid_audio_request");

    await page.getByTestId("playground-audiogen-text").fill("Soft rain on a window");
    await page.getByTestId("playground-audiogen-ref-audio").fill("https://example.com/ref.wav");
    await page.getByTestId("playground-audio-submit").click();
    await expect(page.getByTestId("playground-audio-task-id")).toHaveText("audio-gen-42");
    await expect(page.getByTestId("playground-audio-paused-alert")).toBeVisible({ timeout: 10_000 });
    expect(genPosts).toHaveLength(2);
    expect(genPosts[1]).toEqual({
      model: "iter5-tts-audio",
      content: [
        { type: "text", text: "Soft rain on a window" },
        { type: "audio_url", audio_url: { url: "https://example.com/ref.wav" } },
      ],
      output_format: "mp3",
    });

    // Resume polling keeps exact same task ID and does NOT re-send POST.
    await page.getByTestId("playground-audio-resume").click();
    await expect(page.getByTestId("playground-audio-expired")).toBeVisible({ timeout: 10_000 });
    expect(genPosts).toHaveLength(2);
    expect(genPollCount).toBe(2);
    expect(genCancelCount).toBe(0);
    await assertNoHorizontalOverflow(page);

    // 4. Video tab — create, network abort resume polling without duplicate POST, authenticated blob fetch with zero key in URL
    await page.getByTestId("playground-tab-video").click();
    await expect(page.getByTestId("playground-video-panel")).toBeVisible();
    await page.getByTestId("playground-video-prompt").fill("Slow orbit around a miniature studio");
    await page.getByTestId("playground-video-ref-image").fill("https://example.com/frame.png");
    await page.getByTestId("playground-video-submit").click();
    await expect(page.getByTestId("playground-video-submit")).toBeDisabled();
    await expect(page.getByTestId("playground-video-id")).toHaveText("vid-iter5-99", { timeout: 10_000 });
    await expect(page.getByTestId("playground-video-paused-alert")).toBeVisible({ timeout: 10_000 });
    expect(videoPosts).toHaveLength(1);
    expect(videoPosts[0]).toEqual({
      model: "iter5-video-gen",
      prompt: "Slow orbit around a miniature studio",
      seconds: "5",
      size: "1280x720",
      input_reference: "https://example.com/frame.png",
    });

    await page.getByTestId("playground-video-resume").click();
    await expect(page.getByTestId("playground-video-player").locator("video")).toBeVisible({ timeout: 15_000 });
    expect(videoPosts).toHaveLength(1);
    expect(videoContentCount).toBe(1);
    expect(videoContentAuth).toBe(`Bearer ${memoryKey}`);
    const videoSrc = await page.getByTestId("playground-video-player").locator("video").getAttribute("src");
    expect(videoSrc).toMatch(/^blob:/);
    const videoDownloadHref = await page
      .getByTestId("playground-video-player")
      .getByTestId("media-download-button")
      .getAttribute("href");
    expect(videoDownloadHref).toMatch(/^blob:/);
    await expectNoKeyInUrlOrDom(page, memoryKey);
    await expectKeyNotStored(page, memoryKey);
    for (const url of requestUrls) {
      expect(url).not.toContain(memoryKey);
    }

    // Also verify expired content (410) shows explicit expired notice.
    videoFailMode = "expired";
    videoPollCount = 2;
    await page.getByTestId("playground-video-submit").click();
    await expect(page.getByTestId("playground-video-expired")).toBeVisible({ timeout: 10_000 });
    await assertNoHorizontalOverflow(page);

    // Filter only browser resource-level console logs triggered by our intentional fault-injection mocks.
    const unexpectedErrors = errors.filter(
      (msg) =>
        !/Failed to load resource: (the server responded with a status of (400|410|502)|net::ERR_FAILED)/.test(msg),
    );
    expect(unexpectedErrors).toEqual([]);
    expect(externalRequests).toEqual([]);
  });
}
