import { Calculator } from "lucide-react";
import { type FormEvent, useRef, useState } from "react";
import { Badge, Button, Input, Panel } from "@/components/ui";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { adminEnumLabel } from "./adminEnums";
import { useAdminText } from "./i18n";
import type { PriceSimulationResponse } from "./types";

export function PriceSimulatorPanel({
  modelId,
  onClose,
}: {
  modelId: string;
  onClose: () => void;
}) {
  const ta = useAdminText();
  const [inTok, setInTok] = useState("10000");
  const [outTok, setOutTok] = useState("2000");
  const [cacheRead, setCacheRead] = useState("0");
  const [cacheWrite, setCacheWrite] = useState("0");
  const [calls, setCalls] = useState("1");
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
    <Panel className="p-5" data-testid="price-simulator-panel">
      <div className="flex items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <Calculator className="h-4 w-4 text-accent" />
          <h2 className="text-[16px] font-semibold text-primary">{ta("simTitle").replace("{model}", modelId)}</h2>
        </div>
        <Button variant="ghost" onClick={onClose}>{ta("close")}</Button>
      </div>

      {errMsg ? (
        <div role="alert" className="mt-2 rounded-control border border-danger-border bg-danger-subtle px-3 py-1.5 text-[14px] text-danger">
          {errMsg}
        </div>
      ) : null}

      <form onSubmit={handleRun} className="mt-3 grid grid-cols-2 gap-3 md:grid-cols-6">
        <Input label={ta("simInputTokens")} type="number" min="0" value={inTok} onChange={(e) => setInTok(e.target.value)} className="tabular-mono" />
        <Input label={ta("simOutputTokens")} type="number" min="0" value={outTok} onChange={(e) => setOutTok(e.target.value)} className="tabular-mono" />
        <Input label={ta("simCacheRead")} type="number" min="0" value={cacheRead} onChange={(e) => setCacheRead(e.target.value)} className="tabular-mono" />
        <Input label={ta("simCacheWrite")} type="number" min="0" value={cacheWrite} onChange={(e) => setCacheWrite(e.target.value)} className="tabular-mono" />
        <Input label={ta("simCalls")} type="number" min="1" value={calls} onChange={(e) => setCalls(e.target.value)} className="tabular-mono" />
        <Input label={ta("simOptionsJson")} value={optionsJSON} onChange={(e) => setOptionsJSON(e.target.value)} placeholder='{"quality":"hd"}' className="tabular-mono" />
        <div className="col-span-2 md:col-span-6 flex justify-end">
          <Button type="submit" variant="primary" size="sm" disabled={busy} data-testid="run-simulation-btn">
            {busy ? ta("simRunning") : ta("simRunBtn")}
          </Button>
        </div>
      </form>

      {result ? (
        <div className="mt-4 space-y-2 border-t border-hairline pt-3 text-[14px]" data-testid="simulation-result">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-secondary">{ta("simRetailQuote").replace("{rev}", String(result.retail_revision))}</span>
            <span className="font-semibold text-primary tabular-mono">
              {formatMicroAmount(result.quote?.total_micro ?? 0, currency, 4)}
            </span>
          </div>
          {(result.routes ?? []).map((r) => (
            <div
              key={r.route_id}
              className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-hairline bg-canvas px-3 py-2"
            >
              <span className="font-medium text-primary tabular-mono">{r.route_id}</span>
              <div className="flex items-center gap-3">
                {r.simulation ? (
                  <>
                    <span className="text-secondary">
                      {ta("simCost").replace("{amount}", formatMicroAmount(r.simulation.cost.total_micro, currency, 4))}
                    </span>
                    <span className={r.simulation.profit_micro >= 0 ? "text-healthy" : "text-danger"}>
                      {ta("simProfit").replace("{amount}", formatMicroAmount(r.simulation.profit_micro, currency, 4))}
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
    </Panel>
  );
}
