import { Send, Square } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Badge, Button, Input, Panel } from "@/components/ui";
import { useI18n } from "@/i18n";
import type { PortalPublicModel } from "./types";

interface SseChoice {
  delta?: { content?: string };
  message?: { content?: string };
}

export function PortalPlaygroundChat({
  apiKey,
  models,
}: {
  apiKey: string;
  models: PortalPublicModel[];
}) {
  const { t } = useI18n();
  const [selectedModel, setSelectedModel] = useState("");
  const [prompt, setPrompt] = useState("");
  const [userPrompt, setUserPrompt] = useState("");
  const [reply, setReply] = useState("");
  const [streaming, setStreaming] = useState(false);
  const [errorMsg, setErrorMsg] = useState("");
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

  async function send() {
    if (!apiKey.trim()) {
      setErrorMsg(t("portal.playgroundNeedKey"));
      return;
    }
    if (!prompt.trim()) {
      setErrorMsg(t("portal.playgroundNeedPrompt"));
      return;
    }
    if (!effectiveModel) {
      setErrorMsg(t("portal.playgroundNoModels"));
      return;
    }
    setErrorMsg("");
    setUserPrompt(prompt);
    setReply("");
    setStreaming(true);
    const controller = new AbortController();
    abortRef.current = controller;
    try {
      const res = await fetch("/v1/chat/completions", {
        method: "POST",
        credentials: "omit",
        signal: controller.signal,
        headers: {
          "Content-Type": "application/json",
          Authorization: `Bearer ${apiKey.trim()}`,
        },
        body: JSON.stringify({
          model: effectiveModel,
          stream: true,
          messages: [{ role: "user", content: prompt }],
        }),
      });
      if (!res.ok) {
        const raw = await res.text();
        let detail = raw || `HTTP ${res.status}`;
        try {
          const parsed = JSON.parse(raw) as { error?: string | { message?: string } };
          if (typeof parsed.error === "string") detail = parsed.error;
          else if (parsed.error?.message) detail = parsed.error.message;
        } catch {
          // Keep raw response text as the error detail.
        }
        setErrorMsg(`${t("portal.playgroundError")}: ${detail}`);
        return;
      }
      if (!res.body) {
        const data = (await res.json()) as { choices?: SseChoice[] };
        setReply(data.choices?.[0]?.message?.content ?? "");
        return;
      }
      const reader = res.body.getReader();
      const decoder = new TextDecoder();
      let buffer = "";
      const consume = (block: string) => {
        for (const line of block.split(/\r?\n/)) {
          const trimmed = line.trim();
          if (!trimmed.startsWith("data:")) continue;
          const payload = trimmed.slice(5).trim();
          if (!payload || payload === "[DONE]") continue;
          try {
            const parsed = JSON.parse(payload) as { choices?: SseChoice[] };
            const delta =
              parsed.choices?.[0]?.delta?.content ?? parsed.choices?.[0]?.message?.content ?? "";
            if (delta) setReply((prev) => prev + delta);
          } catch {
            // Ignore malformed SSE fragments while keeping the stream alive.
          }
        }
      };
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
        setErrorMsg(`${t("portal.playgroundError")}: ${err instanceof Error ? err.message : ""}`);
      }
    } finally {
      setStreaming(false);
      abortRef.current = null;
    }
  }

  return (
    <div className="space-y-3">
      <div className="grid grid-cols-1 gap-3">
        <div className="flex flex-col gap-1.5">
          <label htmlFor="playground-chat-model" className="text-[12px] font-medium text-secondary">
            {t("portal.playgroundModel")}
          </label>
          <select
            id="playground-chat-model"
            data-testid="playground-chat-model"
            value={effectiveModel}
            onChange={(e) => setSelectedModel(e.target.value)}
            disabled={models.length === 0}
            className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary disabled:opacity-50"
          >
            {models.length === 0 ? (
              <option value="">{t("portal.playgroundNoModels")}</option>
            ) : (
              models.map((model) => (
                <option key={model.id} value={model.id}>
                  {model.id}
                </option>
              ))
            )}
          </select>
        </div>
        <Input
          id="playground-chat-prompt"
          label={t("portal.playgroundPrompt")}
          value={prompt}
          onChange={(e) => setPrompt(e.target.value)}
        />
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="primary" disabled={streaming} onClick={() => void send()} data-testid="playground-send">
            <Send className="h-3.5 w-3.5" />
            <span>{streaming ? t("portal.playgroundStreaming") : t("portal.playgroundSend")}</span>
          </Button>
          <Button variant="secondary" disabled={!streaming} onClick={() => abortRef.current?.abort()} data-testid="playground-stop">
            <Square className="h-3.5 w-3.5" />
            <span>{t("portal.playgroundStop")}</span>
          </Button>
          {streaming ? <Badge tone="accent">{t("portal.playgroundStreaming")}</Badge> : null}
        </div>
      </div>

      {errorMsg ? (
        <div role="alert" className="rounded-control border border-danger-border bg-danger-bg px-3 py-2 text-[12px] text-danger">
          {errorMsg}
        </div>
      ) : null}

      {userPrompt || reply ? (
        <Panel surface="canvas" className="space-y-2 p-3" data-testid="playground-chat-output">
          {userPrompt ? (
            <div className="text-[12px] text-secondary">{userPrompt}</div>
          ) : null}
          <div className="whitespace-pre-wrap text-[13px] text-primary tabular-mono">
            {reply || (streaming ? t("portal.playgroundStreaming") : "")}
          </div>
        </Panel>
      ) : null}
    </div>
  );
}
