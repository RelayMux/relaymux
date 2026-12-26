import { Film, RefreshCw, Square, Trash2, XCircle } from "lucide-react";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { Alert, Badge, Button, Progress } from "@/components/ui";
import { useI18n } from "@/i18n";
import { usePlaygroundText } from "@/i18n/playground";
import { PortalMediaResultPlayer } from "./PortalMediaResultPlayer";
import { PortalPlaygroundVideoForm } from "./PortalPlaygroundVideoForm";
import {
  INITIAL_VIDEO_FORM,
  MediaRequestError,
  extensionFromMime,
  fetchAuthenticatedVideoBlob,
  generateIdempotencyKey,
  isAbortError,
  isValidHttpUrl,
  parseWhiteLabelError,
  pollAsyncTask,
  useBlobUrls,
  type MediaResultItem,
  type VideoFormState,
} from "./playground-media";
import type { PortalPublicModel } from "./types";

type VideoPhase = "idle" | "submitting" | "polling" | "loading_media" | "paused" | "completed" | "failed" | "cancelled";

function statusTone(phase: VideoPhase, rawStatus: string): "healthy" | "danger" | "warning" | "neutral" | "accent" {
  if (phase === "completed") return "healthy";
  if (phase === "failed") return "danger";
  if (phase === "cancelled") return "neutral";
  if (phase === "paused" || rawStatus === "queued") return "warning";
  return "accent";
}

