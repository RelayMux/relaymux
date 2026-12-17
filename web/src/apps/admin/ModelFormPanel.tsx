import { type FormEvent, useState } from "react";
import { Button, Input, Panel } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { adminEnumLabel } from "./adminEnums";
import { useAdminText } from "./i18n";
import type { AdminModel } from "./types";

export function ModelFormPanel({
  initial,
  currency,
  onSaved,
  onClose,
}: {
  initial: AdminModel | null;
  currency: string;
  onSaved: (modelId: string) => Promise<void>;
  onClose: () => void;
}) {
  const ta = useAdminText();
  const [mId, setMId] = useState(initial?.id ?? "");
  const [displayName, setDisplayName] = useState(initial?.display_name ?? "");
  const [modality, setModality] = useState(initial?.modality ?? "llm");
  const [accessMode, setAccessMode] = useState(initial?.access_mode ?? "public");
  const [strategy, setStrategy] = useState(initial?.routing_strategy ?? "failover");
  const [sticky, setSticky] = useState(initial?.sticky_enabled ?? true);
  const [billing, setBilling] = useState(initial?.billing_mode ?? "per_token");
  const [inPrice, setInPrice] = useState(String((initial?.input_micro_per_1m ?? 10_000_000) / 1_000_000));
  const [outPrice, setOutPrice] = useState(String((initial?.output_micro_per_1m ?? 40_000_000) / 1_000_000));
  const [cacheRead, setCacheRead] = useState(String((initial?.cache_read_micro_per_1m ?? 0) / 1_000_000));
  const [cacheWrite, setCacheWrite] = useState(String((initial?.cache_write_micro_per_1m ?? 0) / 1_000_000));
  const [fixedPrice, setFixedPrice] = useState(String((initial?.fixed_micro ?? 1_000_000) / 1_000_000));
  const [minHold, setMinHold] = useState(String((initial?.min_hold_micro ?? 0) / 1_000_000));
  const [sortOrder, setSortOrder] = useState(String(initial?.sort_order ?? 0));
  const [retailSpec, setRetailSpec] = useState(initial?.retail_spec_json || "{}");
  const [visible, setVisible] = useState(initial?.visible_in_storefront ?? true);
  const [enabled, setEnabled] = useState(initial?.enabled ?? true);
  const [errMsg, setErrMsg] = useState("");
  const [busy, setBusy] = useState(false);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setErrMsg("");
    setBusy(true);
    try {
      const id = mId.trim();
      await apiRequest<AdminModel>(initial ? `/api/v1/admin/models/${encodeURIComponent(id)}` : "/api/v1/admin/models", {
        method: initial ? "PUT" : "POST",
        body: {
          id,
          display_name: displayName.trim() || id,
          modality,
          access_mode: accessMode,
          routing_strategy: strategy,
          sticky_enabled: sticky,
          sticky_ttl_sec: initial?.sticky_ttl_sec ?? 1800,
          billing_mode: billing,
          input_micro_per_1m: Math.round(Number(inPrice || 0) * 1_000_000),
          output_micro_per_1m: Math.round(Number(outPrice || 0) * 1_000_000),
          cache_read_micro_per_1m: Math.round(Number(cacheRead || 0) * 1_000_000),
          cache_write_micro_per_1m: Math.round(Number(cacheWrite || 0) * 1_000_000),
          fixed_micro: Math.round(Number(fixedPrice || 0) * 1_000_000),
          min_hold_micro: Math.round(Number(minHold || 0) * 1_000_000),
          sort_order: Number(sortOrder || 0),
          retail_revision: initial?.retail_revision ?? 0,
          retail_spec_json: retailSpec.trim() || "{}",
          visible_in_storefront: visible,
          enabled,
        },
      });
      await onSaved(id);
    } catch (err) {
      setErrMsg(err instanceof ApiError ? `${err.code}: ${err.message}` : ta("modelSaveFailed"));
    } finally {
      setBusy(false);
    }
  }

  const cur = currency || ta("currencyBase");
  const editTitle = initial
    ? ta("modelEditTitle").replace("{id}", initial.id).replace("{rev}", String(initial.retail_revision))
    : ta("modelCreateTitle");

  return (
    <Panel className="p-5">
      <h2 className="text-[16px] font-semibold text-primary">{editTitle}</h2>
      {errMsg ? (
        <div role="alert" className="mt-2 rounded-control border border-danger-border bg-danger-subtle px-3 py-1.5 text-[12px] text-danger">
          {errMsg}
        </div>
      ) : null}
      <form onSubmit={handleSubmit} className="mt-3 grid grid-cols-1 gap-3 md:grid-cols-3">
        <Input
          label={ta("modelIdLabel")}
          value={mId}
          onChange={(e) => setMId(e.target.value)}
          disabled={Boolean(initial)}
          placeholder="gpt-5.2"
          required
          className="tabular-mono"
        />
        <Input
          label={ta("displayNameLabel")}
          value={displayName}
          onChange={(e) => setDisplayName(e.target.value)}
          placeholder="GPT-5.2"
        />
        <div className="flex flex-col gap-1.5">
          <label className="text-[12px] font-medium text-secondary">{ta("modalityLabel")}</label>
          <select value={modality} onChange={(e) => setModality(e.target.value)} className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary">
            <option value="llm">{ta("modalityLlm")}</option>
            <option value="image">{ta("modalityImageLabel")}</option>
            <option value="video">{ta("modalityVideoLabel")}</option>
            <option value="audio">{ta("modalityAudioLabel")}</option>
            <option value="embedding">{ta("modalityEmbeddingLabel")}</option>
          </select>
        </div>

        <div className="flex flex-col gap-1.5">
          <label className="text-[12px] font-medium text-secondary">{ta("modelsMetricAccessMode")}</label>
          <select value={accessMode} onChange={(e) => setAccessMode(e.target.value)} className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary">
            <option value="public">{adminEnumLabel(ta, "public")}</option>
            <option value="whitelist_only">{ta("accessModeWhitelist")}</option>
          </select>
        </div>
        <div className="flex flex-col gap-1.5">
          <label className="text-[12px] font-medium text-secondary">{ta("routingStrategyLabel")}</label>
          <select value={strategy} onChange={(e) => setStrategy(e.target.value)} className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary">
            <option value="failover">{adminEnumLabel(ta, "failover")}</option>
            <option value="weighted">{adminEnumLabel(ta, "weighted")}</option>
          </select>
        </div>
        <div className="flex flex-col gap-1.5">
          <label className="text-[12px] font-medium text-secondary">{ta("modelsMetricBillingMode")}</label>
          <select value={billing} onChange={(e) => setBilling(e.target.value)} className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary">
            <option value="per_token">{adminEnumLabel(ta, "per_token")}</option>
            <option value="per_call">{adminEnumLabel(ta, "per_call")}</option>
            <option value="items">{ta("billingModeItems")}</option>
          </select>
        </div>

        {billing === "per_call" ? (
          <Input label={ta("fixedPriceLabel").replace("{cur}", cur)} value={fixedPrice} onChange={(e) => setFixedPrice(e.target.value)} className="tabular-mono" />
        ) : billing === "items" ? (
          <div className="md:col-span-3 flex flex-col gap-1.5">
            <label className="text-[12px] font-medium text-secondary">{ta("retailBookJsonLabel")}</label>
            <textarea
              rows={3}
              value={retailSpec}
              onChange={(e) => setRetailSpec(e.target.value)}
              className="rounded-control border border-hairline bg-panel p-2.5 text-[14px] text-primary tabular-mono"
            />
          </div>
        ) : (
          <>
            <Input label={ta("inputPriceLabel").replace("{cur}", cur)} value={inPrice} onChange={(e) => setInPrice(e.target.value)} className="tabular-mono" />
            <Input label={ta("outputPriceLabel").replace("{cur}", cur)} value={outPrice} onChange={(e) => setOutPrice(e.target.value)} className="tabular-mono" />
            <Input label={ta("cacheReadPriceLabel").replace("{cur}", cur)} value={cacheRead} onChange={(e) => setCacheRead(e.target.value)} className="tabular-mono" />
            <Input label={ta("cacheWritePriceLabel").replace("{cur}", cur)} value={cacheWrite} onChange={(e) => setCacheWrite(e.target.value)} className="tabular-mono" />
          </>
        )}

        <Input
          label={`${ta("minHold")} (${cur})`}
          value={minHold}
          onChange={(e) => setMinHold(e.target.value)}
          className="tabular-mono"
        />
        <Input
          label={ta("sortOrder")}
          type="number"
          value={sortOrder}
          onChange={(e) => setSortOrder(e.target.value)}
          className="tabular-mono"
        />

        <div className="md:col-span-3 flex flex-wrap items-center gap-6 text-[14px] text-secondary">
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={sticky} onChange={(e) => setSticky(e.target.checked)} />
            <span>{ta("stickyCacheAffinity")}</span>
          </label>
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={visible} onChange={(e) => setVisible(e.target.checked)} />
            <span>{ta("visibleInStorefront")}</span>
          </label>
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
            <span>{ta("enabledLabel")}</span>
          </label>
        </div>

        <div className="md:col-span-3 flex justify-end gap-2">
          <Button type="button" variant="ghost" onClick={onClose}>{ta("cancel")}</Button>
          <Button type="submit" variant="primary" disabled={busy}>
            {busy ? ta("saving") : ta("saveModelBtn")}
          </Button>
        </div>
      </form>
    </Panel>
  );
}
