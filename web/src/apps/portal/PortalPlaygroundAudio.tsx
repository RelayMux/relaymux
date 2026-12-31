import { Play, RefreshCw, Square, Trash2, XCircle } from "lucide-react";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { Alert, Badge, Button } from "@/components/ui";
import { useI18n } from "@/i18n";
import { usePlaygroundText } from "@/i18n/playground";
import { PortalMediaResultPlayer } from "./PortalMediaResultPlayer";
import { PortalPlaygroundAudioForm } from "./PortalPlaygroundAudioForm";
import {
  INITIAL_AUDIO_FORM,
  buildAudioGenerationContent,
  extensionFromMime,
  extractTaskMediaItems,
  generateIdempotencyKey,
  isAbortError,
  isValidHttpUrl,
  parseWhiteLabelError,
  pollAsyncTask,
  useBlobUrls,
  type AudioFormState,
  type AudioMode,
  type MediaResultItem,
} from "./playground-media";
import type { PortalPublicModel } from "./types";

type AudioTaskPhase = "idle" | "submitting" | "polling" | "paused" | "completed" | "failed" | "cancelled";

function statusBadgeTone(phase: AudioTaskPhase, taskStatus: string): "healthy" | "danger" | "warning" | "neutral" | "accent" {
  if (phase === "completed") return "healthy";
  if (phase === "failed") return "danger";
  if (phase === "cancelled") return "neutral";
  if (phase === "paused" || taskStatus === "queued") return "warning";
  return "accent";
}

function readTaskError(data: Record<string, unknown>, fallback: string): { code: string; message: string } {
  const errObj = data.error && typeof data.error === "object" ? (data.error as Record<string, unknown>) : undefined;
  const code = String(errObj?.code ?? data.error_code ?? "").trim();
  const message = String(errObj?.message ?? data.error_message ?? "").trim() || fallback;
  return { code, message };
}

function audioMimeForFormat(format: string): string {
  switch (format) {
    case "wav": return "audio/wav";
    case "flac": return "audio/flac";
    case "pcm": return "audio/pcm";
    case "ogg_opus": return "audio/ogg";
    default: return "audio/mpeg";
  }
}