export function PortalPlaygroundVideo({
  apiKey,
  models,
}: {
  apiKey: string;
  models: PortalPublicModel[];
}) {
  const { t } = useI18n();
  const tx = usePlaygroundText();
  const { createBlobUrl, revokeAll } = useBlobUrls();

  const [form, setForm] = useState<VideoFormState>(INITIAL_VIDEO_FORM);
  const [phase, setPhase] = useState<VideoPhase>("idle");
  const [videoId, setVideoId] = useState("");
  const [rawStatus, setRawStatus] = useState("");
  const [progress, setProgress] = useState<number | null>(null);
  const [errorCode, setErrorCode] = useState("");
  const [errorMsg, setErrorMsg] = useState("");
  const [pausedReason, setPausedReason] = useState<"network" | "stopped" | null>(null);
  const [cancelling, setCancelling] = useState(false);
  const [mediaExpired, setMediaExpired] = useState(false);
  const [contentLoadFailed, setContentLoadFailed] = useState(false);
  const [resultItem, setResultItem] = useState<MediaResultItem | null>(null);

  const abortRef = useRef<AbortController | null>(null);
  const inFlightRef = useRef(false);

  const effectiveModel =
    form.selectedModel && models.some((item) => item.id === form.selectedModel)
      ? form.selectedModel
      : models[0]?.id ?? "";

  useEffect(() => {
    return () => {
      abortRef.current?.abort();
    };
  }, []);

  const isBusy = phase === "submitting" || phase === "polling" || phase === "loading_media";
  const isCancellable = Boolean(videoId) && (phase === "polling" || phase === "paused") && rawStatus !== "completed";

  function updateField<K extends keyof VideoFormState>(key: K, value: VideoFormState[K]) {
    setForm((prev) => ({ ...prev, [key]: value }));
  }

  function resetOutcome() {
    revokeAll();
    setPhase("idle");
    setVideoId("");
    setRawStatus("");
    setProgress(null);
    setErrorCode("");
    setErrorMsg("");
    setPausedReason(null);
    setMediaExpired(false);
    setContentLoadFailed(false);
    setResultItem(null);
  }

  async function loadVideoContent(targetId: string, trimmedKey: string, existingController?: AbortController) {
    const controller = existingController ?? new AbortController();
    abortRef.current = controller;
    inFlightRef.current = true;
    setPhase("loading_media");
    setContentLoadFailed(false);
    setMediaExpired(false);
    setErrorCode("");
    setErrorMsg("");

    try {
      const { blob, contentType, sizeBytes } = await fetchAuthenticatedVideoBlob(
        targetId,
        trimmedKey,
        controller.signal,
      );
      revokeAll();
      const objectUrl = createBlobUrl(blob);
      const ext = extensionFromMime(contentType, "mp4");
      setResultItem({
        id: targetId,
        url: objectUrl,
        contentType,
        sizeBytes,
        downloadName: `video-${targetId}.${ext}`,
      });
      setPhase("completed");
      setRawStatus("completed");
      setProgress(100);
      setPausedReason(null);
    } catch (err) {
      if (isAbortError(err)) {
        setPhase("paused");
        setPausedReason("stopped");
        return;
      }
      if (err instanceof MediaRequestError) {
        if (err.expired) {
          setMediaExpired(true);
          setPhase("completed");
          setRawStatus("completed");
          return;
        }
        setErrorCode(err.code);
        setErrorMsg(`${tx("playground.contentLoadFailed")} (${err.message})`);
      } else {
        setErrorMsg(tx("playground.contentLoadFailed"));
      }
      setContentLoadFailed(true);
      setPhase("paused");
      setPausedReason("network");
    } finally {
      if (abortRef.current === controller) abortRef.current = null;
      inFlightRef.current = false;
    }
  }

  async function runPolling(targetId: string, trimmedKey: string) {
    const controller = new AbortController();
    abortRef.current = controller;
    inFlightRef.current = true;
    setPhase("polling");
    setErrorCode("");
    setErrorMsg("");
    setPausedReason(null);
    setContentLoadFailed(false);

    try {
      const outcome = await pollAsyncTask<Record<string, unknown>>({
        url: `/v1/videos/${encodeURIComponent(targetId)}`,
        apiKey: trimmedKey,
        signal: controller.signal,
        onUpdate: (data) => {
          const st = String(data.status ?? "");
          if (st) setRawStatus(st);
          if (typeof data.progress === "number" && Number.isFinite(data.progress)) {
            setProgress(Math.max(0, Math.min(100, Math.round(data.progress))));
          }
        },
        isTerminal: (data) => {
          const st = String(data.status ?? "");
          return st === "completed" || st === "failed" || st === "cancelled";
        },
      });

      if (outcome.kind === "aborted") {
        setPhase("paused");
        setPausedReason("stopped");
        return;
      }
      if (outcome.kind === "paused") {
        setPhase("paused");
        setPausedReason("network");
        setErrorCode(outcome.error.code);
        setErrorMsg(outcome.error.message);
        return;
      }

      const st = String(outcome.data.status ?? "");
      if (st === "completed") {
        await loadVideoContent(targetId, trimmedKey, controller);
        return;
      }
      const errObj =
        outcome.data.error && typeof outcome.data.error === "object"
          ? (outcome.data.error as Record<string, unknown>)
          : undefined;
      const code = String(errObj?.code ?? outcome.data.error_code ?? "").trim();
      const message = String(errObj?.message ?? outcome.data.error_message ?? "").trim();
      if (st === "cancelled" || code === "video_cancelled") {
        setPhase("cancelled");
        setRawStatus("cancelled");
        setErrorCode(code || "video_cancelled");
        setErrorMsg(tx("playground.taskCancelledMsg"));
        return;
      }
      setPhase("failed");
      setRawStatus("failed");
      setErrorCode(code || "video_failed");
      setErrorMsg(message || tx("playground.taskFailedDefault"));
    } finally {
      if (abortRef.current === controller) abortRef.current = null;
      inFlightRef.current = false;
    }
  }

  async function submitVideo(trimmedKey: string) {
    const prompt = form.prompt.trim();
    if (!prompt) {
      setErrorMsg(tx("playground.needInput"));
      return;
    }
    const secondsRaw = form.seconds.trim();
    if (secondsRaw) {
      const parsed = Number(secondsRaw);
      if (!Number.isFinite(parsed) || parsed <= 0) {
        setErrorMsg(tx("playground.invalidDuration"));
        return;
      }
    }
    const refImage = form.referenceImageUrl.trim();
    if (refImage && !isValidHttpUrl(refImage)) {
      setErrorMsg(tx("playground.invalidUrl"));
      return;
    }

    const body: Record<string, unknown> = {
      model: effectiveModel,
      prompt,
    };
    if (secondsRaw) body.seconds = secondsRaw;
    if (form.size.trim()) body.size = form.size.trim();
    if (refImage) body.input_reference = refImage;

    const controller = new AbortController();
    abortRef.current = controller;
    inFlightRef.current = true;
    revokeAll();
    setPhase("submitting");
    setErrorCode("");
    setErrorMsg("");
    setPausedReason(null);
    setMediaExpired(false);
    setContentLoadFailed(false);
    setResultItem(null);
    setVideoId("");
    setRawStatus("queued");
    setProgress(0);

    try {
      const res = await fetch("/v1/videos", {
        method: "POST",
        credentials: "omit",
        signal: controller.signal,
        headers: {
          "Content-Type": "application/json",
          Authorization: `Bearer ${trimmedKey}`,
          "Idempotency-Key": generateIdempotencyKey("pg-video"),
        },
        body: JSON.stringify(body),
      });
      if (!res.ok) {
        const parsed = await parseWhiteLabelError(res);
        setPhase("failed");
        setErrorCode(parsed.code);
        setErrorMsg(parsed.message);
        return;
      }
      const data = (await res.json()) as Record<string, unknown>;
      const id = String(data.id ?? "").trim();
      const status = String(data.status ?? "queued");
      if (!id) {
        setPhase("failed");
        setErrorMsg(tx("playground.taskFailedDefault"));
        return;
      }
      setVideoId(id);
      setRawStatus(status);
      if (typeof data.progress === "number" && Number.isFinite(data.progress)) {
        setProgress(Math.max(0, Math.min(100, Math.round(data.progress))));
      }
      if (status === "completed") {
        await loadVideoContent(id, trimmedKey, controller);
        return;
      }
      await runPolling(id, trimmedKey);
    } catch (err) {
      if (isAbortError(err)) {
        setPhase("idle");
      } else {
        setPhase("failed");
        setErrorMsg(`${t("portal.playgroundError")}: ${err instanceof Error ? err.message : ""}`);
      }
    } finally {
      if (abortRef.current === controller) abortRef.current = null;
      inFlightRef.current = false;
    }
  }

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    if (inFlightRef.current || isBusy) {
      setErrorMsg(tx("playground.inFlightNotice"));
      return;
    }
    const trimmedKey = apiKey.trim();
    if (!trimmedKey) {
      setErrorMsg(t("portal.playgroundNeedKey"));
      return;
    }
    if (!effectiveModel) {
      setErrorMsg(tx("playground.noVideoModels"));
      return;
    }
    void submitVideo(trimmedKey);
  }

  function handleResume() {
    if (inFlightRef.current || !videoId) return;
    const trimmedKey = apiKey.trim();
    if (!trimmedKey) {
      setErrorMsg(t("portal.playgroundNeedKey"));
      return;
    }
    if (contentLoadFailed || rawStatus === "completed") {
      void loadVideoContent(videoId, trimmedKey);
    } else {
      void runPolling(videoId, trimmedKey);
    }
  }

  async function handleCancel() {
    if (!videoId || cancelling) return;
    const trimmedKey = apiKey.trim();
    if (!trimmedKey) {
      setErrorMsg(t("portal.playgroundNeedKey"));
      return;
    }
    abortRef.current?.abort();
    setCancelling(true);
    try {
      const res = await fetch(`/v1/videos/${encodeURIComponent(videoId)}`, {
        method: "DELETE",
        credentials: "omit",
        headers: {
          Authorization: `Bearer ${trimmedKey}`,
        },
      });
      if (!res.ok) {
        const parsed = await parseWhiteLabelError(res);
        setErrorCode(parsed.code);
        setErrorMsg(parsed.message);
        return;
      }
      setPhase("cancelled");
      setRawStatus("cancelled");
      setPausedReason(null);
      setErrorCode("");
      setErrorMsg(tx("playground.taskCancelledMsg"));
    } catch (err) {
      setErrorMsg(`${t("portal.playgroundError")}: ${err instanceof Error ? err.message : ""}`);
    } finally {
      setCancelling(false);
    }
  }

  const phaseLabel =
    phase === "submitting"
      ? tx("playground.submitting")
      : phase === "polling"
        ? tx("playground.polling")
        : phase === "loading_media"
          ? tx("playground.loadingMedia")
          : phase === "paused"
            ? tx("playground.statusPaused")
            : phase === "completed"
              ? tx("playground.statusCompleted")
              : phase === "cancelled"
                ? tx("playground.statusCancelled")
                : phase === "failed"
                  ? tx("playground.statusFailed")
                  : tx("playground.statusQueued");

  return (
    <form onSubmit={handleSubmit} className="min-w-0 space-y-4" data-testid="playground-video-panel">
      <PortalPlaygroundVideoForm
        state={form}
        models={models}
        effectiveModel={effectiveModel}
        disabled={isBusy}
        onChange={updateField}
      />

      <div className="flex flex-wrap items-center gap-2">
        <Button
          type="submit"
          variant="primary"
          loading={isBusy}
          disabled={isBusy || models.length === 0}
          data-testid="playground-video-submit"
        >
          {isBusy ? null : <Film className="h-3.5 w-3.5" />}
          <span>{isBusy ? phaseLabel : tx("playground.submitVideo")}</span>
        </Button>

        {isBusy ? (
          <Button
            variant="secondary"
            onClick={() => abortRef.current?.abort()}
            data-testid="playground-video-stop"
          >
            <Square className="h-3.5 w-3.5" />
            <span>{tx("playground.stopPolling")}</span>
          </Button>
        ) : null}

        {phase === "paused" && videoId ? (
          <Button
            variant="secondary"
            onClick={handleResume}
            data-testid="playground-video-resume"
          >
            <RefreshCw className="h-3.5 w-3.5" />
            <span>{contentLoadFailed ? tx("playground.retryContentLoad") : tx("playground.resumePolling")}</span>
          </Button>
        ) : null}

        {isCancellable ? (
          <Button
            variant="danger"
            loading={cancelling}
            disabled={cancelling}
            onClick={() => void handleCancel()}
            data-testid="playground-video-cancel"
          >
            {cancelling ? null : <XCircle className="h-3.5 w-3.5" />}
            <span>{cancelling ? tx("playground.cancelling") : tx("playground.cancelTask")}</span>
          </Button>
        ) : null}

        <Button
          variant="outline"
          disabled={isBusy || (phase === "idle" && !resultItem && !errorMsg)}
          onClick={resetOutcome}
          data-testid="playground-video-clear"
        >
          <Trash2 className="h-3.5 w-3.5" />
          <span>{tx("playground.clearResult")}</span>
        </Button>
      </div>

      {videoId ? (
        <div
          data-testid="playground-video-task-meta"
          className="space-y-2 rounded-lg border border-border bg-surface px-3 py-2 text-[13px]"
        >
          <div className="flex flex-wrap items-center gap-3">
            <span className="text-fg-2">{tx("playground.videoIdLabel")}:</span>
            <code data-testid="playground-video-id" className="break-all font-medium text-fg tabular-mono">
              {videoId}
            </code>
            <Badge tone={statusTone(phase, rawStatus)} data-testid="playground-video-status">
              {phaseLabel}
            </Badge>
            {progress !== null ? (
              <span className="ml-auto text-xs text-fg-2 tabular-mono">
                {tx("playground.progressLabel")}: {progress}%
              </span>
            ) : null}
          </div>
          {progress !== null && (phase === "polling" || phase === "loading_media" || phase === "completed") ? (
            <Progress percent={progress} showText={false} />
          ) : null}
        </div>
      ) : null}

      {phase === "paused" ? (
        <Alert type="warning" data-testid="playground-video-paused-alert">
          {pausedReason === "network" ? tx("playground.pollingPausedHint") : tx("playground.pollingStoppedHint")}
          {errorMsg ? <span className="mt-1 block tabular-mono text-[12px]">{errorCode ? `${errorCode}: ` : ""}{errorMsg}</span> : null}
        </Alert>
      ) : null}

      {phase !== "paused" && errorMsg ? (
        <Alert type={phase === "cancelled" ? "info" : "error"} data-testid="playground-video-error">
          {errorCode ? <span className="mr-2 font-semibold tabular-mono">{errorCode}</span> : null}
          <span>{errorMsg}</span>
        </Alert>
      ) : null}

      {mediaExpired ? (
        <PortalMediaResultPlayer
          id={videoId || "expired-video"}
          contentType="video/mp4"
          expired
          testId="playground-video-expired"
        />
      ) : null}

      {resultItem ? (
        <div className="space-y-2" data-testid="playground-video-results">
          <h3 className="m-0 text-[13px] font-semibold text-fg">{tx("playground.resultsHeading")}</h3>
          <PortalMediaResultPlayer
            id={resultItem.id}
            url={resultItem.url}
            contentType={resultItem.contentType}
            sizeBytes={resultItem.sizeBytes}
            expiresAt={resultItem.expiresAt}
            expired={resultItem.expired}
            downloadName={resultItem.downloadName}
            testId="playground-video-player"
          />
        </div>
      ) : null}
    </form>
  );
}
