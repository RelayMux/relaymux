import { useReferenceMoney } from "@/lib/display-currency-context";
import { Calculator } from "lucide-react";
import { type FormEvent, useRef, useState } from "react";
import { Badge, Button, Input, Panel, PanelHeader } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { adminEnumLabel } from "./adminEnums";
import { useAdminText } from "./i18n";
import type { PriceSimulationResponse } from "./types";

export function PriceSimulatorPanel({
  modelId,
  modality = "llm",
  onClose,
}: {
  modelId: string;
  modality?: string;
  onClose: () => void;
}) {
  const ta = useAdminText();
  const referenceMoney = useReferenceMoney();
  const [inTok, setInTok] = useState(modality === "llm" || modality === "embedding" ? "10000" : "0");
  const [outTok, setOutTok] = useState(modality === "llm" ? "2000" : modality === "video" ? "108000" : modality === "image" ? "1200" : "0");
  const [cacheRead, setCacheRead] = useState("0");
  const [cacheWrite, setCacheWrite] = useState("0");
  const [calls, setCalls] = useState("1");
  const [videoSec, setVideoSec] = useState("5");
  const [images, setImages] = useState("1");
  const [audioSec, setAudioSec] = useState("10");
  const [characters, setCharacters] = useState("1000");
  const [optionsJSON, setOptionsJSON] = useState("");
  const [result, setResult] = useState<PriceSimulationResponse | null>(null);
  const [errMsg, setErrMsg] = useState("");
  const [busy, setBusy] = useState(false);
  const busyRef = useRef(false);

  async function handleRun(e: FormEvent) {
    e.preventDefault();
    if (busyRef.current) return;
    setErrMsg("");
    busyRef.current = true;
    setBusy(true);
    try {
      const usage: Record<string, number> = {
        input_tokens: Number(inTok || 0),
        output_tokens: Number(outTok || 0),
        cache_read_tokens: Number(cacheRead || 0),
        cache_write_tokens: Number(cacheWrite || 0),
        calls: Number(calls || 1),
      };
      if (modality === "video") usage.output_video_ms = Math.round(Number(videoSec || 0) * 1000);
      if (modality === "image") usage.images = Math.round(Number(images || 0));
      if (modality === "audio") {
        usage.audio_ms = Math.round(Number(audioSec || 0) * 1000);
        usage.characters = Math.round(Number(characters || 0));
      }
      let options: Record<string, string> | undefined;
      if (optionsJSON.trim()) {
        options = JSON.parse(optionsJSON.trim()) as Record<string, string>;
      }
      const res = await apiRequest<PriceSimulationResponse>(
        `/api/v1/admin/models/${encodeURIComponent(modelId)}/simulate`,
        {
          method: "POST",
          body: { usage, ...(options ? { options } : {}) },
        },
      );
      setResult(res);
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("simFailed"));
    } finally {
      busyRef.current = false;
      setBusy(false);
    }
  }

  const currency = result?.base_currency || "";

  return (
    <Panel data-testid="price-simulator-panel">
      <PanelHeader
        title={
          <span className="inline-flex items-center gap-2">
            <Calculator className="h-4 w-4 text-primary" />
            <span>{ta("simTitle").replace("{model}", modelId)}</span>
          </span>
        }
        action={
          <Button size="sm" variant="ghost" onClick={onClose}>
            {ta("close")}
          </Button>
        }
      />
      <div className="p-4 md:p-5">
        {errMsg ? (
          <div role="alert" className="mb-3 rounded-md bg-negative-bg px-3 py-1.5 text-[14px] text-negative-fg">
            {errMsg}
          </div>
        ) : null}

        <form onSubmit={handleRun} className="space-y-4">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
            {modality === "video" ? (
              <Input label={ta("simVideoSeconds")} type="number" min="0" value={videoSec} onChange={(e) => setVideoSec(e.target.value)} className="tabular-mono" />
            ) : null}
            {modality === "image" ? (
              <Input label={ta("simImages")} type="number" min="0" value={images} onChange={(e) => setImages(e.target.value)} className="tabular-mono" />
            ) : null}
            {modality === "audio" ? (
              <>
                <Input label={ta("simAudioSeconds")} type="number" min="0" value={audioSec} onChange={(e) => setAudioSec(e.target.value)} className="tabular-mono" />
                <Input label={ta("simCharacters")} type="number" min="0" value={characters} onChange={(e) => setCharacters(e.target.value)} className="tabular-mono" />
              </>
            ) : null}
            <Input label={ta("simInputTokens")} type="number" min="0" value={inTok} onChange={(e) => setInTok(e.target.value)} className="tabular-mono" />
            <Input label={ta("simOutputTokens")} type="number" min="0" value={outTok} onChange={(e) => setOutTok(e.target.value)} className="tabular-mono" />
            {modality === "llm" ? (
              <>
                <Input label={ta("simCacheRead")} type="number" min="0" value={cacheRead} onChange={(e) => setCacheRead(e.target.value)} className="tabular-mono" />
                <Input label={ta("simCacheWrite")} type="number" min="0" value={cacheWrite} onChange={(e) => setCacheWrite(e.target.value)} className="tabular-mono" />
              </>
            ) : null}
            <Input label={ta("simCalls")} type="number" min="1" value={calls} onChange={(e) => setCalls(e.target.value)} className="tabular-mono" />
            <Input
              label={ta("simOptionsJson")}
              value={optionsJSON}
              onChange={(e) => setOptionsJSON(e.target.value)}
              placeholder={modality === "video" ? '{"resolution":"720p"}' : modality === "image" ? '{"image_size":"2K"}' : '{"quality":"hd"}'}
              className="tabular-mono"
            />
          </div>
          <div className="flex justify-end">
            <Button type="submit" variant="primary" size="sm" disabled={busy} data-testid="run-simulation-btn">
              {busy ? ta("simRunning") : ta("simRunBtn")}
            </Button>
          </div>
        </form>

        {result ? (
          <div className="mt-4 space-y-2 border-t border-border pt-4 text-[14px]" data-testid="simulation-result">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-fg-2">{ta("simRetailQuote").replace("{rev}", String(result.retail_revision))}</span>
              <span className="font-semibold text-fg tabular-mono">
                {referenceMoney(result.quote?.total_micro ?? 0, currency, 4)}
              </span>
            </div>
            {(result.routes ?? []).map((r) => (
              <div
                key={r.route_id}
                className="flex flex-wrap items-center justify-between gap-2 rounded-md bg-surface px-3 py-2.5"
              >
                <span className="break-all font-medium text-fg tabular-mono">{r.route_id}</span>
                <div className="flex flex-wrap items-center gap-3">
                  {r.simulation ? (
                    <>
                      <span className="text-fg-2">
                        {ta("simCost").replace("{amount}", referenceMoney(r.simulation.cost.total_micro, currency, 4))}
                      </span>
                      <span className={r.simulation.profit_micro >= 0 ? "text-positive-fg" : "text-negative-fg"}>
                        {ta("simProfit").replace("{amount}", referenceMoney(r.simulation.profit_micro, currency, 4))}
                      </span>
                    </>
                  ) : null}
                  <Badge tone={r.status === "ok" ? "healthy" : r.override ? "warning" : "danger"}>
                    {adminEnumLabel(ta, r.status)}
                  </Badge>
                </div>
              </div>
            ))}
          </div>
        ) : null}
      </div>
    </Panel>
  );
}
