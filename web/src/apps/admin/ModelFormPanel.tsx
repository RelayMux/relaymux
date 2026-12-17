import { type FormEvent, useEffect, useRef, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { adminEnumLabel } from "./adminEnums";
import { useAdminCatalogText } from "./catalogText";
import { useAdminText } from "./i18n";
import type { AdminModel } from "./types";

export function ModelFormPanel({
  open,
  initial,
  currency,
  onSaved,
  onClose,
}: {
  open: boolean;
  initial: AdminModel | null;
  currency: string;
  onSaved: (modelId: string) => Promise<void>;
  onClose: () => void;
}) {
  const ta = useAdminText();
  const tc = useAdminCatalogText();
  const busyRef = useRef(false);
  const [mId, setMId] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [modality, setModality] = useState("llm");
  const [accessMode, setAccessMode] = useState("public");
  const [strategy, setStrategy] = useState("failover");
  const [sticky, setSticky] = useState(true);
  const [billing, setBilling] = useState("per_token");
  const [inPrice, setInPrice] = useState("10");
  const [outPrice, setOutPrice] = useState("40");
  const [cacheRead, setCacheRead] = useState("0");
  const [cacheWrite, setCacheWrite] = useState("0");
  const [fixedPrice, setFixedPrice] = useState("1");
  const [minHold, setMinHold] = useState("0");
  const [sortOrder, setSortOrder] = useState("0");
  const [retailSpec, setRetailSpec] = useState("{}");
  const [visible, setVisible] = useState(true);
  const [enabled, setEnabled] = useState(true);
  const [errMsg, setErrMsg] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    setErrMsg("");
    if (!open) return;
    if (initial) {
      setMId(initial.id);
      setDisplayName(initial.display_name);
      setModality(initial.modality);
      setAccessMode(initial.access_mode);
      setStrategy(initial.routing_strategy);
      setSticky(initial.sticky_enabled);
      setBilling(initial.billing_mode);
      setInPrice(String((initial.input_micro_per_1m ?? 0) / 1_000_000));
      setOutPrice(String((initial.output_micro_per_1m ?? 0) / 1_000_000));
      setCacheRead(String((initial.cache_read_micro_per_1m ?? 0) / 1_000_000));
      setCacheWrite(String((initial.cache_write_micro_per_1m ?? 0) / 1_000_000));
      setFixedPrice(String((initial.fixed_micro ?? 0) / 1_000_000));
      setMinHold(String((initial.min_hold_micro ?? 0) / 1_000_000));
      setSortOrder(String(initial.sort_order ?? 0));
      setRetailSpec(initial.retail_spec_json || "{}");
      setVisible(initial.visible_in_storefront ?? true);
      setEnabled(initial.enabled ?? true);
      return;
    }
    setMId("");
    setDisplayName("");
    setModality("llm");
    setAccessMode("public");
    setStrategy("failover");
    setSticky(true);
    setBilling("per_token");
    setInPrice("10");
    setOutPrice("40");
    setCacheRead("0");
    setCacheWrite("0");
    setFixedPrice("1");
    setMinHold("0");
    setSortOrder("0");
    setRetailSpec("{}");
    setVisible(true);
    setEnabled(true);
  }, [open, initial]);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (busyRef.current) return;
    setErrMsg("");
    busyRef.current = true;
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
      busyRef.current = false;
      setBusy(false);
    }
  }

  const cur = currency || ta("currencyBase");
  const editTitle = initial
    ? ta("modelEditTitle").replace("{id}", initial.id).replace("{rev}", String(initial.retail_revision))
    : ta("modelCreateTitle");

  return (
    <Drawer
      open={open}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
      title={editTitle}
      subtitle={tc("catalogModelFormSubtitle")}
      className="max-w-[620px]"
      footer={
        <>
          <Button type="button" variant="ghost" onClick={onClose} disabled={busy}>
            {ta("cancel")}
          </Button>
          <Button type="submit" form="model-form" variant="primary" loading={busy} disabled={busy}>
            {ta("saveModelBtn")}
          </Button>
        </>
      }
    >
      {errMsg ? (
        <div role="alert" className="mb-3 rounded-control border border-danger-border bg-danger-subtle px-3 py-1.5 text-[12px] text-danger">
          {errMsg}
        </div>
      ) : null}
      <form id="model-form" onSubmit={handleSubmit} className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Input
          id="model-id"
          label={ta("modelIdLabel")}
          value={mId}
          onChange={(e) => setMId(e.target.value)}
          disabled={Boolean(initial)}
          placeholder="gpt-5.2"
          required
          className="tabular-mono"
        />
        <Input
          id="model-display-name"
          label={ta("displayNameLabel")}
          value={displayName}
          onChange={(e) => setDisplayName(e.target.value)}
          placeholder="GPT-5.2"
        />
        <div className="flex flex-col gap-1.5">
          <label htmlFor="model-modality" className="text-[12px] font-medium text-secondary">{ta("modalityLabel")}</label>
          <select
            id="model-modality"
            value={modality}
            onChange={(e) => setModality(e.target.value)}
            className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
          >
            <option value="llm">{ta("modalityLlm")}</option>
            <option value="image">{ta("modalityImageLabel")}</option>
            <option value="video">{ta("modalityVideoLabel")}</option>
            <option value="audio">{ta("modalityAudioLabel")}</option>
            <option value="embedding">{ta("modalityEmbeddingLabel")}</option>
          </select>
        </div>
        <div className="flex flex-col gap-1.5">
          <label htmlFor="model-access-mode" className="text-[12px] font-medium text-secondary">{ta("modelsMetricAccessMode")}</label>
          <select
            id="model-access-mode"
            value={accessMode}
            onChange={(e) => setAccessMode(e.target.value)}
            className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
          >
            <option value="public">{adminEnumLabel(ta, "public")}</option>
            <option value="whitelist_only">{ta("accessModeWhitelist")}</option>
          </select>
        </div>
        <div className="flex flex-col gap-1.5">
          <label htmlFor="model-routing-strategy" className="text-[12px] font-medium text-secondary">{ta("routingStrategyLabel")}</label>
          <select
            id="model-routing-strategy"
            value={strategy}
            onChange={(e) => setStrategy(e.target.value)}
            className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
          >
            <option value="failover">{adminEnumLabel(ta, "failover")}</option>
            <option value="weighted">{adminEnumLabel(ta, "weighted")}</option>
          </select>
        </div>
        <div className="flex flex-col gap-1.5">
          <label htmlFor="model-billing-mode" className="text-[12px] font-medium text-secondary">{ta("modelsMetricBillingMode")}</label>
          <select
            id="model-billing-mode"
            value={billing}
            onChange={(e) => setBilling(e.target.value)}
            className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
          >
            <option value="per_token">{adminEnumLabel(ta, "per_token")}</option>
            <option value="per_call">{adminEnumLabel(ta, "per_call")}</option>
            <option value="items">{ta("billingModeItems")}</option>
          </select>
        </div>

        {billing === "per_call" ? (
          <Input
            id="model-fixed-price"
            label={ta("fixedPriceLabel").replace("{cur}", cur)}
            value={fixedPrice}
            onChange={(e) => setFixedPrice(e.target.value)}
            className="tabular-mono"
          />
        ) : billing === "items" ? (
          <div className="flex flex-col gap-1.5 sm:col-span-2">
            <label htmlFor="model-retail-spec" className="text-[12px] font-medium text-secondary">{ta("retailBookJsonLabel")}</label>
            <textarea
              id="model-retail-spec"
              rows={3}
              value={retailSpec}
              onChange={(e) => setRetailSpec(e.target.value)}
              className="rounded-control border border-hairline bg-panel p-2.5 text-[14px] text-primary tabular-mono"
            />
          </div>
        ) : (
          <>
            <Input
              id="model-input-price"
              label={ta("inputPriceLabel").replace("{cur}", cur)}
              value={inPrice}
              onChange={(e) => setInPrice(e.target.value)}
              className="tabular-mono"
            />
            <Input
              id="model-output-price"
              label={ta("outputPriceLabel").replace("{cur}", cur)}
              value={outPrice}
              onChange={(e) => setOutPrice(e.target.value)}
              className="tabular-mono"
            />
            <Input
              id="model-cache-read-price"
              label={ta("cacheReadPriceLabel").replace("{cur}", cur)}
              value={cacheRead}
              onChange={(e) => setCacheRead(e.target.value)}
              className="tabular-mono"
            />
            <Input
              id="model-cache-write-price"
              label={ta("cacheWritePriceLabel").replace("{cur}", cur)}
              value={cacheWrite}
              onChange={(e) => setCacheWrite(e.target.value)}
              className="tabular-mono"
            />
          </>
        )}

        <Input
          id="model-min-hold"
          label={`${ta("minHold")} (${cur})`}
          value={minHold}
          onChange={(e) => setMinHold(e.target.value)}
          className="tabular-mono"
        />
        <Input
          id="model-sort-order"
          label={ta("sortOrder")}
          type="number"
          value={sortOrder}
          onChange={(e) => setSortOrder(e.target.value)}
          className="tabular-mono"
        />

        <div className="flex flex-wrap items-center gap-6 text-[14px] text-secondary sm:col-span-2">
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
      </form>
    </Drawer>
  );
}
