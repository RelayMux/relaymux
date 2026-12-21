import { Plus, Trash2 } from "lucide-react";
import { type FormEvent, useEffect, useRef, useState } from "react";
import { Accordion, Button, Drawer, Input } from "@/components/ui";
import { Checkbox, Select, SelectOption, TextArea } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { adminEnumLabel } from "./adminEnums";
import { useAdminCatalogText } from "./catalogText";
import { useAdminText, type AdminMessageKey } from "./i18n";
import {
  buildRetailPayload,
  buildRetailSpecJSON,
  defaultRetailMode,
  defaultSpecKeyForModality,
  parseRawRetailSpec,
  parseRetailPricingForm,
  retailModesForModality,
  type RetailFormMode,
  type RetailPricingForm,
  type RetailSpecDimension,
} from "./retailSpecForm";
import type { AdminModel } from "./types";

const MODE_LABELS: Record<RetailFormMode, AdminMessageKey> = {
  per_token: "billingPerToken",
  per_call: "billingPerCall",
  per_second: "billingModePerSecond",
  per_image: "billingModePerImage",
  per_1k_chars: "billingModePer1KChars",
  items_advanced: "billingModeAdvancedJson",
};

const DIM_LABELS: Record<RetailSpecDimension, AdminMessageKey> = {
  resolution: "retailSpecDimResolution",
  image_size: "retailSpecDimImageSize",
  quality: "retailSpecDimQuality",
  size: "retailSpecDimSize",
};

function unitPriceLabelKey(modality: string, mode: RetailFormMode): AdminMessageKey {
  if (mode === "per_second") {
    return modality === "audio" ? "retailPricePerAudioSecond" : "retailPricePerVideoSecond";
  }
  if (mode === "per_image") return "retailPricePerImage";
  return "retailPricePer1KChars";
}

