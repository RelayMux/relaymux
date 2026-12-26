import { useCallback, useEffect, useRef } from "react";

export type AudioOutputFormat = "mp3" | "wav" | "pcm" | "ogg_opus";
export const AUDIO_OUTPUT_FORMATS: readonly AudioOutputFormat[] = ["mp3", "wav", "pcm", "ogg_opus"];

export type SpeechResponseFormat = "mp3" | "wav" | "opus" | "aac" | "flac" | "pcm";
export const SPEECH_RESPONSE_FORMATS: readonly SpeechResponseFormat[] = ["mp3", "wav", "opus", "aac", "flac", "pcm"];

export type MusicAudioFormat = "mp3" | "wav" | "flac";
export const MUSIC_AUDIO_FORMATS: readonly MusicAudioFormat[] = ["mp3", "wav", "flac"];

export type AudioMode = "speech" | "music" | "generations";

export interface AudioFormState {
  mode: AudioMode;
  selectedModel: string;
  speechInput: string;
  speechVoice: string;
  speechFormat: SpeechResponseFormat;
  speechSpeed: string;
  speechInstructions: string;
  musicPrompt: string;
  musicDuration: string;
  musicInstrumental: boolean;
  musicLyrics: string;
  musicFormat: MusicAudioFormat;
  genText: string;
  genRefAudioUrl: string;
  genRefVideoUrl: string;
  genFormat: AudioOutputFormat;
}

export const INITIAL_AUDIO_FORM: AudioFormState = {
  mode: "speech",
  selectedModel: "",
  speechInput: "",
  speechVoice: "alloy",
  speechFormat: "mp3",
  speechSpeed: "",
  speechInstructions: "",
  musicPrompt: "",
  musicDuration: "",
  musicInstrumental: true,
  musicLyrics: "",
  musicFormat: "mp3",
  genText: "",
  genRefAudioUrl: "",
  genRefVideoUrl: "",
  genFormat: "mp3",
};

export interface VideoFormState {
  selectedModel: string;
  prompt: string;
  seconds: string;
  size: string;
  referenceImageUrl: string;
}

export const INITIAL_VIDEO_FORM: VideoFormState = {
  selectedModel: "",
  prompt: "",
  seconds: "5",
  size: "1280x720",
  referenceImageUrl: "",
};

export interface MediaResultItem {
  id: string;
  url?: string;
  contentType: string;
  sizeBytes?: number;
  expiresAt?: string;
  expired?: boolean;
  downloadName?: string;
}

export interface ParsedApiError {
  status: number;
  code: string;
  message: string;
}

export class MediaRequestError extends Error {
  readonly status: number;
  readonly code: string;
  readonly expired: boolean;
  readonly retryable: boolean;

  constructor(params: { status: number; code: string; message: string }) {
    super(params.message);
    this.name = "MediaRequestError";
    this.status = params.status;
    this.code = params.code;
    this.expired = isExpiredMediaStatus(params.status, params.code);
    this.retryable = isRetryableStatus(params.status);
  }
}

