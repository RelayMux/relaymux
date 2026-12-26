import { Send, Square, Trash2 } from "lucide-react";
import { type KeyboardEvent, useEffect, useRef, useState } from "react";
import { Badge, Button, Input, ModelVendorIcon } from "@/components/ui";
import { Select, SelectOption } from "@/components/ui/form-controls";
import { useI18n } from "@/i18n";
import { useChatText } from "@/i18n/chat";
import { ChatHistory, type ChatMessage, type ChatStreamStats } from "./ChatHistory";
import { PortalPlaygroundControls } from "./PortalPlaygroundControls";
import type { PortalPublicModel } from "./types";

interface SseChoice {
  delta?: { content?: string };
  message?: { content?: string };
}

interface SseUsage {
  prompt_tokens?: number;
  completion_tokens?: number;
  total_tokens?: number;
}

interface SseChunk {
  choices?: SseChoice[];
  usage?: SseUsage | null;
}

function parseTemperature(raw: string): { ok: boolean; value: number | null } {
  const trimmed = raw.trim();
  if (trimmed === "") return { ok: true, value: null };
  const value = Number(trimmed);
  if (!Number.isFinite(value) || value < 0 || value > 2) return { ok: false, value: null };
  return { ok: true, value };
}

function parseMaxTokens(raw: string): { ok: boolean; value: number | null } {
  const trimmed = raw.trim();
  if (trimmed === "") return { ok: true, value: null };
  const value = Number(trimmed);
  if (!Number.isInteger(value) || value < 1) return { ok: false, value: null };
  return { ok: true, value };
}

function usageTokensOf(usage: SseUsage | null | undefined): number | null {
  if (!usage) return null;
  for (const candidate of [usage.completion_tokens, usage.total_tokens]) {
    if (typeof candidate === "number" && Number.isFinite(candidate) && candidate >= 0) {
      return Math.round(candidate);
    }
  }
  return null;
}

function estimateTokens(text: string): number {
  if (!text) return 0;
  let cjk = 0;
  for (const char of text) {
    const code = char.codePointAt(0) ?? 0;
    if (
      (code >= 0x2e80 && code <= 0x9fff) ||
      (code >= 0xac00 && code <= 0xd7af) ||
      (code >= 0xf900 && code <= 0xfaff)
    ) {
      cjk += 1;
    }
  }
  const rest = text.length - cjk;
  return Math.max(1, cjk + Math.ceil(rest / 4));
}

async function readErrorDetail(res: Response): Promise<string> {
  const raw = await res.text();
  let detail = raw || `HTTP ${res.status}`;
  try {
    const parsed = JSON.parse(raw) as { error?: string | { message?: string } };
    if (typeof parsed.error === "string") detail = parsed.error;
    else if (parsed.error?.message) detail = parsed.error.message;
  } catch {
    // Keep raw response text as the error detail.
  }
  return detail;
}

