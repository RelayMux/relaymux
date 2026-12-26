import { useEffect, useMemo, useRef, useState } from "react";
import { Badge, Button, Input, RadioGroup, RadioGroupItem, Select, SelectOption, type SignalTone } from "@/components/ui";
import { apiRequest, formatMicroAmount } from "@/lib/api";
import { CurrencyConversionHint } from "./CurrencyConversionHint";
import type { AdminMessageKey } from "./i18n";
import { fromMicroDecimal, toMicroDecimal } from "./retailSpecForm";
import type {
  ReferenceCatalogResponse,
  ReferenceMatchResponse,
  ReferencePricingMode,
  UnifiedReferenceModel,
} from "./types-reference-sync";

const MULTIPLIER_PRESETS = [
  { label: "0.5×", value: "0.5", ppm: 500_000 },
  { label: "1×", value: "1", ppm: 1_000_000 },
  { label: "1.2×", value: "1.2", ppm: 1_200_000 },
  { label: "1.5×", value: "1.5", ppm: 1_500_000 },
] as const;

function formatMultiplierPPM(ppm?: number): string {
  if (!ppm || !Number.isSafeInteger(ppm) || ppm <= 0) return "1×";
  const exact = BigInt(ppm);
  const whole = exact / 1_000_000n;
  const frac = (exact % 1_000_000n).toString().padStart(6, "0").replace(/0+$/, "");
  return `${whole}${frac ? `.${frac}` : ""}×`;
}

function referenceSourceLabel(
  sourceId: string | undefined,
  sourceLabel: string | undefined,
  ta: (key: AdminMessageKey) => string,
): string {
  const id = (sourceId || "").toLowerCase();
  const label = (sourceLabel || "").toLowerCase();
  if (id === "openai-standard" || label === "official") return ta("refSyncSourceOfficial");
  if (id === "litellm-discovery" || label === "litellm") return ta("refSyncSourceLiteLLM");
  if (id === "builtin-fallback" || label === "fallback") return ta("refSyncSourceFallback");
  return ta("refSyncSourceUnmatched");
}

function referenceSourceTone(sourceId: string | undefined, sourceLabel: string | undefined): SignalTone {
  const id = (sourceId || "").toLowerCase();
  const label = (sourceLabel || "").toLowerCase();
  if (id === "openai-standard" || label === "official") return "healthy";
  if (id === "litellm-discovery" || label === "litellm") return "accent";
  if (id === "builtin-fallback" || label === "fallback") return "warning";
  return "neutral";
}

function ceilDiv(num: bigint, den: bigint): bigint {
  if (den <= 0n) return 0n;
  if (num <= 0n) return 0n;
  return (num + den - 1n) / den;
}

function computeFollowedMicro(
  refMicro: number,
  refCurrency: string,
  baseCurrency: string,
  fxRatePPM: number,
  multiplierPPM: number,
): number {
  if (!Number.isSafeInteger(refMicro) || refMicro <= 0 || !Number.isSafeInteger(multiplierPPM) || multiplierPPM <= 0) {
    return 0;
  }
  const ref = BigInt(refMicro);
  const mult = BigInt(multiplierPPM);
  let num = ref * mult;
  let den = 1_000_000n;
  if (refCurrency && baseCurrency && refCurrency !== baseCurrency) {
    if (!Number.isSafeInteger(fxRatePPM) || fxRatePPM < 4_000_000 || fxRatePPM > 10_000_000) {
      return 0;
    }
    const fx = BigInt(fxRatePPM);
    if (refCurrency === "USD" && baseCurrency === "CNY") {
      num *= fx;
      den *= 1_000_000n;
    } else if (refCurrency === "CNY" && baseCurrency === "USD") {
      num *= 1_000_000n;
      den *= fx;
    }
  }
  const result = ceilDiv(num, den);
  return result <= BigInt(Number.MAX_SAFE_INTEGER) ? Number(result) : 0;
}

