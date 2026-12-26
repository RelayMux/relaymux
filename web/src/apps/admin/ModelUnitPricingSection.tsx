import { Plus, Trash2 } from "lucide-react";
import { Accordion, Button, Input } from "@/components/ui";
import { Checkbox, Select, SelectOption, TextArea } from "@/components/ui/form-controls";
import { CurrencyConversionHint } from "./CurrencyConversionHint";
import type { AdminMessageKey } from "./i18n";
import {
  parseRawRetailSpec,
  type RetailFormMode,
  type RetailPricingForm,
  type RetailSpecDimension,
} from "./retailSpecForm";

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

export function ModelUnitPricingSection({
  open,
  modality,
  pricing,
  baseCurrency,
  displayCurrencyLabel,
  fxRatePPM = 0,
  advancedOnOpen,
  onUpdatePricing,
  onSetPricing,
  onApplySpecPreset,
  ta,
}: {
  open: boolean;
  modality: string;
  pricing: RetailPricingForm;
  baseCurrency: string;
  displayCurrencyLabel: string;
  fxRatePPM?: number;
  advancedOnOpen: boolean;
  onUpdatePricing: (patch: Partial<RetailPricingForm>) => void;
  onSetPricing: (updater: (prev: RetailPricingForm) => RetailPricingForm) => void;
  onApplySpecPreset: (specKey: RetailSpecDimension, tiers: Array<{ value: string; price: string }>) => void;
  ta: (key: AdminMessageKey) => string;
}) {
  const isUnitMode = pricing.mode === "per_second" || pricing.mode === "per_image" || pricing.mode === "per_1k_chars";
  const supportsTiers = pricing.mode === "per_second" || pricing.mode === "per_image";

  function handleTierToggle(checked: boolean) {
    const tiers = checked && pricing.tiers.length === 0
      ? defaultTiersFor(pricing.modality, pricing.specKey)
      : pricing.tiers;
    onUpdatePricing({ tiered: checked, tiers, isAdvanced: false });
  }

  return (
    <>
      {isUnitMode ? (
        <section className="space-y-3 rounded-md bg-surface p-4 sm:col-span-2">
          {!pricing.tiered ? (
            <div className="space-y-1">
              <Input
                id="model-unit-price"
                label={ta(unitPriceLabelKey(modality, pricing.mode)).replace("{cur}", displayCurrencyLabel)}
                inputMode="decimal"
                value={pricing.unitPrice}
                onChange={(e) => onUpdatePricing({ unitPrice: e.target.value })}
                className="tabular-mono"
              />
              <CurrencyConversionHint
                decimal={pricing.unitPrice}
                baseCurrency={baseCurrency}
                fxRatePPM={fxRatePPM}
                className="block"
              />
            </div>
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
                    onChange={(v) => onUpdatePricing({ specKey: v as RetailSpecDimension })}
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
                      onClick={() => onApplySpecPreset("resolution", defaultTiersFor("video", "resolution"))}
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
                        onClick={() => onApplySpecPreset("image_size", defaultTiersFor("image", "image_size"))}
                      >
                        {ta("retailSpecPresetImageSize")}
                      </Button>
                      <Button
                        type="button"
                        size="sm"
                        variant="secondary"
                        onClick={() => onApplySpecPreset("quality", defaultTiersFor("image", "quality"))}
                      >
                        {ta("retailSpecPresetQuality")}
                      </Button>
                    </>
                  ) : null}
                </div>
              </div>
              <div className="space-y-2">
                {pricing.tiers.map((tier, idx) => (
                  <div key={idx} className="space-y-1">
                    <div className="grid grid-cols-[1fr_1fr_auto] items-end gap-2">
                      <Input
                        id={`model-tier-val-${idx}`}
                        label={idx === 0 ? ta("retailSpecValueCol") : undefined}
                        value={tier.value}
                        placeholder={modality === "video" ? "720p" : "1K"}
                        onChange={(e) => {
                          const next = pricing.tiers.map((t, i) =>
                            i === idx ? { ...t, value: e.target.value } : t,
                          );
                          onUpdatePricing({ tiers: next });
                        }}
                        className="tabular-mono"
                      />
                      <Input
                        id={`model-tier-price-${idx}`}
                        label={idx === 0 ? ta("retailSpecPriceCol").replace("{cur}", displayCurrencyLabel) : undefined}
                        inputMode="decimal"
                        value={tier.price}
                        placeholder="0.45"
                        onChange={(e) => {
                          const next = pricing.tiers.map((t, i) =>
                            i === idx ? { ...t, price: e.target.value } : t,
                          );
                          onUpdatePricing({ tiers: next });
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
                          onUpdatePricing({ tiers: pricing.tiers.filter((_, i) => i !== idx) })
                        }
                      >
                        <Trash2 className="h-3.5 w-3.5 text-negative-fg" />
                      </Button>
                    </div>
                    <div className="grid grid-cols-[1fr_1fr_auto] gap-2">
                      <span />
                      <CurrencyConversionHint
                        decimal={tier.price}
                        baseCurrency={baseCurrency}
                        fxRatePPM={fxRatePPM}
                      />
                      <span className="w-8" />
                    </div>
                  </div>
                ))}
                <Button
                  type="button"
                  size="sm"
                  variant="secondary"
                  onClick={() => onUpdatePricing({ tiers: [...pricing.tiers, { value: "", price: "" }] })}
                >
                  <Plus className="h-3.5 w-3.5" />
                  <span>{ta("retailSpecAddRow")}</span>
                </Button>
              </div>
            </div>
          ) : null}
        </section>
      ) : pricing.mode === "items_advanced" ? (
        <div className="rounded-md bg-surface p-3 text-[13px] text-warning-fg sm:col-span-2">
          {ta("retailSpecAdvancedProtected")}
        </div>
      ) : null}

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
                onChange={(e) => onSetPricing((prev) => parseRawRetailSpec(e.target.value, prev))}
                className="tabular-mono"
              />
            ),
          }]}
        />
      ) : null}
    </>
  );
}
