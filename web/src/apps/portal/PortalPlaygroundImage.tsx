import { Image as ImageIcon, Square } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Button, Input, Panel } from "@/components/ui";
import { useI18n } from "@/i18n";
import type { PortalPublicModel } from "./types";

interface ImageResult {
  url?: string;
  b64_json?: string;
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

export function PortalPlaygroundImage({
  apiKey,
  models,
}: {
  apiKey: string;
  models: PortalPublicModel[];
}) {
  const { t } = useI18n();
  const [selectedModel, setSelectedModel] = useState("");
  const [prompt, setPrompt] = useState("");
  const [size, setSize] = useState("1024x1024");
  const [busy, setBusy] = useState(false);
  const [errorMsg, setErrorMsg] = useState("");
  const [results, setResults] = useState<ImageResult[]>([]);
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

  async function generate() {
    if (busy) return;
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
    setBusy(true);
    setErrorMsg("");
    setResults([]);
    const controller = new AbortController();
    abortRef.current = controller;
    try {
      const res = await fetch("/v1/images/generations", {
        method: "POST",
        credentials: "omit",
        signal: controller.signal,
        headers: {
          "Content-Type": "application/json",
          Authorization: `Bearer ${apiKey.trim()}`,
        },
        body: JSON.stringify({
          model: effectiveModel,
          prompt,
          size: size.trim() || "1024x1024",
        }),
      });
      if (!res.ok) {
        const detail = await readErrorDetail(res);
        setErrorMsg(`${t("portal.playgroundError")}: ${detail}`);
        return;
      }
      const data = (await res.json()) as { data?: ImageResult[] };
      setResults(data.data ?? []);
    } catch (err) {
      if (!(err instanceof Error && err.name === "AbortError")) {
        setErrorMsg(`${t("portal.playgroundError")}: ${err instanceof Error ? err.message : ""}`);
      }
    } finally {
      setBusy(false);
      if (abortRef.current === controller) abortRef.current = null;
    }
  }

  return (
    <div className="space-y-3">
      <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
        <div className="flex flex-col gap-1.5">
          <label htmlFor="playground-image-model" className="text-[12px] font-medium text-secondary">
            {t("portal.playgroundModel")}
          </label>
          <select
            id="playground-image-model"
            data-testid="playground-image-model"
            value={effectiveModel}
            onChange={(e) => setSelectedModel(e.target.value)}
            disabled={models.length === 0 || busy}
            className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary disabled:opacity-50"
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
          id="playground-image-prompt"
          label={t("portal.playgroundPrompt")}
          value={prompt}
          onChange={(e) => setPrompt(e.target.value)}
          disabled={busy}
          autoComplete="off"
          containerClassName={busy ? "opacity-60 md:col-span-2" : "md:col-span-2"}
        />
        <Input
          id="playground-image-size"
          label={t("portal.playgroundSize")}
          value={size}
          onChange={(e) => setSize(e.target.value)}
          placeholder="1024x1024"
          disabled={busy}
          className="tabular-mono"
          containerClassName={busy ? "md:max-w-[160px] opacity-60" : "md:max-w-[160px]"}
        />
        <div className="flex flex-wrap items-end gap-2">
          <Button
            variant="primary"
            loading={busy}
            disabled={busy}
            onClick={() => void generate()}
            data-testid="playground-generate"
          >
            {busy ? null : <ImageIcon className="h-3.5 w-3.5" />}
            <span>{busy ? t("portal.playgroundGenerating") : t("portal.playgroundGenerate")}</span>
          </Button>
          <Button
            variant="secondary"
            disabled={!busy}
            onClick={() => abortRef.current?.abort()}
            data-testid="playground-image-stop"
          >
            <Square className="h-3.5 w-3.5" />
            <span>{t("portal.playgroundStop")}</span>
          </Button>
        </div>
      </div>

      {errorMsg ? (
        <div
          role="alert"
          className="rounded-control border border-danger-border bg-danger-bg px-3.5 py-2.5 text-[14px] text-danger"
        >
          {errorMsg}
        </div>
      ) : null}

      {results.length > 0 ? (
        <div data-testid="playground-image-results" className="grid grid-cols-1 gap-4 md:grid-cols-2">
          {results.map((item, idx) => {
            const src = item.url || (item.b64_json ? `data:image/png;base64,${item.b64_json}` : "");
            if (!src) return null;
            return (
              <Panel key={`${src.slice(0, 24)}-${idx}`} className="space-y-3 p-5">
                <img
                  src={src}
                  alt={`${t("portal.generatedOutput")} ${idx + 1}`}
                  className="w-full rounded-control border border-hairline bg-canvas object-contain"
                />
                {item.url ? (
                  <a href={item.url} target="_blank" rel="noreferrer" className="block truncate text-[12px] text-accent hover:underline tabular-mono">
                    {item.url}
                  </a>
                ) : null}
              </Panel>
            );
          })}
        </div>
      ) : null}
    </div>
  );
}
