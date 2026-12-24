import { type FormEvent, useEffect, useRef, useState } from "react";
import { Accordion, Badge, Button, Drawer, Input } from "@/components/ui";
import { Checkbox, Select, SelectOption, TextArea } from "@/components/ui/form-controls";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { marginPresentation } from "./adminEnums";
import { useAdminCatalogText } from "./catalogText";
import { providerOptionLabel } from "./computeOwnership";
import {
  buildCostSpecJSON,
  costMeters,
  costModes,
  CROSS_TOKEN_CAP_PRESETS,
  estimateRouteMargin,
  isCrossMeterTokenMode,
  parseCostSpecJSON,
  type CostMeter,
  type CostSpecForm,
} from "./costSpecForm";
import { useAdminText, type AdminMessageKey } from "./i18n";
import { extractSimpleRetailSpecs, extractSimpleRetailUnit } from "./retailSpecForm";
import type { AdminModel, AdminProvider, AdminRouteWithProvider } from "./types";

const METER_LABELS = {
  input_tokens: "inputPriceLabel",
  output_tokens: "outputPriceLabel",
  cache_read_tokens: "cacheReadPriceLabel",
  cache_write_tokens: "cacheWritePriceLabel",
  calls: "routeFixedPerCall",
  images: "routeCostPerImage",
  output_video_ms: "routeCostPerVideoSecond",
  audio_ms: "routeCostPerAudioSecond",
  characters: "routeCostPer1KCharacters",
} satisfies Record<CostMeter, AdminMessageKey>;

function modeLabelKey(modality: string, mode: CostSpecForm["mode"]): AdminMessageKey {
  if (mode === "token") {
    return modality === "video" || modality === "image" || modality === "audio"
      ? "routeModeCrossToken"
      : "routeModeToken";
  }
  if (mode === "call") return "routeModeFixed";
  if (mode === "monthly") return "routeModeMonthly";
  return "routeCostMetered";
}

function retailUnitKey(model: AdminModel): AdminMessageKey {
  const specs = extractSimpleRetailSpecs(model);
  const meter = specs?.meter ?? extractSimpleRetailUnit(model)?.meter;
  if (meter === "output_video_ms" || meter === "audio_ms") return "unitSecond";
  if (meter === "images") return "unitImage";
  if (meter === "characters") return "unit1KChars";
  return "unitCall";
}