function rowToUnified(row: ReferenceCatalogResponse["rows"][number]): UnifiedReferenceModel | null {
  const refModel = row.reference_model;
  if (!refModel) return null;
  return {
    reference_model: refModel,
    vendor: row.vendor ?? "",
    source_id: row.source_id ?? "",
    source_label: row.source_label ?? "",
    version_id: row.version_id,
    input_micro_per_1m: row.input_micro_per_1m,
    output_micro_per_1m: row.output_micro_per_1m,
    cache_read_micro_per_1m: row.cache_read_micro_per_1m,
    cache_write_micro_per_1m: row.cache_write_micro_per_1m,
    currency: row.currency || "USD",
  };
}

export function ModelReferencePricingSection({
  open,
  modelId,
  modality,
  baseCurrency,
  fxRatePPM,
  pricingMode,
  referenceModel,
  referenceSource,
  multiplierPPM,
  onModeChange,
  onReferenceModelChange,
  onReferenceSourceChange,
  onMultiplierPPMChange,
  onApplyPreviewPrices,
  ta,
}: {
  open: boolean;
  modelId: string;
  modality: string;
  baseCurrency: string;
  fxRatePPM: number;
  pricingMode: ReferencePricingMode;
  referenceModel: string;
  referenceSource: string;
  multiplierPPM: number;
  onModeChange: (mode: ReferencePricingMode) => void;
  onReferenceModelChange: (model: string) => void;
  onReferenceSourceChange: (source: string) => void;
  onMultiplierPPMChange: (ppm: number) => void;
  onApplyPreviewPrices: (prices: { input: string; output: string; cacheRead: string; cacheWrite: string }) => void;
  ta: (key: AdminMessageKey) => string;
}) {
  const [search, setSearch] = useState("");
  const [recommended, setRecommended] = useState<UnifiedReferenceModel | null>(null);
  const [matchCandidates, setMatchCandidates] = useState<UnifiedReferenceModel[]>([]);
  const [catalogItems, setCatalogItems] = useState<UnifiedReferenceModel[]>([]);
  const [resolvedRef, setResolvedRef] = useState<UnifiedReferenceModel | null>(null);
  const [multText, setMultText] = useState(() => fromMicroDecimal(multiplierPPM || 1_000_000));
  const [catalogFxPPM, setCatalogFxPPM] = useState(0);
  const onApplyPreviewRef = useRef(onApplyPreviewPrices);
  onApplyPreviewRef.current = onApplyPreviewPrices;
  const onRefModelRef = useRef(onReferenceModelChange);
  onRefModelRef.current = onReferenceModelChange;
  const refModelRef = useRef(referenceModel);
  refModelRef.current = referenceModel;

  useEffect(() => {
    setMultText(fromMicroDecimal(multiplierPPM || 1_000_000));
  }, [multiplierPPM]);

  useEffect(() => {
    if (!open || pricingMode !== "follow_reference") return;
    const trimmed = modelId.trim();
    if (!trimmed) {
      setRecommended(null);
      setMatchCandidates([]);
      return;
    }
    let active = true;
    const timer = window.setTimeout(() => {
      void apiRequest<ReferenceMatchResponse>(
        `/api/v1/admin/price-reference/match?model_id=${encodeURIComponent(trimmed)}`,
      )
        .then((res) => {
          if (!active) return;
          setRecommended(res.recommended ?? null);
          setMatchCandidates(res.candidates ?? []);
          if (!refModelRef.current.trim() && res.recommended?.reference_model) {
            onRefModelRef.current(res.recommended.reference_model);
          }
        })
        .catch(() => {
          if (active) setRecommended(null);
        });
    }, 200);
    return () => {
      active = false;
      window.clearTimeout(timer);
    };
  }, [open, pricingMode, modelId]);

  useEffect(() => {
    if (!open || pricingMode !== "follow_reference") return;
    let active = true;
    const timer = window.setTimeout(() => {
      const qs = new URLSearchParams({
        scope: "all",
        q: search.trim(),
        source: referenceSource,
      });
      void apiRequest<ReferenceCatalogResponse>(`/api/v1/admin/price-reference/catalog?${qs}`)
        .then((res) => {
          if (!active) return;
          const items = (res.rows ?? [])
            .map(rowToUnified)
            .filter((item): item is UnifiedReferenceModel => item !== null);
          setCatalogItems(items);
          if (res.fx_rate_ppm && res.fx_rate_ppm > 0) setCatalogFxPPM(res.fx_rate_ppm);
        })
        .catch(() => {
          if (active) setCatalogItems([]);
        });
    }, 180);
    return () => {
      active = false;
      window.clearTimeout(timer);
    };
  }, [open, pricingMode, search, referenceSource]);

  const options = useMemo(() => {
    const map = new Map<string, UnifiedReferenceModel>();
    if (recommended) map.set(recommended.reference_model, recommended);
    for (const c of matchCandidates) {
      if (!map.has(c.reference_model)) map.set(c.reference_model, c);
    }
    if (resolvedRef && !map.has(resolvedRef.reference_model)) {
      map.set(resolvedRef.reference_model, resolvedRef);
    }
    for (const item of catalogItems) {
      if (!map.has(item.reference_model)) map.set(item.reference_model, item);
    }
    return [...map.values()];
  }, [recommended, matchCandidates, resolvedRef, catalogItems]);

  const selectedRef = useMemo(() => {
    const target = referenceModel.trim().toLowerCase();
    if (!target) return null;
    const sourceMatch = (item: UnifiedReferenceModel) =>
      !referenceSource || item.source_id === referenceSource;
    return (
      catalogItems.find((item) => item.reference_model.toLowerCase() === target && sourceMatch(item)) ??
      (resolvedRef && resolvedRef.reference_model.toLowerCase() === target && sourceMatch(resolvedRef) ? resolvedRef : null) ??
      options.find((item) => item.reference_model.toLowerCase() === target && sourceMatch(item)) ??
      (recommended && recommended.reference_model.toLowerCase() === target && sourceMatch(recommended) ? recommended : null)
    );
  }, [options, catalogItems, resolvedRef, referenceModel, referenceSource, recommended]);

  useEffect(() => {
    if (!open || pricingMode !== "follow_reference") return;
    const trimmed = referenceModel.trim();
    if (!trimmed || selectedRef) return;
    let active = true;
    const qs = new URLSearchParams({
      scope: "all",
      q: trimmed,
      source: referenceSource,
      limit: "20",
    });
    void apiRequest<ReferenceCatalogResponse>(`/api/v1/admin/price-reference/catalog?${qs}`)
      .then((res) => {
        if (!active) return;
        const target = trimmed.toLowerCase();
        const match = (res.rows ?? [])
          .map(rowToUnified)
          .find((item): item is UnifiedReferenceModel =>
            item !== null &&
            item.reference_model.toLowerCase() === target &&
            (!referenceSource || item.source_id === referenceSource),
          );
        setResolvedRef(match ?? null);
        if (res.fx_rate_ppm && res.fx_rate_ppm > 0) setCatalogFxPPM(res.fx_rate_ppm);
      })
      .catch(() => {
        if (active) setResolvedRef(null);
      });
    return () => {
      active = false;
    };
  }, [open, pricingMode, referenceModel, referenceSource, selectedRef]);

  const effectiveFxPPM = fxRatePPM >= 4_000_000 ? fxRatePPM : catalogFxPPM;
  const cur = baseCurrency || "USD";
  const preview = useMemo(() => {
    if (!selectedRef || multiplierPPM <= 0) return null;
    const rc = selectedRef.currency || "USD";
    return {
      input: computeFollowedMicro(selectedRef.input_micro_per_1m, rc, cur, effectiveFxPPM, multiplierPPM),
      output: modality === "embedding"
        ? 0
        : computeFollowedMicro(selectedRef.output_micro_per_1m, rc, cur, effectiveFxPPM, multiplierPPM),
      cacheRead: modality === "embedding"
        ? 0
        : computeFollowedMicro(selectedRef.cache_read_micro_per_1m, rc, cur, effectiveFxPPM, multiplierPPM),
      cacheWrite: modality === "embedding"
        ? 0
        : computeFollowedMicro(selectedRef.cache_write_micro_per_1m, rc, cur, effectiveFxPPM, multiplierPPM),
      fxConverted: rc !== cur,
      refCurrency: rc,
    };
  }, [selectedRef, cur, effectiveFxPPM, multiplierPPM, modality]);

  useEffect(() => {
    if (pricingMode !== "follow_reference" || !preview) return;
    onApplyPreviewRef.current({
      input: fromMicroDecimal(preview.input),
      output: fromMicroDecimal(preview.output),
      cacheRead: fromMicroDecimal(preview.cacheRead),
      cacheWrite: fromMicroDecimal(preview.cacheWrite),
    });
  }, [pricingMode, preview]);

  function handleMultInput(next: string) {
    setMultText(next);
    const parsed = toMicroDecimal(next);
    if (parsed !== undefined && parsed > 0) {
      onMultiplierPPMChange(parsed);
    }
  }

  return (
    <div className="space-y-3 rounded-lg border border-border bg-surface/60 p-3 sm:col-span-2">
      <div className="space-y-1.5">
        <RadioGroup
          orientation="horizontal"
          data-testid="model-pricing-mode"
          value={pricingMode}
          onValueChange={(value) => onModeChange(value === "follow_reference" ? "follow_reference" : "fixed")}
          className="flex-row flex-wrap gap-0.5 rounded-lg border border-border bg-bg p-0.5"
        >
          <RadioGroupItem value="fixed" variant="segmented" data-testid="model-pricing-mode-fixed">
            {ta("refSyncModeFixed")}
          </RadioGroupItem>
          <RadioGroupItem value="follow_reference" variant="segmented" data-testid="model-pricing-mode-follow">
            {ta("refSyncModeFollow")}
          </RadioGroupItem>
        </RadioGroup>
        <p className="text-xs text-fg-2">
          {ta(pricingMode === "fixed" ? "refSyncFixedPriorityNote" : "refSyncFollowPriorityNote")}
        </p>
      </div>

      {pricingMode === "follow_reference" ? (
        <div className="space-y-3 border-t border-border pt-3">
          {recommended ? (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border bg-card px-3 py-2 text-xs">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-fg-2">{ta("refSyncBenchmarkAutoRecommend")}:</span>
                <span className="font-medium text-fg tabular-mono">{recommended.reference_model}</span>
                <Badge tone={referenceSourceTone(recommended.source_id, recommended.source_label)}>
                  {referenceSourceLabel(recommended.source_id, recommended.source_label, ta)}
                </Badge>
              </div>
              {referenceModel !== recommended.reference_model ? (
                <Button
                  type="button"
                  size="sm"
                  variant="secondary"
                  onClick={() => onReferenceModelChange(recommended.reference_model)}
                >
                  {ta("refSyncBenchmarkUseRecommended")}
                </Button>
              ) : null}
            </div>
          ) : modelId.trim() ? (
            <p className="text-xs text-fg-2">{ta("refSyncBenchmarkNoMatch")}</p>
          ) : null}

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div className="space-y-1.5">
              <Input
                id="model-ref-search"
                label={ta("refSyncBenchmarkLabel")}
                placeholder={ta("refSyncBenchmarkPlaceholder")}
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                data-testid="model-ref-search"
              />
              <select
                aria-label={ta("refSyncBenchmarkLabel")}
                data-testid="model-ref-select"
                className="min-h-9 w-full min-w-0 rounded-md border border-border bg-input-bg px-2 text-sm text-fg tabular-mono"
                value={referenceModel}
                onChange={(e) => onReferenceModelChange(e.target.value)}
              >
                <option value="">{ta("refSyncBenchmarkPlaceholder")}</option>
                {referenceModel && !options.some((opt) => opt.reference_model === referenceModel) ? (
                  <option value={referenceModel}>{referenceModel}</option>
                ) : null}
                {options.map((item) => (
                  <option key={item.reference_model} value={item.reference_model}>
                    {item.reference_model} · {item.vendor} · {referenceSourceLabel(item.source_id, item.source_label, ta)}
                  </option>
                ))}
              </select>
            </div>

            <div className="space-y-2">
              <Select
                id="model-ref-source"
                label={ta("refSyncBenchmarkSourceLabel")}
                value={referenceSource}
                onChange={onReferenceSourceChange}
              >
                <SelectOption value="">{ta("refSyncBenchmarkSourceAuto")}</SelectOption>
                <SelectOption value="openai-standard">{ta("refSyncSourceOfficial")}</SelectOption>
                <SelectOption value="litellm-discovery">{ta("refSyncSourceLiteLLM")}</SelectOption>
                <SelectOption value="builtin-fallback">{ta("refSyncSourceFallback")}</SelectOption>
              </Select>
              <div className="space-y-1">
                <Input
                  id="model-multiplier-input"
                  data-testid="model-multiplier-input"
                  label={ta("refSyncMultiplierLabel")}
                  inputMode="decimal"
                  value={multText}
                  onChange={(e) => handleMultInput(e.target.value)}
                  className="tabular-mono"
                />
                <div className="flex flex-wrap gap-1">
                  {MULTIPLIER_PRESETS.map((preset) => (
                    <Button
                      key={preset.value}
                      type="button"
                      size="sm"
                      variant={multiplierPPM === preset.ppm ? "primary" : "secondary"}
                      data-testid={`multiplier-preset-${preset.value}`}
                      onClick={() => {
                        setMultText(preset.value);
                        onMultiplierPPMChange(preset.ppm);
                      }}
                    >
                      {preset.label}
                    </Button>
                  ))}
                </div>
                <p className="text-[11px] text-fg-2">{ta("refSyncMultiplierHint")}</p>
              </div>
            </div>
          </div>

          {selectedRef && preview ? (
            <div
              data-testid="reference-price-preview"
              className="space-y-2 rounded-md border border-border bg-card p-3"
            >
              <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                <span className="font-semibold text-fg">{ta("refSyncLivePreviewTitle")}</span>
                <span className="text-fg-2 tabular-mono">
                  {ta("refSyncLivePreviewFormula")
                    .replace("{benchmark}", selectedRef.reference_model)
                    .replace("{multiplier}", formatMultiplierPPM(multiplierPPM).replace("×", ""))}
                </span>
              </div>
              <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
                {(modality === "embedding"
                  ? [{ key: "priceReferenceInput" as const, value: preview.input }]
                  : [
                      { key: "priceReferenceInput" as const, value: preview.input },
                      { key: "priceReferenceOutput" as const, value: preview.output },
                      { key: "priceReferenceCacheRead" as const, value: preview.cacheRead },
                      { key: "priceReferenceCacheWrite" as const, value: preview.cacheWrite },
                    ]
                ).map(({ key, value }) => (
                  <div key={key} className="rounded-md bg-surface px-2.5 py-2 text-xs">
                    <div className="text-fg-2">{ta(key)}</div>
                    <div className="mt-0.5 font-semibold text-fg tabular-mono">
                      {formatMicroAmount(value, cur)}
                    </div>
                    <CurrencyConversionHint
                      micro={value}
                      baseCurrency={cur}
                      fxRatePPM={effectiveFxPPM}
                      className="block"
                    />
                  </div>
                ))}
              </div>
              {preview.fxConverted ? (
                <p className="text-[11px] text-fg-2">
                  {ta("refSyncLivePreviewFxNote").replace("{from}", preview.refCurrency).replace("{to}", cur)}
                </p>
              ) : null}
            </div>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