function defaultTiersFor(modality: string, dim: RetailSpecDimension) {
  if (modality === "video" || dim === "resolution") {
    return [
      { value: "480p", price: "0.25" },
      { value: "720p", price: "0.45" },
      { value: "1080p", price: "0.95" },
    ];
  }
  if (dim === "image_size") {
    return [
      { value: "1K", price: "0.20" },
      { value: "2K", price: "0.35" },
      { value: "4K", price: "0.70" },
    ];
  }
  if (dim === "quality") {
    return [
      { value: "standard", price: "0.28" },
      { value: "hd", price: "0.56" },
    ];
  }
  return [
    { value: "1024x1024", price: "0.28" },
    { value: "1536x1024", price: "0.42" },
  ];
}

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
  const [pricing, setPricing] = useState<RetailPricingForm>(() => parseRetailPricingForm(null, "llm"));
  const [advancedOnOpen, setAdvancedOnOpen] = useState(false);
  const [minHold, setMinHold] = useState("0");
  const [sortOrder, setSortOrder] = useState("0");
  const [visible, setVisible] = useState(true);
  const [enabled, setEnabled] = useState(true);
  const [errMsg, setErrMsg] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    setErrMsg("");
    if (!open) return;
    if (initial) {
      const parsed = parseRetailPricingForm(initial);
      setMId(initial.id);
      setDisplayName(initial.display_name);
      setModality(initial.modality);
      setAccessMode(initial.access_mode);
      setStrategy(initial.routing_strategy);
      setSticky(initial.sticky_enabled);
      setPricing(parsed);
      setAdvancedOnOpen(parsed.isAdvanced);
      setMinHold(String((initial.min_hold_micro ?? 0) / 1_000_000));
      setSortOrder(String(initial.sort_order ?? 0));
      setVisible(initial.visible_in_storefront ?? true);
      setEnabled(initial.enabled ?? true);
      return;
    }
    const fresh = parseRetailPricingForm(null, "llm");
    setMId("");
    setDisplayName("");
    setModality("llm");
    setAccessMode("public");
    setStrategy("failover");
    setSticky(true);
    setPricing(fresh);
    setAdvancedOnOpen(false);
    setMinHold("0");
    setSortOrder("0");
    setVisible(true);
    setEnabled(true);
  }, [open, initial]);

  function updatePricing(patch: Partial<RetailPricingForm>) {
    setPricing((prev) => {
      const next: RetailPricingForm = { ...prev, ...patch };
      if (next.mode !== "items_advanced" && !next.isAdvanced) {
        const built = buildRetailSpecJSON(next);
        next.rawSpecJSON = built || next.rawSpecJSON;
      }
      return next;
    });
  }

  function handleModalityChange(nextModality: string) {
    setModality(nextModality);
    setPricing((prev) => {
      const modes = retailModesForModality(nextModality);
      const nextMode = !initial
        ? defaultRetailMode(nextModality)
        : modes.includes(prev.mode) ? prev.mode : defaultRetailMode(nextModality);
      const next: RetailPricingForm = {
        ...prev,
        modality: nextModality,
        mode: nextMode,
        specKey: defaultSpecKeyForModality(nextModality),
        isAdvanced: nextMode === "items_advanced",
      };
      next.rawSpecJSON = buildRetailSpecJSON(next) || "{}";
      return next;
    });
  }

  function handleModeChange(nextMode: RetailFormMode) {
    setPricing((prev) => {
      const isAdv = nextMode === "items_advanced";
      const next: RetailPricingForm = { ...prev, mode: nextMode, isAdvanced: isAdv };
      if (!isAdv) next.rawSpecJSON = buildRetailSpecJSON(next) || "{}";
      return next;
    });
    if (nextMode === "items_advanced") setAdvancedOnOpen(true);
  }

  function handleTierToggle(checked: boolean) {
    setPricing((prev) => {
      const tiers = checked && prev.tiers.length === 0
        ? defaultTiersFor(prev.modality, prev.specKey)
        : prev.tiers;
      const next: RetailPricingForm = { ...prev, tiered: checked, tiers, isAdvanced: false };
      next.rawSpecJSON = buildRetailSpecJSON(next) || prev.rawSpecJSON;
      return next;
    });
  }

  function applySpecPreset(specKey: RetailSpecDimension, tiers: Array<{ value: string; price: string }>) {
    updatePricing({ tiered: true, specKey, tiers, isAdvanced: false });
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (busyRef.current) return;
    const payload = buildRetailPayload(pricing);
    if (!payload) {
      setErrMsg(ta("retailSpecInvalid"));
      return;
    }
    setErrMsg("");
    busyRef.current = true;
    setBusy(true);
    try {
      const id = mId.trim();
      await apiRequest<AdminModel>(
        initial ? `/api/v1/admin/models/${encodeURIComponent(id)}` : "/api/v1/admin/models",
        {
          method: initial ? "PUT" : "POST",
          body: {
            id,
            display_name: displayName.trim() || id,
            modality,
            access_mode: accessMode,
            routing_strategy: strategy,
            sticky_enabled: sticky,
            sticky_ttl_sec: initial?.sticky_ttl_sec ?? 1800,
            ...payload,
            min_hold_micro: Math.round(Number(minHold || 0) * 1_000_000),
            sort_order: Number(sortOrder || 0),
            retail_revision: initial?.retail_revision ?? 0,
            visible_in_storefront: visible,
            enabled,
          },
        },
      );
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
  const isUnitMode = pricing.mode === "per_second" || pricing.mode === "per_image" || pricing.mode === "per_1k_chars";
  const supportsTiers = pricing.mode === "per_second" || pricing.mode === "per_image";

  return (
    <Drawer
      open={open}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
      title={editTitle}
      subtitle={tc("catalogModelFormSubtitle")}
      className="max-w-[660px]"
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
        <div role="alert" className="mb-3 rounded-arco-medium bg-arco-danger-light-1 px-3 py-1.5 text-[12px] text-arco-danger-6">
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
        <Select id="model-modality" label={ta("modalityLabel")} value={modality} onChange={handleModalityChange}>
          <SelectOption value="llm">{ta("modalityLlm")}</SelectOption>
          <SelectOption value="image">{ta("modalityImageLabel")}</SelectOption>
          <SelectOption value="video">{ta("modalityVideoLabel")}</SelectOption>
          <SelectOption value="audio">{ta("modalityAudioLabel")}</SelectOption>
          <SelectOption value="embedding">{ta("modalityEmbeddingLabel")}</SelectOption>
          <SelectOption value="rerank">{ta("modalityRerankLabel")}</SelectOption>
        </Select>
        <Select
          id="model-access-mode"
          label={ta("modelsMetricAccessMode")}
          value={accessMode}
          onChange={setAccessMode}
        >
          <SelectOption value="public">{adminEnumLabel(ta, "public")}</SelectOption>
          <SelectOption value="whitelist_only">{ta("accessModeWhitelist")}</SelectOption>
        </Select>
        <Select
          id="model-routing-strategy"
          label={ta("routingStrategyLabel")}
          value={strategy}
          onChange={setStrategy}
        >
          <SelectOption value="failover">{adminEnumLabel(ta, "failover")}</SelectOption>
          <SelectOption value="weighted">{adminEnumLabel(ta, "weighted")}</SelectOption>
        </Select>
        <Select
          id="model-billing-mode"
          label={ta("modelsMetricBillingMode")}
          value={pricing.mode}
          onChange={(v) => handleModeChange(v as RetailFormMode)}
        >
          {retailModesForModality(modality).map((m) => (
            <SelectOption key={m} value={m}>
              {ta(MODE_LABELS[m])}
            </SelectOption>
          ))}
        </Select>

        {pricing.mode === "per_call" ? (
          <Input
            id="model-fixed-price"
            label={ta("fixedPriceLabel").replace("{cur}", cur)}
            inputMode="decimal"
            value={pricing.fixedPrice}
            onChange={(e) => updatePricing({ fixedPrice: e.target.value })}
            className="tabular-mono"
          />
        ) : pricing.mode === "per_token" ? (
          <>
            <Input
              id="model-input-price"
              label={ta("inputPriceLabel").replace("{cur}", cur)}
              inputMode="decimal"
              value={pricing.inputPrice}
              onChange={(e) => updatePricing({ inputPrice: e.target.value })}
              className="tabular-mono"
            />
            {modality !== "embedding" ? (
              <>
                <Input
                  id="model-output-price"
                  label={ta("outputPriceLabel").replace("{cur}", cur)}
                  inputMode="decimal"
                  value={pricing.outputPrice}
                  onChange={(e) => updatePricing({ outputPrice: e.target.value })}
                  className="tabular-mono"
                />
                <Input
                  id="model-cache-read-price"
                  label={ta("cacheReadPriceLabel").replace("{cur}", cur)}
                  inputMode="decimal"
                  value={pricing.cacheReadPrice}
                  onChange={(e) => updatePricing({ cacheReadPrice: e.target.value })}
                  className="tabular-mono"
                />
                <Input
                  id="model-cache-write-price"
                  label={ta("cacheWritePriceLabel").replace("{cur}", cur)}
                  inputMode="decimal"
                  value={pricing.cacheWritePrice}
                  onChange={(e) => updatePricing({ cacheWritePrice: e.target.value })}
                  className="tabular-mono"
                />
              </>
            ) : null}
          </>
        ) : isUnitMode ? (
          <section className="space-y-3 rounded-arco-medium bg-arco-fill-1 p-4 sm:col-span-2">
            {!pricing.tiered ? (
              <Input
                id="model-unit-price"
                label={ta(unitPriceLabelKey(modality, pricing.mode)).replace("{cur}", cur)}
                inputMode="decimal"
                value={pricing.unitPrice}
                onChange={(e) => updatePricing({ unitPrice: e.target.value })}
                className="tabular-mono"
              />
            ) : null}
            {supportsTiers ? (
              <Checkbox checked={pricing.tiered} onChange={(e) => handleTierToggle(e.target.checked)}>
                {ta("retailSpecTiersToggle")}
              </Checkbox>
            ) : null}
            {pricing.tiered && supportsTiers ? (
              <div className="space-y-3">
                <div className="flex flex-wrap items-end justify-between gap-2">
                  <div className="min-w-[180px] flex-1">
                    <Select
                      id="model-spec-dimension"
                      label={ta("retailSpecDimensionLabel")}
                      value={pricing.specKey}
                      onChange={(v) => updatePricing({ specKey: v as RetailSpecDimension })}
                    >
                      {(["resolution", "image_size", "quality", "size"] as const).map((dim) => (
                        <SelectOption key={dim} value={dim}>
                          {ta(DIM_LABELS[dim])}
                        </SelectOption>
                      ))}
                    </Select>
                  </div>
                  <div className="flex flex-wrap gap-1.5">
                    {modality === "video" ? (
                      <Button
                        type="button"
                        size="sm"
                        variant="secondary"
                        onClick={() => applySpecPreset("resolution", defaultTiersFor("video", "resolution"))}
                      >
                        {ta("retailSpecPresetVideoRes")}
                      </Button>
                    ) : null}
                    {modality === "image" ? (
                      <>
                        <Button
                          type="button"
                          size="sm"
                          variant="secondary"
                          onClick={() => applySpecPreset("image_size", defaultTiersFor("image", "image_size"))}
                        >
                          {ta("retailSpecPresetImageSize")}
                        </Button>
                        <Button
                          type="button"
                          size="sm"
                          variant="secondary"
                          onClick={() => applySpecPreset("quality", defaultTiersFor("image", "quality"))}
                        >
                          {ta("retailSpecPresetQuality")}
                        </Button>
                      </>
                    ) : null}
                  </div>
                </div>
                <div className="space-y-2">
                  {pricing.tiers.map((tier, idx) => (
                    <div key={idx} className="grid grid-cols-[1fr_1fr_auto] items-end gap-2">
                      <Input
                        id={`model-tier-val-${idx}`}
                        label={idx === 0 ? ta("retailSpecValueCol") : undefined}
                        value={tier.value}
                        placeholder={modality === "video" ? "720p" : "1K"}
                        onChange={(e) => {
                          const next = pricing.tiers.map((t, i) =>
                            i === idx ? { ...t, value: e.target.value } : t,
                          );
                          updatePricing({ tiers: next });
                        }}
                        className="tabular-mono"
                      />
                      <Input
                        id={`model-tier-price-${idx}`}
                        label={idx === 0 ? ta("retailSpecPriceCol").replace("{cur}", cur) : undefined}
                        inputMode="decimal"
                        value={tier.price}
                        placeholder="0.45"
                        onChange={(e) => {
                          const next = pricing.tiers.map((t, i) =>
                            i === idx ? { ...t, price: e.target.value } : t,
                          );
                          updatePricing({ tiers: next });
                        }}
                        className="tabular-mono"
                      />
                      <Button
                        type="button"
                        size="icon"
                        variant="ghost"
                        disabled={pricing.tiers.length <= 1}
                        aria-label={`Remove tier ${idx + 1}`}
                        onClick={() =>
                          updatePricing({ tiers: pricing.tiers.filter((_, i) => i !== idx) })
                        }
                      >
                        <Trash2 className="h-3.5 w-3.5 text-arco-danger-6" />
                      </Button>
                    </div>
                  ))}
                  <Button
                    type="button"
                    size="sm"
                    variant="secondary"
                    onClick={() => updatePricing({ tiers: [...pricing.tiers, { value: "", price: "" }] })}
                  >
                    <Plus className="h-3.5 w-3.5" />
                    <span>{ta("retailSpecAddRow")}</span>
                  </Button>
                </div>
              </div>
            ) : null}
          </section>
        ) : (
          <div className="rounded-arco-medium bg-arco-fill-1 p-3 text-[13px] text-arco-warning-6 sm:col-span-2">
            {ta("retailSpecAdvancedProtected")}
          </div>
        )}

        {open && (isUnitMode || pricing.mode === "items_advanced") ? (
          <Accordion
            key={String(advancedOnOpen)}
            className="min-w-0 sm:col-span-2"
            defaultOpenIds={advancedOnOpen || pricing.mode === "items_advanced" ? ["retail-json"] : []}
            items={[{
              id: "retail-json",
              title: ta("retailSpecAdvancedTitle"),
              content: (
                <TextArea
                  id="model-retail-spec"
                  label={ta("retailBookJsonLabel")}
                  rows={4}
                  value={pricing.rawSpecJSON}
                  onChange={(e) => setPricing((prev) => parseRawRetailSpec(e.target.value, prev))}
                  className="tabular-mono"
                />
              ),
            }]}
          />
        ) : null}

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

        <div className="flex flex-wrap items-center gap-x-6 gap-y-3 border-t border-arco-border-2 pt-3 sm:col-span-2">
          <Checkbox checked={sticky} onChange={(e) => setSticky(e.target.checked)}>
            {ta("stickyCacheAffinity")}
          </Checkbox>
          <Checkbox checked={visible} onChange={(e) => setVisible(e.target.checked)}>
            {ta("visibleInStorefront")}
          </Checkbox>
          <Checkbox checked={enabled} onChange={(e) => setEnabled(e.target.checked)}>
            {ta("enabledLabel")}
          </Checkbox>
        </div>
      </form>
    </Drawer>
  );
}