export function RouteFormPanel({
  open,
  model,
  baseCurrency,
  fxRatePPM,
  marginFloorBPS,
  providers,
  defaultProviderId,
  editing,
  onSaved,
  onClose,
}: {
  open: boolean;
  model: AdminModel;
  baseCurrency: string;
  fxRatePPM: number;
  marginFloorBPS: number;
  providers: AdminProvider[];
  defaultProviderId: string;
  editing: AdminRouteWithProvider["route"] | null;
  onSaved: () => Promise<void>;
  onClose: () => void;
}) {
  const ta = useAdminText();
  const tc = useAdminCatalogText();
  const busyRef = useRef(false);
  const [providerId, setProviderId] = useState("");
  const [upstreamModel, setUpstreamModel] = useState("");
  const [priority, setPriority] = useState("10");
  const [weight, setWeight] = useState("100");
  const [zone, setZone] = useState("");
  const [monthlyContract, setMonthlyContract] = useState("");
  const [pluginId, setPluginId] = useState("");
  const [pluginConfig, setPluginConfig] = useState("{}");
  const [cost, setCost] = useState(() =>
    parseCostSpecJSON(editing?.cost_spec_json ?? "", model.modality, baseCurrency, model),
  );
  const [advancedOnOpen, setAdvancedOnOpen] = useState(cost.isAdvanced);
  const [allowLossy, setAllowLossy] = useState(false);
  const [enabled, setEnabled] = useState(true);
  const [errMsg, setErrMsg] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    setErrMsg("");
    if (!open) return;
    const initial = parseCostSpecJSON(editing?.cost_spec_json ?? "", model.modality, baseCurrency, model);
    setCost(initial);
    setMonthlyContract(editing?.monthly_contract_id ?? "");
    setAdvancedOnOpen(initial.isAdvanced);
    if (editing) {
      setProviderId(editing.provider_id);
      setUpstreamModel(editing.upstream_model);
      setPriority(String(editing.priority));
      setWeight(String(editing.weight));
      setZone(editing.zone ?? "");
      setPluginId(editing.plugin_id ?? "");
      setPluginConfig(editing.plugin_config_json || "{}");
      setAllowLossy(editing.allow_lossy_failover ?? false);
      setEnabled(editing.enabled ?? true);
    } else {
      setProviderId(defaultProviderId);
      setUpstreamModel("");
      setPriority("10");
      setWeight("100");
      setZone("");
      setPluginId("");
      setPluginConfig("{}");
      setAllowLossy(false);
      setEnabled(true);
    }
  }, [open, editing, defaultProviderId, model, baseCurrency]);

  function updateCost(patch: Partial<CostSpecForm>) {
    setCost((previous) => {
      if (previous.isAdvanced) return previous;
      const next = { ...previous, ...patch };
      return { ...next, raw: buildCostSpecJSON(next, model) };
    });
  }

  const routeCanSubmit = Boolean(editing) || providers.some((p) => p.id === providerId);
  const costSpec = cost.raw.trim();
  const unitLabel = ta(retailUnitKey(model));
  const crossToken = isCrossMeterTokenMode(model, cost.mode);
  const capPresets = CROSS_TOKEN_CAP_PRESETS[model.modality] ?? [];

  function applyAllTierPresets() {
    if (!cost.retailSpecs || capPresets.length === 0) return;
    const nextCaps = { ...cost.specCaps };
    for (const tier of cost.retailSpecs.tiers) {
      const hit = capPresets.find((p) => p.spec?.toLowerCase() === tier.value.toLowerCase());
      if (hit) nextCaps[tier.value] = hit.cap;
    }
    updateCost({ specCaps: nextCaps });
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (!routeCanSubmit) {
      setErrMsg(providers.length === 0 ? ta("providersEmpty") : "");
      return;
    }
    if (busyRef.current) return;
    if (!costSpec || (!cost.isAdvanced && !buildCostSpecJSON(cost, model))) {
      setErrMsg(ta("routeCostInvalid"));
      return;
    }
    setErrMsg("");
    busyRef.current = true;
    setBusy(true);
    try {
      if (editing) {
        await apiRequest(`/api/v1/admin/routes/${editing.id}`, {
          method: "PUT",
          body: {
            cost_revision: editing.cost_revision,
            upstream_model: upstreamModel.trim(),
            priority: Number(priority || 10),
            weight: Number(weight || 100),
            zone: zone.trim(),
            plugin_id: pluginId.trim(),
            plugin_config_json: pluginConfig.trim() || "{}",
            cost_spec_json: costSpec,
            monthly_contract_id: cost.mode === "monthly" ? monthlyContract.trim() : "",
            allow_lossy_failover: allowLossy,
            enabled,
          },
        });
      } else {
        await apiRequest(`/api/v1/admin/models/${encodeURIComponent(model.id)}/routes`, {
          method: "POST",
          body: {
            provider_id: providerId,
            upstream_model: upstreamModel.trim(),
            priority: Number(priority || 10),
            weight: Number(weight || 100),
            zone: zone.trim(),
            plugin_id: pluginId.trim(),
            plugin_config_json: pluginConfig.trim() || "{}",
            cost_spec_json: costSpec,
            monthly_contract_id: cost.mode === "monthly" ? monthlyContract.trim() : "",
            allow_lossy_failover: allowLossy,
            enabled,
          },
        });
      }
      await onSaved();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? `${err.code}: ${err.message}` : ta("routeSaveFailed"));
    } finally {
      busyRef.current = false;
      setBusy(false);
    }
  }

  return (
    <Drawer
      open={open}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
      title={
        editing
          ? ta("routeEditTitle").replace("{id}", editing.id).replace("{rev}", String(editing.cost_revision))
          : ta("routeAttachTitle").replace("{model}", model.id)
      }
      subtitle={tc("catalogRouteFormSubtitle")}
      className="max-w-[680px]"
      footer={
        <>
          <Button type="button" variant="ghost" onClick={onClose} disabled={busy}>
            {ta("cancel")}
          </Button>
          <Button
            type="submit"
            form="route-form"
            variant="primary"
            loading={busy}
            disabled={busy || !routeCanSubmit}
          >
            {editing ? ta("routeUpdateBtn") : ta("routePublishBtn")}
          </Button>
        </>
      }
    >
      {errMsg ? (
        <div role="alert" className="mb-3 rounded-md bg-negative-bg px-3 py-1.5 text-[12px] text-negative-fg">
          {errMsg}
        </div>
      ) : null}
      <form id="route-form" onSubmit={handleSubmit} className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        {!editing ? (
          <div className="sm:col-span-2">
            <Select
              id="route-provider"
              label={ta("providerLabel")}
              value={providerId}
              onChange={setProviderId}
              placeholder={ta("providerLabel")}
              aria-invalid={!routeCanSubmit ? true : undefined}
              required
            >
              {providers.map((p) => (
                <SelectOption key={p.id} value={p.id}>
                  {providerOptionLabel(p)}
                </SelectOption>
              ))}
            </Select>
            {!editing && providers.length === 0 ? (
              <p className="mt-1 text-[12px] text-warning-fg">{ta("providersEmpty")}</p>
            ) : null}
          </div>
        ) : null}
        <Input
          id="route-upstream-model"
          label={ta("colUpstreamModel")}
          value={upstreamModel}
          onChange={(e) => setUpstreamModel(e.target.value)}
          placeholder="claude-sonnet-4-6"
          required
          className="tabular-mono"
        />
        <Input
          id="route-zone"
          label={ta("colZone")}
          value={zone}
          onChange={(e) => setZone(e.target.value)}
          placeholder={tc("catalogRouteZonePlaceholder")}
        />
        <Input
          id="route-priority"
          label={ta("colPriority")}
          type="number"
          value={priority}
          onChange={(e) => setPriority(e.target.value)}
          className="tabular-mono"
        />
        <Input
          id="route-weight"
          label={ta("colWeight")}
          type="number"
          value={weight}
          onChange={(e) => setWeight(e.target.value)}
          className="tabular-mono"
        />
        <Input
          id="route-plugin-id"
          label={ta("pluginIdMultimodal")}
          value={pluginId}
          onChange={(e) => setPluginId(e.target.value)}
          placeholder="fal-video / openai-images"
          className="tabular-mono"
        />
        <Input
          id="route-plugin-config"
          label={ta("pluginConfigLabel")}
          value={pluginConfig}
          onChange={(e) => setPluginConfig(e.target.value)}
          placeholder="{}"
          className="tabular-mono"
        />
        <div className="flex flex-wrap items-center gap-x-6 gap-y-3 border-t border-border pt-3 sm:col-span-2">
          <Checkbox checked={allowLossy} onChange={(e) => setAllowLossy(e.target.checked)}>
            {tc("catalogRouteAllowLossy")}
          </Checkbox>
          <Checkbox checked={enabled} onChange={(e) => setEnabled(e.target.checked)}>
            {ta("enabledLabel")}
          </Checkbox>
        </div>

        <section className="space-y-3 rounded-md bg-surface p-4 sm:col-span-2">
          <h3 className="text-[14px] font-medium text-fg">{ta("routeCostFormTitle")}</h3>
          {cost.isAdvanced ? (
            <p className="text-[13px] text-warning-fg">{ta("routeCostAdvancedProtected")}</p>
          ) : (
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Select
                id="cost-builder-mode"
                label={ta("routeBuilderMode")}
                value={cost.mode}
                onChange={(value) => updateCost({ mode: value as CostSpecForm["mode"] })}
              >
                {costModes(model.modality).map((mode) => (
                  <SelectOption key={mode} value={mode}>
                    {ta(modeLabelKey(model.modality, mode))}
                  </SelectOption>
                ))}
              </Select>
              <Select
                id="cost-builder-currency"
                label={ta("currencyLabel")}
                value={cost.currency}
                onChange={(value) => updateCost({ currency: value as CostSpecForm["currency"] })}
              >
                <SelectOption value="CNY">CNY</SelectOption>
                <SelectOption value="USD">USD</SelectOption>
              </Select>

              {cost.mode === "monthly" ? (
                <>
                <Input
                  id="cost-builder-monthly"
                  label={`${ta("analyticsMonthlyFee")} (${cost.currency})`}
                  inputMode="decimal"
                  value={cost.monthlyFee}
                  onChange={(e) => updateCost({ monthlyFee: e.target.value })}
                  className="tabular-mono"
                />
                <Input label={ta("monthlyContractID")} value={monthlyContract} maxLength={128}
                  onChange={(e) => setMonthlyContract(e.target.value)} />
                </>
              ) : cost.retailSpecs && cost.mode === "metered" ? (
                <div className="space-y-2 sm:col-span-2">
                  <p className="text-[12px] text-fg-2">{ta("routeSpecCostHint")}</p>
                  <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                    {cost.retailSpecs.tiers.map((tier) => (
                      <Input
                        key={tier.value}
                        id={`cost-builder-spec-${tier.value}`}
                        label={`${tier.value} · ${ta(METER_LABELS[cost.retailSpecs!.meter]).replace("{cur}", cost.currency)}`}
                        inputMode="decimal"
                        value={cost.specPrices[tier.value] ?? ""}
                        onChange={(e) =>
                          updateCost({ specPrices: { ...cost.specPrices, [tier.value]: e.target.value } })
                        }
                        className="tabular-mono"
                      />
                    ))}
                  </div>
                </div>
              ) : cost.retailSpecs && cost.mode === "token" ? (
                <div className="space-y-3 sm:col-span-2">
                  <Input
                    id="cost-builder-output_tokens"
                    label={ta("outputPriceLabel").replace("{cur}", cost.currency)}
                    inputMode="decimal"
                    value={cost.prices.output_tokens ?? ""}
                    onChange={(e) =>
                      updateCost({ prices: { ...cost.prices, output_tokens: e.target.value } })
                    }
                    className="tabular-mono"
                  />
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <p className="text-[12px] text-fg-2">
                      {ta("routeSpecCapHint").replaceAll("{unit}", unitLabel)}
                    </p>
                    {capPresets.length > 0 ? (
                      <Button type="button" size="sm" variant="secondary" onClick={applyAllTierPresets}>
                        {ta("routePresetCapsLabel").replace(/[:：]$/, "")}
                      </Button>
                    ) : null}
                  </div>
                  <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                    {cost.retailSpecs.tiers.map((tier) => (
                      <Input
                        key={tier.value}
                        id={`cost-builder-spec-cap-${tier.value}`}
                        label={`${tier.value} (Token / ${unitLabel})`}
                        inputMode="numeric"
                        value={cost.specCaps[tier.value] ?? ""}
                        onChange={(e) =>
                          updateCost({ specCaps: { ...cost.specCaps, [tier.value]: e.target.value } })
                        }
                        className="tabular-mono"
                      />
                    ))}
                  </div>
                </div>
              ) : crossToken ? (
                <div className="space-y-3 sm:col-span-2">
                  <p className="text-[12px] text-fg-2">
                    {ta("routeCrossMeterHint").replaceAll("{unit}", unitLabel)}
                  </p>
                  {costMeters(model.modality, cost.mode).map((meter) => (
                    <div key={meter} className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                      <Input
                        id={`cost-builder-${meter}`}
                        label={ta(METER_LABELS[meter]).replace("{cur}", cost.currency)}
                        inputMode="decimal"
                        value={cost.prices[meter] ?? ""}
                        onChange={(e) => updateCost({ prices: { ...cost.prices, [meter]: e.target.value } })}
                        className="tabular-mono"
                      />
                      <Input
                        id={`cost-builder-cap-${meter}`}
                        label={ta("routeMaxPerUnitLabel")
                          .replace("{meter}", meter === "output_tokens" ? "Output Token" : "Input Token")
                          .replace("{unit}", unitLabel)}
                        inputMode="numeric"
                        value={cost.maxPerUnit[meter] ?? ""}
                        onChange={(e) =>
                          updateCost({ maxPerUnit: { ...cost.maxPerUnit, [meter]: e.target.value } })
                        }
                        className="tabular-mono"
                      />
                    </div>
                  ))}
                  {capPresets.length > 0 ? (
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="text-[12px] text-fg-2">{ta("routePresetCapsLabel")}</span>
                      {capPresets.map((preset) => (
                        <Button
                          key={preset.label}
                          type="button"
                          size="sm"
                          variant="secondary"
                          onClick={() =>
                            updateCost({ maxPerUnit: { ...cost.maxPerUnit, output_tokens: preset.cap } })
                          }
                        >
                          {preset.label}
                        </Button>
                      ))}
                    </div>
                  ) : null}
                </div>
              ) : (
                costMeters(model.modality, cost.mode).map((meter) => (
                  <Input
                    key={meter}
                    id={`cost-builder-${meter}`}
                    label={ta(METER_LABELS[meter]).replace("{cur}", cost.currency)}
                    inputMode="decimal"
                    value={cost.prices[meter] ?? ""}
                    onChange={(e) => updateCost({ prices: { ...cost.prices, [meter]: e.target.value } })}
                    className="tabular-mono"
                  />
                ))
              )}
            </div>
          )}
        </section>

        {open ? (
          <Accordion
            key={String(advancedOnOpen)}
            className="min-w-0 sm:col-span-2"
            defaultOpenIds={advancedOnOpen ? ["cost-json"] : []}
            items={[{
              id: "cost-json",
              title: ta("routeCostAdvanced"),
              content: (
                <TextArea
                  id="route-cost-spec"
                  label={ta("routeCostSpecLabel")}
                  rows={4}
                  value={cost.raw}
                  onChange={(e) =>
                    setCost(parseCostSpecJSON(e.target.value, model.modality, baseCurrency, model))
                  }
                  className="tabular-mono"
                />
              ),
            }]}
          />
        ) : null}

        <RouteMarginPreview
          model={model}
          cost={cost}
          baseCurrency={baseCurrency}
          fxRatePPM={fxRatePPM}
          marginFloorBPS={marginFloorBPS}
        />
      </form>
    </Drawer>
  );
}