export function PortalPlaygroundAudio({
  apiKey,
  models,
}: {
  apiKey: string;
  models: PortalPublicModel[];
}) {
  const { t } = useI18n();
  const tx = usePlaygroundText();
  const { createBlobUrl, revokeAll } = useBlobUrls();

  const [form, setForm] = useState<AudioFormState>(INITIAL_AUDIO_FORM);
  const [phase, setPhase] = useState<AudioTaskPhase>("idle");
  const [taskId, setTaskId] = useState("");
  const [taskMode, setTaskMode] = useState<AudioMode>("generations");
  const [taskStatus, setTaskStatus] = useState("");
  const [errorCode, setErrorCode] = useState("");
  const [errorMsg, setErrorMsg] = useState("");
  const [pausedReason, setPausedReason] = useState<"network" | "stopped" | null>(null);
  const [cancelling, setCancelling] = useState(false);
  const [mediaExpired, setMediaExpired] = useState(false);
  const [results, setResults] = useState<MediaResultItem[]>([]);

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

  const isBusy = phase === "submitting" || phase === "polling";
  const isAsyncActive = Boolean(taskId) && (phase === "polling" || phase === "paused");

  function updateField<K extends keyof AudioFormState>(key: K, value: AudioFormState[K]) {
    setForm((prev) => ({ ...prev, [key]: value }));
  }

  function resetOutcome() {
    revokeAll();
    setPhase("idle");
    setTaskId("");
    setTaskStatus("");
    setErrorCode("");
    setErrorMsg("");
    setPausedReason(null);
    setMediaExpired(false);
    setResults([]);
  }

  function handleModeChange(mode: AudioMode) {
    if (isBusy) return;
    resetOutcome();
    setForm((prev) => ({ ...prev, mode }));
  }

  function applyCompletedPayload(payload: Record<string, unknown>, fallbackMime: string, prefix: string) {
    const extracted = extractTaskMediaItems(payload, fallbackMime, prefix);
    setResults(extracted.items);
    setMediaExpired(extracted.mediaExpired);
    setPhase("completed");
    setTaskStatus("completed");
    setPausedReason(null);
  }

  async function runPolling(targetTaskId: string, mode: AudioMode, trimmedKey: string) {
    const controller = new AbortController();
    abortRef.current = controller;
    inFlightRef.current = true;
    setPhase("polling");
    setErrorCode("");
    setErrorMsg("");
    setPausedReason(null);

    const pollPath =
      mode === "music"
        ? `/v1/audio/music/${encodeURIComponent(targetTaskId)}`
        : `/v1/tasks/${encodeURIComponent(targetTaskId)}`;

    try {
      const outcome = await pollAsyncTask<Record<string, unknown>>({
        url: pollPath,
        apiKey: trimmedKey,
        signal: controller.signal,
        onUpdate: (data) => {
          const st = String(data.status ?? "");
          if (st) setTaskStatus(st);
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

      const terminalStatus = String(outcome.data.status ?? "");
      if (terminalStatus === "completed") {
        const format = mode === "music" ? form.musicFormat : mode === "speech" ? form.speechFormat : form.genFormat;
        applyCompletedPayload(outcome.data, audioMimeForFormat(format), mode === "music" ? "music" : mode === "speech" ? "speech" : "audio");
        return;
      }
      if (terminalStatus === "cancelled") {
        setPhase("cancelled");
        setTaskStatus("cancelled");
        setErrorCode("task_cancelled");
        setErrorMsg(tx("playground.taskCancelledMsg"));
        return;
      }
      const err = readTaskError(outcome.data, tx("playground.taskFailedDefault"));
      setPhase("failed");
      setTaskStatus("failed");
      setErrorCode(err.code);
      setErrorMsg(err.message);
    } finally {
      if (abortRef.current === controller) {
        abortRef.current = null;
      }
      inFlightRef.current = false;
    }
  }

  async function submitSpeech(trimmedKey: string) {
    const inputText = form.speechInput.trim();
    if (!inputText) {
      setErrorMsg(tx("playground.needInput"));
      return;
    }
    let speedVal: number | undefined;
    if (form.speechSpeed.trim()) {
      const parsed = Number(form.speechSpeed.trim());
      if (!Number.isFinite(parsed) || parsed < 0.25 || parsed > 4) {
        setErrorMsg(tx("playground.invalidSpeed"));
        return;
      }
      speedVal = parsed;
    }

    const body: Record<string, unknown> = {
      model: effectiveModel,
      input: inputText,
      response_format: form.speechFormat,
    };
    if (form.speechVoice.trim()) body.voice = form.speechVoice.trim();
    if (speedVal !== undefined) body.speed = speedVal;
    if (form.speechInstructions.trim()) body.instructions = form.speechInstructions.trim();

    const controller = new AbortController();
    abortRef.current = controller;
    inFlightRef.current = true;
    revokeAll();
    setPhase("submitting");
    setErrorCode("");
    setErrorMsg("");
    setResults([]);
    setMediaExpired(false);
    setTaskId("");

    try {
      const res = await fetch("/v1/audio/speech", {
        method: "POST",
        credentials: "omit",
        signal: controller.signal,
        headers: {
          "Content-Type": "application/json",
          Authorization: `Bearer ${trimmedKey}`,
          "Idempotency-Key": generateIdempotencyKey("pg-speech"),
        },
        body: JSON.stringify(body),
      });
      if (!res.ok) {
        const parsed = await parseWhiteLabelError(res);
        setPhase("failed");
        setErrorCode(parsed.code);
        setErrorMsg(`${t("portal.playgroundError")}: ${parsed.message}`);
        return;
      }
      const ct = (res.headers.get("content-type") ?? "").toLowerCase();
      if (ct.includes("application/json")) {
        const data = (await res.json()) as Record<string, unknown>;
        const id = typeof data.id === "string" ? data.id : "";
        const st = String(data.status ?? "");
        if (id && (res.status === 202 || st === "queued" || st === "in_progress")) {
          setTaskId(id);
          setTaskStatus(st || "queued");
          await runPolling(id, "speech", trimmedKey);
          return;
        }
        applyCompletedPayload(data, `audio/${form.speechFormat === "mp3" ? "mpeg" : form.speechFormat}`, "speech");
        return;
      }
      const blob = await res.blob();
      const mime = ct.split(";")[0].trim() || blob.type || "audio/mpeg";
      const blobUrl = createBlobUrl(blob);
      const ext = extensionFromMime(mime, form.speechFormat);
      setResults([
        {
          id: "speech-output",
          url: blobUrl,
          contentType: mime,
          sizeBytes: blob.size,
          downloadName: `speech.${ext}`,
        },
      ]);
      setPhase("completed");
      setTaskStatus("completed");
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

  async function submitAsyncAudio(mode: "music" | "generations", trimmedKey: string) {
    let endpoint = "/v1/audio/generations";
    let body: Record<string, unknown>;

    if (mode === "music") {
      const prompt = form.musicPrompt.trim();
      if (!prompt) {
        setErrorMsg(tx("playground.needInput"));
        return;
      }
      let durationVal: number | undefined;
      if (form.musicDuration.trim()) {
        const parsed = Number(form.musicDuration.trim());
        if (!Number.isFinite(parsed) || parsed <= 0) {
          setErrorMsg(tx("playground.invalidDuration"));
          return;
        }
        durationVal = parsed;
      }
      endpoint = "/v1/audio/music";
      body = {
        model: effectiveModel,
        prompt,
        instrumental: form.musicInstrumental,
        audio_format: form.musicFormat,
      };
      if (durationVal !== undefined) body.duration = durationVal;
      if (!form.musicInstrumental && form.musicLyrics.trim()) {
        body.lyrics = form.musicLyrics.trim();
      }
    } else {
      const refAudio = form.genRefAudioUrl.trim();
      const refVideo = form.genRefVideoUrl.trim();
      if ((refAudio && !isValidHttpUrl(refAudio)) || (refVideo && !isValidHttpUrl(refVideo))) {
        setErrorMsg(tx("playground.invalidUrl"));
        return;
      }
      const content = buildAudioGenerationContent({
        text: form.genText,
        referenceAudioUrl: refAudio,
        referenceVideoUrl: refVideo,
      });
      if (content.length === 0) {
        setErrorMsg(tx("playground.needAudioContent"));
        return;
      }
      endpoint = "/v1/audio/generations";
      body = {
        model: effectiveModel,
        content,
        output_format: form.genFormat || "mp3",
      };
    }

    const controller = new AbortController();
    abortRef.current = controller;
    inFlightRef.current = true;
    revokeAll();
    setPhase("submitting");
    setErrorCode("");
    setErrorMsg("");
    setPausedReason(null);
    setResults([]);
    setMediaExpired(false);
    setTaskId("");
    setTaskMode(mode);
    setTaskStatus("queued");

    try {
      const res = await fetch(endpoint, {
        method: "POST",
        credentials: "omit",
        signal: controller.signal,
        headers: {
          "Content-Type": "application/json",
          Authorization: `Bearer ${trimmedKey}`,
          "Idempotency-Key": generateIdempotencyKey(`pg-${mode}`),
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
      if (id) {
        setTaskId(id);
        setTaskStatus(status);
      }
      if (status === "completed") {
        const fmt = mode === "music" ? form.musicFormat : form.genFormat;
        applyCompletedPayload(data, audioMimeForFormat(fmt), mode === "music" ? "music" : "audio");
        return;
      }
      if (!id) {
        setPhase("failed");
        setErrorMsg(tx("playground.taskFailedDefault"));
        return;
      }
      await runPolling(id, mode, trimmedKey);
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
      setErrorMsg(tx("playground.noAudioModels"));
      return;
    }
    if (form.mode === "speech") {
      void submitSpeech(trimmedKey);
    } else {
      void submitAsyncAudio(form.mode, trimmedKey);
    }
  }

  function handleResume() {
    if (inFlightRef.current || !taskId) return;
    const trimmedKey = apiKey.trim();
    if (!trimmedKey) {
      setErrorMsg(t("portal.playgroundNeedKey"));
      return;
    }
    void runPolling(taskId, taskMode, trimmedKey);
  }

  async function handleCancel() {
    if (!taskId || cancelling) return;
    const trimmedKey = apiKey.trim();
    if (!trimmedKey) {
      setErrorMsg(t("portal.playgroundNeedKey"));
      return;
    }
    abortRef.current?.abort();
    setCancelling(true);
    try {
      const cancelUrl =
        taskMode === "music"
          ? `/v1/audio/music/${encodeURIComponent(taskId)}`
          : `/v1/tasks/${encodeURIComponent(taskId)}/cancel`;
      const res = await fetch(cancelUrl, {
        method: taskMode === "music" ? "DELETE" : "POST",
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
      setTaskStatus("cancelled");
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
    <form onSubmit={handleSubmit} className="min-w-0 space-y-4" data-testid="playground-audio-panel">
      <PortalPlaygroundAudioForm
        state={form}
        models={models}
        effectiveModel={effectiveModel}
        disabled={isBusy}
        onChange={updateField}
        onModeChange={handleModeChange}
      />

      <div className="flex flex-wrap items-center gap-2">
        <Button type="submit" variant="primary" loading={isBusy} disabled={isBusy || models.length === 0} data-testid="playground-audio-submit">
          {isBusy ? null : <Play className="h-3.5 w-3.5" />}
          <span>{phase === "submitting" ? tx("playground.submitting") : phase === "polling" ? tx("playground.polling") : tx("playground.submitAudio")}</span>
        </Button>
        {isBusy ? (
          <Button variant="secondary" onClick={() => abortRef.current?.abort()} data-testid="playground-audio-stop">
            <Square className="h-3.5 w-3.5" />
            <span>{tx("playground.stopPolling")}</span>
          </Button>
        ) : null}
        {phase === "paused" && taskId ? (
          <Button variant="secondary" onClick={handleResume} data-testid="playground-audio-resume">
            <RefreshCw className="h-3.5 w-3.5" />
            <span>{tx("playground.resumePolling")}</span>
          </Button>
        ) : null}
        {isAsyncActive ? (
          <Button variant="danger" loading={cancelling} disabled={cancelling} onClick={() => void handleCancel()} data-testid="playground-audio-cancel">
            {cancelling ? null : <XCircle className="h-3.5 w-3.5" />}
            <span>{cancelling ? tx("playground.cancelling") : tx("playground.cancelTask")}</span>
          </Button>
        ) : null}
        <Button variant="outline" disabled={isBusy || (phase === "idle" && results.length === 0 && !errorMsg)} onClick={resetOutcome} data-testid="playground-audio-clear">
          <Trash2 className="h-3.5 w-3.5" />
          <span>{tx("playground.clearResult")}</span>
        </Button>
      </div>

      {taskId ? (
        <div data-testid="playground-audio-task-meta" className="flex flex-wrap items-center gap-3 rounded-lg border border-border bg-surface px-3 py-2 text-[13px]">
          <span className="text-fg-2">{tx("playground.taskIdLabel")}:</span>
          <code data-testid="playground-audio-task-id" className="break-all font-medium text-fg tabular-mono">{taskId}</code>
          <Badge tone={statusBadgeTone(phase, taskStatus)} data-testid="playground-audio-status">{phaseLabel}</Badge>
        </div>
      ) : null}

      {phase === "paused" ? (
        <Alert type="warning" data-testid="playground-audio-paused-alert">
          {pausedReason === "network" ? tx("playground.pollingPausedHint") : tx("playground.pollingStoppedHint")}
          {errorMsg ? <span className="mt-1 block tabular-mono text-[12px]">{errorCode ? `${errorCode}: ` : ""}{errorMsg}</span> : null}
        </Alert>
      ) : null}

      {phase !== "paused" && errorMsg ? (
        <Alert type={phase === "cancelled" ? "info" : "error"} data-testid="playground-audio-error">
          {errorCode ? <span className="mr-2 font-semibold tabular-mono">{errorCode}</span> : null}
          <span>{errorMsg}</span>
        </Alert>
      ) : null}

      {mediaExpired && results.length === 0 ? (
        <PortalMediaResultPlayer id="expired-audio" contentType="audio/mpeg" expired testId="playground-audio-expired" />
      ) : null}

      {results.length > 0 ? (
        <div className="space-y-2" data-testid="playground-audio-results">
          <h3 className="m-0 text-[13px] font-semibold text-fg">{tx("playground.resultsHeading")}</h3>
          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            {results.map((item, idx) => (
              <PortalMediaResultPlayer key={`${item.id}-${idx}`} {...item} testId={`playground-audio-result-${idx}`} />
            ))}
          </div>
        </div>
      ) : null}
    </form>
  );
}
