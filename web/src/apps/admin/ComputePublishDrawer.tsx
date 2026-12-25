import { type FormEvent, useCallback, useEffect, useRef, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { Checkbox, Select, SelectOption, TextArea } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import {
  encodePublishCost, formatPublishMicro, newPublishCost, readPublishCost, sixtySecondEstimate,
  type PublishCostDraft, validRawPublishCost,
} from "./computePublishCost";
import { type AdminMessageKey, useAdminText } from "./i18n";
import { toMicroDecimal } from "./retailSpecForm";
import type { ComputeArtifact, ComputeDeployment, ComputePublishPreview, PublishCurrency } from "./types-compute";

type TargetMode = "" | "existing" | "new";
type Billing = "items" | "per_call";
type Text = ReturnType<typeof useAdminText>;

const units: Record<string, [number, AdminMessageKey]> = {
  calls: [1, "publishUnitCall"],
  audio_ms: [1000, "publishUnitAudio"],
  output_video_ms: [1000, "publishUnitVideo"],
  images: [1, "publishUnitImage"],
  characters: [1000, "publishUnitChars"],
  input_tokens: [1_000_000, "publishUnitInput"],
  output_tokens: [1_000_000, "publishUnitOutput"],
  cache_read_tokens: [1_000_000, "publishUnitCached"],
  cache_write_tokens: [1_000_000, "publishUnitWritten"],
};

function unitText(ta: Text, meter: string, basis: number) {
  const unit = units[meter];
  return unit?.[0] === basis ? ta(unit[1]) : ta("publishUnitGeneric")
    .replace("{basis}", String(basis)).replace("{meter}", meter);
}

function conditions(when?: Record<string, string>) {
  return Object.entries(when ?? {}).map(([key, value]) => key + "=" + value).join(" · ");
}

function RetailSummary({ preview, ta }: { preview: ComputePublishPreview; ta: Text }) {
  const model = preview.matched_model;
  if (!model) return null;
  const audioSeconds = preview.retail_items.length > 0 &&
    preview.retail_items.every((item) => item.meter === "audio_ms" && item.basis === 1000);
  const billingLabel = audioSeconds ? "computePublishBillingAudioSec" :
    model.billing_mode === "per_call" ? "computePublishBillingPerCall" :
      model.billing_mode === "per_token" ? "publishBillingTokens" : "publishBillingItems";
  const rows: [AdminMessageKey, string][] = [
    ["computePublishModelId", model.id],
    ["nameLabel", model.display_name],
    ["computePublishAccessMode", ta(model.access_mode === "whitelist_only" ? "computeWhitelist" : "computeAccessPublic")],
    ["visibleInStorefront", ta(model.enabled && model.visible_in_storefront ? "publishStoreVisible" : "publishStoreHidden")],
    ["computePublishBillingMode", ta(billingLabel)],
    ["publishMinimumHold", formatPublishMicro(preview.min_hold_micro) + " " + preview.base_currency],
  ];
  return <section className="space-y-3 rounded-md border border-border p-3" data-testid="compute-publish-retail">
    {preview.match_kind === "deployment_bound" && <p>{ta("publishMatchedBinding")}</p>}
    {preview.match_kind === "artifact_exact" && <p>{ta("publishMatchedArtifact")}</p>}
    <dl className="grid grid-cols-1 gap-2 text-sm sm:grid-cols-2">
      {rows.map(([label, value]) => <div key={label} className="min-w-0">
        <dt className="text-fg-2">{ta(label)}</dt>
        <dd className="break-words">{value}</dd>
      </div>)}
    </dl>
    <h3 className="text-sm font-medium">{ta("publishRetailPrices")}</h3>
    <ul className="space-y-1 text-sm">
      {preview.retail_items.flatMap((item, itemIndex) => item.tiers.map((tier, tierIndex) => (
        <li key={itemIndex + "-" + tierIndex} className="break-words">
          {formatPublishMicro(tier.price_micro)} {preview.base_currency} {unitText(ta, item.meter, item.basis)}
          {item.when && " · " + conditions(item.when)}
          {item.tiers.length > 1 && " · " + (tier.through === "0" ? ta("publishOpenTier") :
            ta("publishThrough").replace("{value}", tier.through))}
          {item.incremental && " · " + ta("publishIncremental")}
          {!!item.min && " · " + ta("publishRetailMeterMin").replace("{value}", String(item.min))}
          {!!item.max && " · " + ta("publishRetailMeterMax").replace("{value}", String(item.max))}
          {!!item.step && item.step > 1 && " · " + ta("publishRetailMeterStep").replace("{value}", String(item.step))}
        </li>
      )))}
    </ul>
  </section>;
}

export function ComputePublishDrawer({ deployment, deployments, artifact, onClose, onPublished }: {
  deployment: ComputeDeployment;
  deployments: ComputeDeployment[];
  artifact?: ComputeArtifact;
  onClose: () => void;
  onPublished: (modelId: string) => Promise<void> | void;
}) {
  const ta = useAdminText();
  const path = "/api/v1/admin/compute/deployments/" + encodeURIComponent(deployment.id);
  const readSequence = useRef(0);
  const [preview, setPreview] = useState<ComputePublishPreview | null>(null);
  const [mode, setMode] = useState<TargetMode>("");
  const [search, setSearch] = useState("");
  const [modelId, setModelId] = useState("");
  const [displayName, setDisplayName] = useState(artifact?.name ?? deployment.slug);
  const [access, setAccess] = useState("public");
  const [billing, setBilling] = useState<Billing>("per_call");
  const [visible, setVisible] = useState(true);
  const [retail, setRetail] = useState("");
  const [hold, setHold] = useState("");
  const [replace, setReplace] = useState("");
  const [acceptCost, setAcceptCost] = useState(false);
  const [draft, setDraft] = useState<PublishCostDraft>(() => newPublishCost("USD", "calls"));
  const [source, setSource] = useState("");
  const [raw, setRaw] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [stale, setStale] = useState(false);
  const [errMsg, setErrMsg] = useState("");
  const policy = preview?.artifact_policy;
  const restricted = policy?.access_mode === "whitelist_only";
  const evaluation = policy?.commercial_use_allowed === false;
  const isAudio = artifact?.modality === "audio";
  const isTranscription = policy?.endpoint_protocol === "/v1/audio/music/transcriptions";
  const selected = mode === "existing" ? preview?.matched_model : null;
  const targetId = selected?.id ?? modelId.trim();
  const encoded = encodePublishCost(draft);
  const estimate = raw === null ? sixtySecondEstimate(draft) : null;

  const loadPreview = useCallback(async (target = "", keepNew = false) => {
    const request = ++readSequence.current;
    setLoading(true);
    setErrMsg("");
    setReplace("");
    setAcceptCost(false);
    setSource("");
    setRaw(null);
    try {
      const response = await apiRequest<ComputePublishPreview>(
        path + "/publish-preview" + (target ? "?model_id=" + encodeURIComponent(target) : ""),
      );
      if (request !== readSequence.current) return;
      const match = response.matched_model;
      const nextBilling = isAudio && (response.artifact_policy.model_id === "yue2" ||
        response.artifact_policy.endpoint_protocol === "/v1/audio/music/transcriptions") ? "items" : "per_call";
      const isEvaluation = response.artifact_policy.commercial_use_allowed === false;
      const saved = response.existing_routes.find((route) => route.id === deployment.published_route_id);
      const savedDraft = saved ? readPublishCost(saved.cost_spec_json) : null;
      setPreview(response);
      setMode(match ? "existing" : keepNew ? "new" : "");
      setModelId(response.target_model_id || deployment.slug);
      setBilling(nextBilling);
      setRetail("");
      setHold("");
      setDraft(savedDraft ?? newPublishCost(response.base_currency,
        !isEvaluation && nextBilling === "items" ? "audio_ms" : "calls", response.retail_items, response.retail_specs));
      if (saved && !savedDraft) setRaw(saved.cost_spec_json);
      setStale(false);
    } catch (error) {
      if (request !== readSequence.current) return;
      setErrMsg(error instanceof ApiError ? error.message : "");
      setStale(true);
    } finally {
      if (request === readSequence.current) setLoading(false);
    }
  }, [deployment.published_route_id, deployment.slug, isAudio, path]);

  const cancelPreview = useCallback(() => { ++readSequence.current; }, []);
  useEffect(() => {
    void loadPreview();
    return cancelPreview;
  }, [cancelPreview, loadPreview]);

  function resetCost(nextBilling = billing) {
    if (!preview) return;
    setDraft(newPublishCost(preview.base_currency, !evaluation && nextBilling === "items" ? "audio_ms" : "calls"));
    setRaw(null);
    setSource("");
    setReplace("");
    setAcceptCost(false);
  }

  function changeMode(next: TargetMode) {
    if (next === "existing" && preview?.matched_model) {
      void loadPreview(preview.matched_model.id);
      return;
    }
    const newTarget = next === "new" && preview?.match_kind === "none" && !preview.matched_model
      ? preview.target_model_id || deployment.slug : "";
    setMode(next);
    setSearch("");
    setModelId(newTarget);
    setDisplayName(artifact?.name ?? deployment.slug);
    setRetail("");
    setHold("");
    setErrMsg("");
    setStale(false);
    resetCost();
  }

  function importCost(routeId: string) {
    setSource(routeId);
    const route = preview?.existing_routes.find((candidate) => candidate.id === routeId && candidate.cost_compatible);
    if (!route) {
      if (preview) setDraft(newPublishCost(preview.base_currency, "calls", preview.retail_items, preview.retail_specs));
      setRaw(null);
      return;
    }
    const imported = readPublishCost(route.cost_spec_json);
    if (imported) setDraft(imported);
    setRaw(imported ? null : route.cost_spec_json);
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || loading || stale || !preview || !targetId || (!selected && mode !== "new") ||
      evaluation && !acceptCost) return;
    const purchase = raw ?? encoded;
    if (!purchase || raw !== null && !validRawPublishCost(raw)) {
      setErrMsg(ta(raw === null ? "publishDecimalError" : "publishRawError"));
      return;
    }
    const amount = evaluation ? 0 : toMicroDecimal(retail);
    const minHold = evaluation ? 0 : toMicroDecimal(hold);
    if (!selected && (amount === undefined || !evaluation && amount === 0 || minHold === undefined)) {
      setErrMsg(ta("publishDecimalError"));
      return;
    }
    const meter = evaluation ? "calls" : "audio_ms";
    const retailSpec = evaluation || billing === "items"
      ? JSON.stringify({ v: 1, items: [{ meter, basis: evaluation ? 1 : 1000, tiers: [{ price_micro: amount }] }] })
      : undefined;
    const effectiveAccess = restricted ? "whitelist_only" : access;
    setBusy(true);
    setErrMsg("");
    try {
      await apiRequest(path + "/publish", { method: "POST", body: {
        model_id: targetId,
        upstream_model: policy?.model_id,
        replace_deployment_id: replace,
        cost_spec_json: purchase,
        allow_lossy_failover: evaluation && acceptCost,
        expect_existing_model: Boolean(selected),
        ...(selected ? { expected_model_fingerprint: preview.model_fingerprint } : {
          display_name: displayName.trim(),
          access_mode: effectiveAccess,
          billing_mode: evaluation ? "items" : billing,
          fixed_micro: evaluation || billing === "items" ? 0 : amount,
          min_hold_micro: minHold,
          retail_spec_json: retailSpec,
          visible_in_storefront: effectiveAccess === "public" && visible,
        }),
      } });
      await onPublished(targetId);
    } catch (error) {
      if (error instanceof ApiError && error.status === 409 && error.code === "model_changed_since_preview") {
        setStale(true);
        setErrMsg(ta("publishChanged"));
      } else {
        setErrMsg(error instanceof ApiError ? error.message : ta("computeActionFailed"));
      }
    } finally {
      setBusy(false);
    }
  }

  const candidates = preview?.compatible_models.filter((item) => !deployment.published_model_id ||
    item.id === deployment.published_model_id).filter((item) => (item.id + " " + item.display_name)
    .toLowerCase().includes(search.trim().toLowerCase())) ?? [];
  const references = selected ? preview?.existing_routes.filter((route) =>
    route.cost_compatible && route.id !== deployment.published_route_id) ?? [] : [];
  const costVisible = Boolean(selected) || mode === "new";
  return <Drawer open onOpenChange={(next) => { if (!next && !busy) onClose(); }}
    title={ta("computePublishTitle").replace("{slug}", deployment.slug)}
    footer={<>
      <Button type="button" variant="ghost" onClick={onClose} disabled={busy}>{ta("cancel")}</Button>
      <Button type="submit" form="compute-publish-form" variant="primary" loading={busy}
        disabled={busy || loading || stale || !preview || !targetId || !costVisible ||
          Boolean(preview.price_plan_revision && !deployment.published_route_id) || Boolean(evaluation && !acceptCost)}>
        {ta("computePublishSubmit")}
      </Button>
    </>}>
    {loading && <p role="status">{ta("publishLoading")}</p>}
    {(errMsg || stale) && <p role="alert" className="mb-2 rounded bg-negative-bg p-2 text-negative-fg">
      {errMsg || ta("computeActionFailed")}
    </p>}
    {stale && <Button type="button" variant="secondary" disabled={loading}
      onClick={() => void loadPreview(targetId, mode === "new")}>{ta("publishRefresh")}</Button>}
    {preview && !loading && <form id="compute-publish-form" className="space-y-4" onSubmit={submit}>
      {!deployment.published_model_id && <Select id="compute-pub-mode" label={ta("publishTargetMode")}
        value={mode || undefined} onChange={(next) => changeMode(next as TargetMode)} disabled={busy || stale}>
        <SelectOption value="existing">{ta("publishExistingMode")}</SelectOption>
        <SelectOption value="new">{ta("publishNewMode")}</SelectOption>
      </Select>}
      {(!mode || mode === "existing" && !selected) && <p role="status">
        {ta(preview.match_kind === "incompatible_exact" ? "publishIncompatible" : "publishNoMatch")}
      </p>}
      {mode !== "new" && !deployment.published_model_id && <>
        <Input id="compute-pub-search" label={ta("publishFindModel")} value={search} disabled={busy || stale}
          onChange={(event) => setSearch(event.target.value)} />
        <Select id="compute-pub-existing" label={ta("publishChooseModel")} value={selected?.id}
          disabled={busy || stale || !candidates.length} onChange={(id) => { setSearch(""); void loadPreview(id); }}>
          {candidates.map((item) => <SelectOption value={item.id} key={item.id}>{item.id} · {item.display_name}</SelectOption>)}
        </Select>
      </>}
      {selected && <>
        <RetailSummary preview={preview} ta={ta} />
        {preview.price_plan_revision > 0 && <p role="status">{ta("publishActivePlan")}</p>}
        <p className="text-sm text-fg-2">{ta("publishExistingRoutes")}</p>
        <Select id="compute-replace" label={ta("wlReplace")} value={replace} onChange={setReplace} disabled={busy || stale}>
          <SelectOption value="">{ta("wlNoReplace")}</SelectOption>
          {deployments.filter((item) => item.id !== deployment.id && item.lifecycle_state === "published" &&
            item.published_model_id === selected.id).map((item) =>
            <SelectOption key={item.id} value={item.id}>{item.slug} · r{item.revision}</SelectOption>)}
        </Select>
      </>}
      {mode === "new" && <fieldset disabled={busy || stale} className="space-y-3">
        <Input id="compute-pub-model-id" label={ta("computePublishModelId")} value={modelId}
          onChange={(event) => { setModelId(event.target.value); resetCost(); }} required />
        <Input id="compute-pub-display" label={ta("computePublishDisplayName")} value={displayName}
          onChange={(event) => setDisplayName(event.target.value)} />
        <Select id="compute-pub-access" label={ta("computePublishAccessMode")} value={restricted ? "whitelist_only" : access}
          onChange={setAccess} disabled={Boolean(restricted)}>
          <SelectOption value="public">{ta("computeAccessPublic")}</SelectOption>
          <SelectOption value="whitelist_only">{ta("computeWhitelist")}</SelectOption>
        </Select>
        {!evaluation && isAudio && <Select id="compute-pub-billing" label={ta("computePublishBillingMode")}
          value={billing} onChange={(next) => { setBilling(next as Billing); setRetail(""); resetCost(next as Billing); }}>
          <SelectOption value="items">{ta("computePublishBillingAudioSec")}</SelectOption>
          <SelectOption value="per_call">{ta("computePublishBillingPerCall")}</SelectOption>
        </Select>}
        {!evaluation && <>
          <Input id={billing === "items" ? "compute-pub-audio-sec" : "compute-pub-fixed"} inputMode="decimal"
            label={ta(billing === "items" ? "publishNewAudio" : "publishNewFixed").replace("{currency}", preview.base_currency)}
            value={retail} onChange={(event) => setRetail(event.target.value)} />
          <Input id="compute-pub-min-hold" inputMode="decimal"
            label={ta("publishNewHold").replace("{currency}", preview.base_currency)}
            value={hold} onChange={(event) => setHold(event.target.value)} />
        </>}
        {isTranscription && <p className="text-sm text-fg-2">{ta("computePublishTranscriptionCapabilitiesHint")}</p>}
        <Checkbox disabled={restricted || access === "whitelist_only"} checked={!restricted && access === "public" && visible}
          onChange={(event) => setVisible(event.target.checked)}>{ta("visibleInStorefront")}</Checkbox>
      </fieldset>}
      {costVisible && <fieldset disabled={busy || stale} className="space-y-3">
        <legend className="text-sm font-medium">{ta("publishCostTitle")}</legend>
        {references.length > 0 && <>
          <Select id="compute-pub-cost-source" label={ta("publishCostSource")} value={source} onChange={importCost}>
            <SelectOption value="">{ta("publishNoCostSource")}</SelectOption>
            {references.map((route) => {
              const saved = readPublishCost(route.cost_spec_json);
              const meters = saved && [...new Set(saved.items.map((item) => unitText(ta, item.meter, item.basis)))].join(", ");
              return <SelectOption key={route.id} value={route.id}>
                {route.provider_name} · {route.id}{saved && " · " + saved.currency + " " + meters}
              </SelectOption>;
            })}
          </Select>
          <p className="text-sm text-fg-2">{ta("publishCostDraftHint")}</p>
        </>}
        {raw === null && <>
          <Select id="compute-pub-currency" label={ta("publishCostCurrency")} value={draft.currency}
            onChange={(currency) => setDraft({ ...draft, currency: currency as PublishCurrency, fixed_rate_ppm: undefined })}>
            <SelectOption value="USD">USD</SelectOption>
            <SelectOption value="CNY">CNY</SelectOption>
          </Select>
          {draft.items.flatMap((item, i) => item.tiers.map((tier, j) => {
            const label = [ta("publishCostAmount").replace("{unit}", unitText(ta, item.meter, item.basis)), conditions(item.when)];
            if (item.tiers.length > 1) label.push(tier.through ? ta("publishThrough").replace("{value}", String(tier.through)) : ta("publishOpenTier"));
            return <Input key={i + ":" + j} id={"compute-pub-cost-" + i + "-" + j} inputMode="decimal"
              label={label.filter(Boolean).join(" · ")} value={tier.amount}
              onChange={(event) => {
                const amount = event.target.value;
                setDraft((current) => ({ ...current, items: current.items.map((entry, index) => index === i ? {
                  ...entry, tiers: entry.tiers.map((row, index) => index === j ? { ...row, amount } : row),
                } : entry) }));
              }} />;
          }))}
        </>}
        {estimate !== null && <p role="status" className="text-sm text-fg-2">
          {ta("publishCost60").replace("{amount}", estimate).replace("{currency}", draft.currency)}
        </p>}
        <details open={raw !== null || undefined}>
          <summary className="cursor-pointer text-sm">{ta("publishCostAdvanced")}</summary>
          <TextArea id="compute-pub-cost" label={ta("computePublishCostSpec")} rows={4}
            value={raw ?? encoded ?? ""} onChange={(event) => setRaw(event.target.value)} className="tabular-mono" />
          {raw !== null && <Button type="button" variant="secondary" onClick={() => {
            const parsed = readPublishCost(raw);
            if (!parsed) { setErrMsg(ta("publishRawError")); return; }
            setDraft(parsed); setRaw(null); setErrMsg("");
          }}>{ta("publishEditAmounts")}</Button>}
        </details>
        {evaluation && <Checkbox checked={acceptCost} onChange={(event) => setAcceptCost(event.target.checked)}>
          {ta("computeAcceptCost")}
        </Checkbox>}
      </fieldset>}
    </form>}
  </Drawer>;
}