function RouteMarginPreview({
  model, cost, baseCurrency, fxRatePPM, marginFloorBPS,
}: {
  model: AdminModel;
  cost: CostSpecForm;
  baseCurrency: string;
  fxRatePPM: number;
  marginFloorBPS: number;
}) {
  const ta = useAdminText();
  const estimate = estimateRouteMargin(model, cost.raw, baseCurrency, fxRatePPM, marginFloorBPS);
  const amount = (micro: number) => formatMicroAmount(micro, baseCurrency);
  let detail = ta(cost.isAdvanced ? "routeMarginAdvancedUnavailable" : "routeMarginUnavailable");
  let badge = null;
  let background = "bg-surface";
  if (estimate.status === "monthly") {
    detail = ta("routeMarginMonthly").replace("{cost}", amount(estimate.costMicro));
  } else if (estimate.status !== "cost_unknown") {
    const { tone, label } = marginPresentation(estimate.status, estimate.marginBps, ta);
    background = {
      healthy: "bg-positive-bg",
      warning: "bg-warning-bg",
      danger: "bg-negative-bg",
      neutral: "bg-surface",
    }[tone];
    badge = <Badge tone={tone} className="tabular-mono">{label}</Badge>;
    detail = estimate.worstSpec
      ? ta("routeMarginWorstTier")
        .replace("{spec}", estimate.worstSpec)
        .replace("{retail}", amount(estimate.retailMicro))
        .replace("{cost}", amount(estimate.costMicro))
      : ta("routeMarginSamplePrices")
        .replace("{retail}", amount(estimate.retailMicro))
        .replace("{cost}", amount(estimate.costMicro));
  }
  return (
    <div
      aria-live="polite"
      className={`flex flex-wrap items-center justify-between gap-2 rounded-md p-3 sm:col-span-2 ${background}`}
      data-testid="route-margin-preview"
    >
      <div className="min-w-0">
        <div className="text-[14px] font-medium text-fg">{ta("routeMarginPreview")}</div>
        <div className="tabular-mono text-[12px] text-fg-2">{detail}</div>
      </div>
      {badge}
    </div>
  );
}
