import { type FormEvent, useEffect, useRef, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { Checkbox, Select, SelectOption } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { adminEnumLabel } from "./adminEnums";
import { useAdminCatalogText } from "./catalogText";
import { CurrencyConversionHint } from "./CurrencyConversionHint";
import { useAdminText, type AdminMessageKey } from "./i18n";
import { ModelReasoningSection } from "./ModelReasoningSection";
import { detectKnownReasoningModelId, mergeCapabilitiesJSON, parseModelReasoningForm, type ReasoningFormState } from "./modelReasoningForm";
import { ModelTrafficPolicySection } from "./ModelTrafficPolicySection";
import { buildTrafficPolicyJSON, parseModelTrafficPolicyForm, type ModelTrafficPolicyFormState } from "./modelTrafficPolicyForm";
import { ModelReferencePricingSection } from "./ModelReferencePricingSection";
import { ModelUnitPricingSection } from "./ModelUnitPricingSection";
import type { ReferencePricingMode } from "./types-reference-sync";
import {
  buildRetailPayload,
  buildRetailSpecJSON,
  defaultRetailMode,
  defaultSpecKeyForModality,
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

const TOKEN_FIELDS: ReadonlyArray<{
  id: string;
  labelKey: AdminMessageKey;
  field: "inputPrice" | "outputPrice" | "cacheReadPrice" | "cacheWritePrice";
}> = [
  { id: "model-input-price", labelKey: "inputPriceLabel", field: "inputPrice" },
  { id: "model-output-price", labelKey: "outputPriceLabel", field: "outputPrice" },
  { id: "model-cache-read-price", labelKey: "cacheReadPriceLabel", field: "cacheReadPrice" },
  { id: "model-cache-write-price", labelKey: "cacheWritePriceLabel", field: "cacheWritePrice" },
];

export function ModelFormPanel({
  open,
  initial,
  currency,
  fxRatePPM = 0,
  onSaved,
  onClose,
}: {
  open: boolean;
  initial: AdminModel | null;
  currency: string;
  fxRatePPM?: number;
  onSaved: (modelId: string) => Promise<void>;
  onClose: () => void;
}) {
  const ta = useAdminText();
  const tc = useAdminCatalogText();
  const busyRef = useRef(false);
  const reasoningTouchedRef = useRef(false);
  const [mId, setMId] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [modality, setModality] = useState("llm");
  const [reasoning, setReasoning] = useState<ReasoningFormState>(() => parseModelReasoningForm());
  const [reasoningAutoDetected, setReasoningAutoDetected] = useState(false);
  const [trafficPolicy, setTrafficPolicy] = useState<ModelTrafficPolicyFormState>(() => parseModelTrafficPolicyForm());
  const [accessMode, setAccessMode] = useState("public");
  const [strategy, setStrategy] = useState("failover");
  const [sticky, setSticky] = useState(true);
  const [pricing, setPricing] = useState<RetailPricingForm>(() => parseRetailPricingForm(null, "llm"));
  const [pricingMode, setPricingMode] = useState<ReferencePricingMode>("fixed");
  const [referenceModel, setReferenceModel] = useState("");
  const [referenceSource, setReferenceSource] = useState("");
  const [multiplierPPM, setMultiplierPPM] = useState(1_000_000);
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
    reasoningTouchedRef.current = false;
    setReasoningAutoDetected(false);
    if (initial) {
      const parsed = parseRetailPricingForm(initial);
      setMId(initial.id);
      setDisplayName(initial.display_name);
      setModality(initial.modality);
      setReasoning(parseModelReasoningForm(initial.capabilities_json));
      setTrafficPolicy(parseModelTrafficPolicyForm(initial.traffic_policy_json));
      setAccessMode(initial.access_mode);
      setStrategy(initial.routing_strategy);
      setSticky(initial.sticky_enabled);
      setPricing(parsed);
      const refPricing = initial.reference_pricing;
      setPricingMode(refPricing?.pricing_mode === "follow_reference" ? "follow_reference" : "fixed");
      setReferenceModel(refPricing?.reference_model ?? "");
      setReferenceSource(refPricing?.reference_source ?? "");
      setMultiplierPPM(refPricing?.multiplier_ppm && refPricing.multiplier_ppm > 0 ? refPricing.multiplier_ppm : 1_000_000);
      setAdvancedOnOpen(parsed.isAdvanced);
      setMinHold(String((initial.min_hold_micro ?? 0) / 1_000_000));
      setSortOrder(String(initial.sort_order ?? 0));
      setVisible(initial.visible_in_storefront ?? true);
      setEnabled(initial.enabled ?? true);
      return;
    }
    setMId("");
    setDisplayName("");
    setModality("llm");
    setReasoning(parseModelReasoningForm());
    setTrafficPolicy(parseModelTrafficPolicyForm());
    setAccessMode("public");
    setStrategy("failover");
    setSticky(true);
    setPricing(parseRetailPricingForm(null, "llm"));
    setPricingMode("fixed");
    setReferenceModel("");
    setReferenceSource("");
    setMultiplierPPM(1_000_000);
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
        next.rawSpecJSON = buildRetailSpecJSON(next) || next.rawSpecJSON;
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
    if (pricing.mode === "per_token" && pricingMode === "follow_reference") {
      if (!referenceModel.trim() || !Number.isSafeInteger(multiplierPPM) || multiplierPPM <= 0) {
        setErrMsg(ta("retailSpecInvalid"));
        return;
      }
    }
    const builtTraffic = buildTrafficPolicyJSON(trafficPolicy);
    if (!builtTraffic.valid) {
      setErrMsg(tc("modelTrafficInvalid"));
      return;
    }
    setErrMsg("");
    busyRef.current = true;
    setBusy(true);
    try {
      const id = mId.trim();
      const referencePricingBody = pricing.mode === "per_token"
        ? pricingMode === "follow_reference"
          ? {
              pricing_mode: "follow_reference" as const,
              reference_model: referenceModel.trim(),
              reference_source: referenceSource,
              multiplier_ppm: multiplierPPM,
            }
          : {
              pricing_mode: "fixed" as const,
              reference_model: "",
              reference_source: "",
              multiplier_ppm: 1_000_000,
            }
        : initial?.reference_pricing?.pricing_mode === "follow_reference"
          ? {
              pricing_mode: "fixed" as const,
              reference_model: "",
              reference_source: "",
              multiplier_ppm: 1_000_000,
            }
          : undefined;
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
            ...(referencePricingBody ?? {}),
            ...(modality === "llm" ? { capabilities_json: mergeCapabilitiesJSON(initial?.capabilities_json, reasoning) } : {}),
            traffic_policy_json: builtTraffic.json,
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
  const tokenFields = modality === "embedding" ? TOKEN_FIELDS.slice(0, 1) : TOKEN_FIELDS;

  return (
    <Drawer
      open={open}
      onOpenChange={(next) => { if (!next) onClose(); }}
      title={editTitle}
      subtitle={tc("catalogModelFormSubtitle")}
      className="max-w-[660px]"
      footer={
        <>
          <Button type="button" variant="ghost" onClick={onClose} disabled={busy}>{ta("cancel")}</Button>
          <Button type="submit" form="model-form" variant="primary" loading={busy} disabled={busy}>
            {ta("saveModelBtn")}
          </Button>
        </>
      }
    >
      {errMsg ? (
        <div role="alert" className="mb-3 rounded-md bg-negative-bg px-3 py-1.5 text-[12px] text-negative-fg">
          {errMsg}
        </div>
      ) : null}
      <form id="model-form" onSubmit={handleSubmit} className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Input
          id="model-id"
          label={ta("modelIdLabel")}
          value={mId}
          onChange={(e) => {
            const nextId = e.target.value;
            setMId(nextId);
            if (!initial && modality === "llm" && !reasoningTouchedRef.current) {
              const detected = detectKnownReasoningModelId(nextId);
              setReasoningAutoDetected(detected);
              setReasoning({
                mode: "passthrough",
                supportsReasoning: detected,
                allowNoThinkingSuffix: detected,
              });
            }
          }}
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
        <Select id="model-access-mode" label={ta("modelsMetricAccessMode")} value={accessMode} onChange={setAccessMode}>
          <SelectOption value="public">{adminEnumLabel(ta, "public")}</SelectOption>
          <SelectOption value="whitelist_only">{ta("accessModeWhitelist")}</SelectOption>
        </Select>
        <Select id="model-routing-strategy" label={ta("routingStrategyLabel")} value={strategy} onChange={setStrategy}>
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
            <SelectOption key={m} value={m}>{ta(MODE_LABELS[m])}</SelectOption>
          ))}
        </Select>

        {pricing.mode === "per_call" ? (
          <div className="space-y-1">
            <Input
              id="model-fixed-price"
              label={ta("fixedPriceLabel").replace("{cur}", cur)}
              inputMode="decimal"
              value={pricing.fixedPrice}
              onChange={(e) => updatePricing({ fixedPrice: e.target.value })}
              className="tabular-mono"
            />
            <CurrencyConversionHint decimal={pricing.fixedPrice} baseCurrency={currency} fxRatePPM={fxRatePPM} className="block" />
          </div>
        ) : pricing.mode === "per_token" ? (
          <>
            <ModelReferencePricingSection
              open={open}
              modelId={mId}
              modality={modality}
              baseCurrency={currency}
              fxRatePPM={fxRatePPM}
              pricingMode={pricingMode}
              referenceModel={referenceModel}
              referenceSource={referenceSource}
              multiplierPPM={multiplierPPM}
              onModeChange={setPricingMode}
              onReferenceModelChange={setReferenceModel}
              onReferenceSourceChange={setReferenceSource}
              onMultiplierPPMChange={setMultiplierPPM}
              onApplyPreviewPrices={(next) =>
                updatePricing({
                  inputPrice: next.input,
                  outputPrice: next.output,
                  cacheReadPrice: next.cacheRead,
                  cacheWritePrice: next.cacheWrite,
                })
              }
              ta={ta}
            />
            {pricingMode === "fixed"
              ? tokenFields.map(({ id, labelKey, field }) => (
                  <div key={id} className="space-y-1">
                    <Input
                      id={id}
                      label={ta(labelKey).replace("{cur}", cur)}
                      inputMode="decimal"
                      value={pricing[field]}
                      onChange={(e) => updatePricing({ [field]: e.target.value })}
                      className="tabular-mono"
                    />
                    <CurrencyConversionHint decimal={pricing[field]} baseCurrency={currency} fxRatePPM={fxRatePPM} className="block" />
                  </div>
                ))
              : null}
          </>
        ) : (
          <ModelUnitPricingSection
            open={open}
            modality={modality}
            pricing={pricing}
            baseCurrency={currency}
            displayCurrencyLabel={cur}
            fxRatePPM={fxRatePPM}
            advancedOnOpen={advancedOnOpen}
            onUpdatePricing={updatePricing}
            onSetPricing={setPricing}
            onApplySpecPreset={applySpecPreset}
            ta={ta}
          />
        )}

        <div className="space-y-1">
          <Input
            id="model-min-hold"
            label={`${ta("minHold")} (${cur})`}
            value={minHold}
            onChange={(e) => setMinHold(e.target.value)}
            className="tabular-mono"
          />
          <CurrencyConversionHint decimal={minHold} baseCurrency={currency} fxRatePPM={fxRatePPM} className="block" />
        </div>
        <Input
          id="model-sort-order"
          label={ta("sortOrder")}
          type="number"
          value={sortOrder}
          onChange={(e) => setSortOrder(e.target.value)}
          className="tabular-mono"
        />

        {modality === "llm" ? (
          <ModelReasoningSection
            value={reasoning}
            autoDetected={reasoningAutoDetected}
            onChange={(next) => {
              reasoningTouchedRef.current = true;
              setReasoningAutoDetected(false);
              setReasoning(next);
            }}
          />
        ) : null}

        <ModelTrafficPolicySection
          key={open ? (initial?.id ?? "new") : "closed"}
          value={trafficPolicy}
          onChange={setTrafficPolicy}
        />

        <div className="flex flex-wrap items-center gap-x-6 gap-y-3 border-t border-border pt-3 sm:col-span-2">
          <Checkbox checked={sticky} onChange={(e) => setSticky(e.target.checked)}>{ta("stickyCacheAffinity")}</Checkbox>
          <Checkbox checked={visible} onChange={(e) => setVisible(e.target.checked)}>{ta("visibleInStorefront")}</Checkbox>
          <Checkbox checked={enabled} onChange={(e) => setEnabled(e.target.checked)}>{ta("enabledLabel")}</Checkbox>
        </div>
      </form>
    </Drawer>
  );
}