export function generateIdempotencyKey(prefix: string): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return `${prefix}-${crypto.randomUUID()}`;
  }
  return `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
}

export function isRetryableStatus(status: number): boolean {
  return status === 0 || status === 408 || status === 429 || status >= 500;
}

export function isExpiredMediaStatus(status: number, code?: string): boolean {
  const normalized = (code ?? "").trim().toLowerCase();
  return status === 404 || status === 410 || normalized === "media_expired" || normalized === "asset_expired";
}

export function isAbortError(err: unknown): boolean {
  return (err instanceof DOMException || err instanceof Error) && err.name === "AbortError";
}

export function isValidHttpUrl(raw: string): boolean {
  const trimmed = raw.trim();
  if (!trimmed) return false;
  try {
    const parsed = new URL(trimmed);
    return parsed.protocol === "http:" || parsed.protocol === "https:";
  } catch {
    return false;
  }
}

export async function parseWhiteLabelError(res: Response): Promise<ParsedApiError> {
  const status = res.status;
  let raw = "";
  try {
    raw = await res.text();
  } catch {
    raw = "";
  }
  let code = "";
  let message = "";
  if (raw) {
    try {
      const parsed = JSON.parse(raw) as {
        error?: string | { code?: string; message?: string };
        error_code?: string;
        error_message?: string;
        message?: string;
      };
      if (typeof parsed.error === "string") {
        message = parsed.error;
      } else if (parsed.error && typeof parsed.error === "object") {
        code = typeof parsed.error.code === "string" ? parsed.error.code : "";
        message = typeof parsed.error.message === "string" ? parsed.error.message : "";
      }
      if (!code && typeof parsed.error_code === "string") code = parsed.error_code;
      if (!message && typeof parsed.error_message === "string") message = parsed.error_message;
      if (!message && typeof parsed.message === "string") message = parsed.message;
    } catch {
      const trimmed = raw.trim();
      if (trimmed.length > 0 && trimmed.length <= 240 && !trimmed.startsWith("<")) {
        message = trimmed;
      }
    }
  }
  return {
    status,
    code: code.trim(),
    message: message.trim() || `HTTP ${status}`,
  };
}

export function useBlobUrls() {
  const urlsRef = useRef<Set<string>>(new Set());

  const revokeAll = useCallback(() => {
    for (const url of urlsRef.current) {
      URL.revokeObjectURL(url);
    }
    urlsRef.current.clear();
  }, []);

  const createBlobUrl = useCallback((blob: Blob): string => {
    const url = URL.createObjectURL(blob);
    urlsRef.current.add(url);
    return url;
  }, []);

  const revokeUrl = useCallback((url: string | undefined) => {
    if (!url || !urlsRef.current.has(url)) return;
    URL.revokeObjectURL(url);
    urlsRef.current.delete(url);
  }, []);

  useEffect(() => revokeAll, [revokeAll]);

  return { createBlobUrl, revokeUrl, revokeAll };
}

export function extensionFromMime(contentType: string, fallback = "bin"): string {
  const mime = contentType.split(";")[0].trim().toLowerCase();
  switch (mime) {
    case "audio/mpeg":
    case "audio/mp3":
      return "mp3";
    case "audio/wav":
    case "audio/x-wav":
      return "wav";
    case "audio/ogg":
    case "audio/opus":
      return "ogg";
    case "audio/flac":
      return "flac";
    case "audio/aac":
      return "aac";
    case "audio/pcm":
      return "pcm";
    case "video/mp4":
      return "mp4";
    case "video/webm":
      return "webm";
    case "video/quicktime":
      return "mov";
    case "image/png":
      return "png";
    case "image/jpeg":
      return "jpg";
    case "image/webp":
      return "webp";
    default:
      return fallback;
  }
}

function formatExpiry(raw: unknown): string | undefined {
  if (typeof raw === "number" && Number.isFinite(raw) && raw > 0) {
    const ms = raw < 10_000_000_000 ? raw * 1000 : raw;
    return new Date(ms).toISOString();
  }
  if (typeof raw === "string" && raw.trim()) {
    return raw.trim();
  }
  return undefined;
}

export function extractTaskMediaItems(
  payload: Record<string, unknown>,
  fallbackMime = "audio/mpeg",
  fallbackNamePrefix = "audio",
): { items: MediaResultItem[]; mediaExpired: boolean } {
  const mediaExpired = payload.media_expired === true;
  const items: MediaResultItem[] = [];
  const seen = new Set<string>();

  const pushItem = (raw: Record<string, unknown>, idx: number, defaultMime: string) => {
    const url = typeof raw.url === "string" && raw.url.trim() ? raw.url.trim() : undefined;
    const id = String(raw.asset_id ?? raw.id ?? `${fallbackNamePrefix}-${idx + 1}`);
    const key = url || `${id}-${idx}`;
    if (seen.has(key)) return;
    seen.add(key);
    const contentType =
      typeof raw.content_type === "string" && raw.content_type.trim()
        ? raw.content_type.trim()
        : typeof raw.mime_type === "string" && raw.mime_type.trim()
          ? raw.mime_type.trim()
          : defaultMime;
    const sizeBytes =
      typeof raw.size_bytes === "number" && Number.isFinite(raw.size_bytes) && raw.size_bytes >= 0
        ? raw.size_bytes
        : undefined;
    const ext = extensionFromMime(contentType, fallbackNamePrefix === "video" ? "mp4" : "mp3");
    items.push({
      id,
      url,
      contentType,
      sizeBytes,
      expiresAt: formatExpiry(raw.expires_at ?? payload.url_expires_at),
      expired: !url && mediaExpired,
      downloadName: `${fallbackNamePrefix}-${idx + 1}.${ext}`,
    });
  };

  if (Array.isArray(payload.outputs)) {
    payload.outputs.forEach((entry, idx) => {
      if (entry && typeof entry === "object") {
        pushItem(entry as Record<string, unknown>, idx, fallbackMime);
      }
    });
  }

  if (items.length === 0 && typeof payload.url === "string" && payload.url.trim()) {
    const mime =
      typeof payload.mime_type === "string" && payload.mime_type.trim()
        ? payload.mime_type.trim()
        : fallbackMime;
    pushItem(
      {
        id: `${fallbackNamePrefix}-1`,
        url: payload.url,
        content_type: mime,
        expires_at: payload.url_expires_at,
      },
      0,
      mime,
    );
  }

  const result = payload.result && typeof payload.result === "object"
    ? (payload.result as Record<string, unknown>)
    : undefined;
  const content = result?.content && typeof result.content === "object"
    ? (result.content as Record<string, unknown>)
    : undefined;

  if (items.length === 0 && content) {
    if (Array.isArray(content.audios)) {
      content.audios.forEach((entry, idx) => {
        if (entry && typeof entry === "object") {
          pushItem(entry as Record<string, unknown>, idx, fallbackMime);
        }
      });
    }
    if (Array.isArray(content.videos)) {
      content.videos.forEach((entry, idx) => {
        if (entry && typeof entry === "object") {
          pushItem(entry as Record<string, unknown>, items.length + idx, "video/mp4");
        }
      });
    }
    if (typeof content.video_url === "string" && content.video_url.trim()) {
      pushItem({ id: "video-output", url: content.video_url, content_type: "video/mp4" }, items.length, "video/mp4");
    }
  }

  return { items, mediaExpired: mediaExpired || (payload.status === "completed" && items.length === 0 && Boolean(result)) };
}

/**
 * Fetches authenticated video bytes into memory using only the Authorization header.
 * Never places the API key in the URL, query string, or DOM attributes.
 */
export async function fetchAuthenticatedVideoBlob(
  videoId: string,
  apiKey: string,
  signal?: AbortSignal,
): Promise<{ blob: Blob; contentType: string; sizeBytes: number }> {
  const path = `/v1/videos/${encodeURIComponent(videoId)}/content`;
  let res: Response;
  try {
    res = await fetch(path, {
      method: "GET",
      credentials: "omit",
      signal,
      headers: {
        Authorization: `Bearer ${apiKey.trim()}`,
      },
    });
  } catch (err) {
    if (isAbortError(err)) throw err;
    throw new MediaRequestError({
      status: 0,
      code: "network_error",
      message: err instanceof Error ? err.message : "Network error",
    });
  }
  if (!res.ok) {
    const parsed = await parseWhiteLabelError(res);
    throw new MediaRequestError(parsed);
  }
  const blob = await res.blob();
  const contentType = res.headers.get("content-type")?.split(";")[0].trim() || blob.type || "video/mp4";
  return { blob, contentType, sizeBytes: blob.size };
}

export interface AudioContentItem {
  type: "text" | "audio_url" | "video_url";
  text?: string;
  audio_url?: { url: string };
  video_url?: { url: string };
}

export function buildAudioGenerationContent(params: {
  text: string;
  referenceAudioUrl: string;
  referenceVideoUrl: string;
}): AudioContentItem[] {
  const content: AudioContentItem[] = [];
  const text = params.text.trim();
  const audioUrl = params.referenceAudioUrl.trim();
  const videoUrl = params.referenceVideoUrl.trim();
  if (text) {
    content.push({ type: "text", text });
  }
  if (audioUrl) {
    content.push({ type: "audio_url", audio_url: { url: audioUrl } });
  }
  if (videoUrl) {
    content.push({ type: "video_url", video_url: { url: videoUrl } });
  }
  return content;
}

function waitWithAbort(ms: number, signal: AbortSignal): Promise<boolean> {
  if (signal.aborted) return Promise.resolve(false);
  return new Promise((resolve) => {
    const timer = window.setTimeout(() => {
      signal.removeEventListener("abort", onAbort);
      resolve(true);
    }, ms);
    const onAbort = () => {
      window.clearTimeout(timer);
      resolve(false);
    };
    signal.addEventListener("abort", onAbort, { once: true });
  });
}

export type PollOutcome<T> =
  | { kind: "done"; data: T }
  | { kind: "aborted" }
  | { kind: "paused"; error: ParsedApiError };

export async function pollAsyncTask<T extends Record<string, unknown>>(opts: {
  url: string;
  apiKey: string;
  signal: AbortSignal;
  isTerminal: (data: T) => boolean;
  onUpdate: (data: T) => void;
  initialDelayMs?: number;
  maxDelayMs?: number;
  maxAttempts?: number;
}): Promise<PollOutcome<T>> {
  const initialDelay = opts.initialDelayMs ?? 1200;
  const maxDelay = opts.maxDelayMs ?? 5000;
  const maxAttempts = opts.maxAttempts ?? 120;
  let delayMs = initialDelay;

  for (let attempt = 0; attempt < maxAttempts; attempt += 1) {
    if (opts.signal.aborted) return { kind: "aborted" };
    let res: Response;
    try {
      res = await fetch(opts.url, {
        method: "GET",
        credentials: "omit",
        signal: opts.signal,
        headers: {
          Authorization: `Bearer ${opts.apiKey.trim()}`,
        },
      });
    } catch (err) {
      if (isAbortError(err) || opts.signal.aborted) return { kind: "aborted" };
      return {
        kind: "paused",
        error: {
          status: 0,
          code: "network_error",
          message: err instanceof Error ? err.message : "Network error",
        },
      };
    }

    if (!res.ok) {
      const parsed = await parseWhiteLabelError(res);
      return { kind: "paused", error: parsed };
    }

    let data: T;
    try {
      data = (await res.json()) as T;
    } catch {
      return {
        kind: "paused",
        error: { status: res.status, code: "invalid_response", message: "Invalid JSON response" },
      };
    }

    opts.onUpdate(data);
    if (opts.isTerminal(data)) {
      return { kind: "done", data };
    }

    const ok = await waitWithAbort(delayMs, opts.signal);
    if (!ok) return { kind: "aborted" };
    delayMs = Math.min(maxDelay, Math.round(delayMs * 1.3));
  }

  return {
    kind: "paused",
    error: { status: 408, code: "poll_timeout", message: "Polling timed out before task completion" },
  };
}