export function PortalPlaygroundChat({
  apiKey,
  models,
}: {
  apiKey: string;
  models: PortalPublicModel[];
}) {
  const { t } = useI18n();
  const tChat = useChatText();
  const [selectedModel, setSelectedModel] = useState("");
  const [systemPrompt, setSystemPrompt] = useState("");
  const [temperature, setTemperature] = useState("0.7");
  const [maxTokens, setMaxTokens] = useState("");
  const [prompt, setPrompt] = useState("");
  const [messages, setMessages] = useState<ChatMessage[]>([]);
  const [streaming, setStreaming] = useState(false);
  const [errorMsg, setErrorMsg] = useState("");
  const [stats, setStats] = useState<ChatStreamStats | null>(null);
  const abortRef = useRef<AbortController | null>(null);

  const effectiveModel =
    selectedModel && models.some((model) => model.id === selectedModel)
      ? selectedModel
      : models[0]?.id ?? "";

  useEffect(() => {
    return () => {
      abortRef.current?.abort();
    };
  }, []);

  function clearConversation() {
    if (streaming) return;
    setMessages([]);
    setStats(null);
    setErrorMsg("");
  }

  function handlePromptKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key === "Enter" && !event.nativeEvent.isComposing) {
      event.preventDefault();
      if (!streaming) void send();
    }
  }

  async function send() {
    if (streaming) return;
    const trimmedKey = apiKey.trim();
    if (!trimmedKey) {
      setErrorMsg(t("portal.playgroundNeedKey"));
      return;
    }
    const trimmedPrompt = prompt.trim();
    if (!trimmedPrompt) {
      setErrorMsg(t("portal.playgroundNeedPrompt"));
      return;
    }
    if (!effectiveModel) {
      setErrorMsg(t("portal.playgroundNoModels"));
      return;
    }
    const parsedTemperature = parseTemperature(temperature);
    if (!parsedTemperature.ok) {
      setErrorMsg(tChat("portal.playgroundInvalidTemperature"));
      return;
    }
    const parsedMaxTokens = parseMaxTokens(maxTokens);
    if (!parsedMaxTokens.ok) {
      setErrorMsg(tChat("portal.playgroundInvalidMaxTokens"));
      return;
    }

    setErrorMsg("");
    setPrompt("");
    const snapshot = messages;
    setMessages([
      ...snapshot,
      { role: "user", content: trimmedPrompt },
      { role: "assistant", content: "" },
    ]);
    setStreaming(true);
    setStats({ ttftMs: null, tokens: null, estimated: true });

    const controller = new AbortController();
    abortRef.current = controller;
    const startedAt = performance.now();
    let ttftMs: number | null = null;
    let estimatedTokens: number | null = null;
    let usageTokens: number | null = null;
    let accumulated = "";

    const publishStats = () => {
      setStats({
        ttftMs,
        tokens: usageTokens ?? estimatedTokens,
        estimated: usageTokens === null,
      });
    };

    const updateAssistant = (content: string) => {
      setMessages((prev) => {
        if (prev.length === 0) return prev;
        const last = prev[prev.length - 1];
        if (last.role !== "assistant") return prev;
        return [...prev.slice(0, -1), { ...last, content }];
      });
    };

    const rollbackTurn = () => {
      setMessages(snapshot);
      setStats(null);
      setPrompt((current) => (current.trim() === "" ? trimmedPrompt : current));
    };

    const applyContent = (content: string) => {
      accumulated = content;
      if (ttftMs === null) {
        ttftMs = Math.max(0, Math.round(performance.now() - startedAt));
      }
      if (usageTokens === null) {
        estimatedTokens = accumulated ? estimateTokens(accumulated) : null;
      }
      publishStats();
      updateAssistant(accumulated);
    };

    const applyUsage = (usage: SseUsage | null | undefined) => {
      const exact = usageTokensOf(usage);
      if (exact === null) return;
      usageTokens = exact;
      publishStats();
    };

    const consume = (block: string) => {
      for (const line of block.split(/\r?\n/)) {
        const trimmed = line.trim();
        if (!trimmed.startsWith("data:")) continue;
        const payload = trimmed.slice(5).trim();
        if (!payload || payload === "[DONE]") continue;
        let parsed: SseChunk;
        try {
          parsed = JSON.parse(payload) as SseChunk;
        } catch {
          continue; // Ignore malformed SSE fragments while keeping the stream alive.
        }
        const delta =
          parsed.choices?.[0]?.delta?.content ?? parsed.choices?.[0]?.message?.content ?? "";
        if (delta) applyContent(accumulated + delta);
        if (parsed.usage) applyUsage(parsed.usage);
      }
    };

    try {
      const payload: Record<string, unknown> = {
        model: effectiveModel,
        stream: true,
        messages: [
          ...(systemPrompt.trim()
            ? [{ role: "system", content: systemPrompt.trim() }]
            : []),
          ...snapshot
            .filter((message) => message.content !== "")
            .map((message) => ({ role: message.role, content: message.content })),
          { role: "user", content: trimmedPrompt },
        ],
      };
      if (parsedTemperature.value !== null) payload.temperature = parsedTemperature.value;
      if (parsedMaxTokens.value !== null) payload.max_tokens = parsedMaxTokens.value;

      const res = await fetch("/v1/chat/completions", {
        method: "POST",
        credentials: "omit",
        signal: controller.signal,
        headers: {
          "Content-Type": "application/json",
          Authorization: `Bearer ${trimmedKey}`,
        },
        body: JSON.stringify(payload),
      });
      if (!res.ok) {
        const detail = await readErrorDetail(res);
        rollbackTurn();
        setErrorMsg(`${t("portal.playgroundError")}: ${detail}`);
        return;
      }
      const contentType = (res.headers.get("content-type") ?? "").toLowerCase();
      if (!res.body || contentType.includes("application/json")) {
        const data = (await res.json()) as SseChunk;
        if (ttftMs === null) {
          ttftMs = Math.max(0, Math.round(performance.now() - startedAt));
        }
        const content = data.choices?.[0]?.message?.content ?? "";
        if (content) applyContent(content);
        else publishStats();
        applyUsage(data.usage);
        return;
      }
      const reader = res.body.getReader();
      const decoder = new TextDecoder();
      let buffer = "";
      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        buffer += decoder.decode(value, { stream: true });
        const blocks = buffer.split(/\r?\n\r?\n/);
        buffer = blocks.pop() ?? "";
        blocks.forEach(consume);
      }
      if (buffer.trim()) consume(buffer);
    } catch (err) {
      const name = err instanceof Error ? err.name : "";
      if (name !== "AbortError") {
        if (!accumulated) rollbackTurn();
        setErrorMsg(`${t("portal.playgroundError")}: ${err instanceof Error ? err.message : ""}`);
      } else if (!accumulated) {
        rollbackTurn();
      }
    } finally {
      setStreaming(false);
      if (abortRef.current === controller) abortRef.current = null;
    }
  }

  return (
    <div className="space-y-4">
      <div className="grid grid-cols-1 gap-3">
        <Select
          id="playground-chat-model"
          data-testid="playground-chat-model"
          label={t("portal.playgroundModel")}
          value={effectiveModel}
          onChange={(value) => setSelectedModel(String(value))}
          disabled={models.length === 0 || streaming}
          placeholder={t("portal.playgroundNoModels")}
          className="w-full md:max-w-md"
        >
          {models.length === 0 ? (
            <SelectOption value="">{t("portal.playgroundNoModels")}</SelectOption>
          ) : (
            models.map((model) => (
              <SelectOption key={model.id} value={model.id}>
                <span className="inline-flex min-w-0 items-center gap-2">
                  <ModelVendorIcon modelId={model.id} displayName={model.display_name} size="sm" />
                  <span className="truncate">{model.id}</span>
                </span>
              </SelectOption>
            ))
          )}
        </Select>

        <PortalPlaygroundControls
          systemPrompt={systemPrompt}
          temperature={temperature}
          maxTokens={maxTokens}
          disabled={streaming}
          onSystemPromptChange={setSystemPrompt}
          onTemperatureChange={setTemperature}
          onMaxTokensChange={setMaxTokens}
        />

        <Input
          id="playground-chat-prompt"
          label={t("portal.playgroundPrompt")}
          value={prompt}
          onChange={(e) => setPrompt(e.target.value)}
          onKeyDown={handlePromptKeyDown}
          disabled={streaming}
          autoComplete="off"
        />

        <div className="flex flex-wrap items-center gap-2">
          <Button
            variant="primary"
            loading={streaming}
            disabled={streaming}
            onClick={() => void send()}
            data-testid="playground-send"
          >
            {streaming ? null : <Send className="h-3.5 w-3.5" />}
            <span>{streaming ? t("portal.playgroundStreaming") : t("portal.playgroundSend")}</span>
          </Button>
          <Button
            variant="secondary"
            disabled={!streaming}
            onClick={() => abortRef.current?.abort()}
            data-testid="playground-stop"
          >
            <Square className="h-3.5 w-3.5" />
            <span>{t("portal.playgroundStop")}</span>
          </Button>
          <Button
            variant="outline"
            disabled={streaming || messages.length === 0}
            onClick={clearConversation}
            data-testid="playground-clear"
          >
            <Trash2 className="h-3.5 w-3.5" />
            <span>{tChat("portal.playgroundClear")}</span>
          </Button>
          {streaming ? <Badge tone="accent">{t("portal.playgroundStreaming")}</Badge> : null}
        </div>
      </div>

      {errorMsg ? (
        <div
          role="alert"
          className="rounded-md border border-negative/20 bg-negative-bg px-3.5 py-2.5 text-[14px] text-negative-fg"
        >
          {errorMsg}
        </div>
      ) : null}

      {messages.length > 0 ? (
        <ChatHistory messages={messages} stats={stats} streaming={streaming} />
      ) : null}
    </div>
  );
}
