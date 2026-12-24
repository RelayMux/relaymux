import { useEffect, useState } from "react";
import { Button, Input, Select, SelectOption, TextArea } from "@/components/ui";
import { apiRequest } from "@/lib/api";
import { useAdminText } from "./i18n";
import type { AdminRouteWithProvider } from "./types";

type Binding = { id: string; active?: { version_id: string; selector: { model: string } } };
type Plan = { revision: number; fixed_retail_json?: string; content: { retail_reference?: string; retail_ppm: string; routes: Record<string, { contract_revision?: number; route_multiplier?: string }> } };
type Simulation = {
  sample: {
    retail: { total_micro: string }; cost: { total_micro: string }; original_cost: { total_micro: string };
    theoretical_margin_bps: string | null; settled_margin_bps: string | null;
    retail_rounding_micro: string; cost_rounding_micro: string;
    nominal_points?: string;
  };
  monthly_fee?: { micro: string; currency: string };
  original_currency: string;
  history?: { matched: number; below_floor: number; unavailable: number; estimated: number; lowest_margin_bps?: string; below_floor_share_bps?: string; profit_micro: string };
};

function decimal(micro: string) {
  const n = BigInt(micro);
  const magnitude = n < 0n ? -n : n;
  const fraction = (magnitude % 1_000_000n).toString().padStart(6, "0").replace(/0+$/, "");
  return (n < 0n ? "−" : "") + String(magnitude / 1_000_000n) + (fraction ? "." + fraction : "");
}

export function ReferencePlanEditor({ modelID, modality, routes }: {
  modelID: string; modality: string; routes: AdminRouteWithProvider[];
}) {
  const t = useAdminText();
  const [open, setOpen] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const [plan, setPlan] = useState<Plan | null>(null);
  const [bindings, setBindings] = useState<Binding[]>([]);
  const [retailMode, setRetailMode] = useState("reference");
  const [retailScale, setRetailScale] = useState("");
  const [fixedBook, setFixedBook] = useState("");
  const [contracts, setContracts] = useState<Record<string, string>>({});
  const [routeID, setRouteID] = useState("");
  const [reason, setReason] = useState("");
  const [sample, setSample] = useState(() => JSON.stringify(modality === "image" ? { calls: 1, images: 1 }
    : modality === "audio" ? { calls: 1, audio_ms: 1000 } : modality === "video" ? { calls: 1, output_video_ms: 1000 }
      : { calls: 1, input_tokens: 10000, output_tokens: 2000, cache_read_tokens: 0, cache_write_tokens: 0 }));
  const [spec, setSpec] = useState("");
  const [preview, setPreview] = useState<Simulation | null>(null);
  const [busy, setBusy] = useState(false);
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState("");
  const path = "/api/v1/admin/models/" + encodeURIComponent(modelID);

  useEffect(() => {
    if (!open || loaded) return;
    let live = true;
    const url = "/api/v1/admin/price-reference/bindings?purpose=";
    void Promise.all([
      apiRequest<{ data: Binding[] }>(url + "retail"), apiRequest<{ data: Binding[] }>(url + "procurement"),
      apiRequest<Plan | null>(path + "/reference-plans"),
    ]).then(([retail, procurement, current]) => {
      if (!live) return;
      setBindings([...retail.data.filter((row) => row.id === modelID), ...procurement.data]);
      setPlan(current);
      if (current) {
        setRetailMode(current.content.retail_reference ? "reference" : "fixed");
        setFixedBook(current.fixed_retail_json ?? "");
        setRetailScale(decimal(current.content.retail_ppm));
        setContracts(Object.fromEntries(Object.entries(current.content.routes).filter(([, cost]) => cost.contract_revision)
          .map(([id, cost]) => [id, cost.route_multiplier ?? ""])));
      }
      setLoaded(true);
    }).catch((err: Error) => { if (live) setError(err.message); });
    return () => { live = false; };
  }, [loaded, modelID, open, path]);

  const chosen = routes.find(({ route }) => route.id === routeID)?.route ?? routes[0]?.route;
  const bindingLabel = (id: string) => {
    const binding = bindings.find((row) => row.id === id)?.active;
    return binding ? binding.selector.model + " · " + binding.version_id : t("referencePlanBindingMissing");
  };

  async function submit(simulate: boolean) {
    setBusy(true);
    setError("");
    setSaved(false);
    const retail = retailMode === "fixed" ? { fixed_retail_json: fixedBook } : { retail_multiplier: retailScale.trim() };
    try {
      if (simulate && chosen) {
        const usage = JSON.parse(sample) as Record<string, number>;
        if (!Object.values(usage).every((n) => Number.isSafeInteger(n) && n >= 0)) throw new Error(t("referenceUsageInvalid"));
        setPreview(await apiRequest<Simulation>(path + "/reference-simulation", { method: "POST", body: {
          ...retail, route_id: chosen.id, usage, history_all: true,
          ...(Object.hasOwn(contracts, chosen.id) ? { route_multiplier: contracts[chosen.id] } : { use_existing_cost: true }),
          ...(spec.trim() ? { options: JSON.parse(spec) } : {}),
        } }));
      } else {
        setPlan(await apiRequest<Plan>(path + "/reference-plans", { method: "POST", body: {
          ...retail, contract_routes: contracts, expected_revision: plan?.revision ?? 0, reason,
        } }));
        setSaved(true);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : t("commerceLoadFailed"));
    } finally {
      setBusy(false);
    }
  }

  return <details className="rounded-xl border border-border p-3" onToggle={(event) => setOpen(event.currentTarget.open)}>
    <summary className="cursor-pointer font-medium">{t("referencePlanTitle")}</summary>
    {open ? <form className="mt-3 space-y-3" onChange={() => setPreview(null)} onSubmit={(e) => { e.preventDefault(); void submit(false); }} aria-busy={busy}>
      <Select aria-label={t("referencePlanRetailMode")} value={retailMode} onChange={setRetailMode}>
        <SelectOption value="reference">{t("referencePlanMultiplier")}</SelectOption>
        <SelectOption value="fixed">{t("referencePlanFixed")}</SelectOption>
      </Select>
      {retailMode === "reference" ? <>
        <p className="break-words text-sm text-fg-2">{bindingLabel(modelID)}</p>
        <Input label={t("referencePlanMultiplier")} placeholder={t("referencePlanDefault")} inputMode="decimal" value={retailScale} onChange={(e) => setRetailScale(e.target.value)} />
      </> : <label className="block text-sm">{t("referencePlanBook")}<TextArea required value={fixedBook} onChange={(e) => setFixedBook(e.target.value)} /></label>}
      {routes.map(({ route, provider }) => {
        const using = Object.hasOwn(contracts, route.id);
        return <fieldset key={route.id} className="grid gap-2 rounded-md border border-border p-2">
          <legend className="break-all text-sm">{provider.name} · {route.upstream_model}</legend>
          <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={using} onChange={(e) => {
            const next = { ...contracts };
            if (e.target.checked) next[route.id] = "";
            else delete next[route.id];
            setContracts(next);
          }} />{t("referencePlanProviderContract")}</label>
          {using ? <>
            <span className="break-words text-sm text-fg-2">{bindingLabel(route.id)}</span>
            <Input label={t("referencePlanRouteMultiplier")} placeholder={t("referencePlanInherit")} inputMode="decimal" value={contracts[route.id]} onChange={(e) => setContracts({ ...contracts, [route.id]: e.target.value })} />
          </> : null}
        </fieldset>;
      })}
      <Select aria-label={t("referencePlanSampleRoute")} value={chosen?.id ?? ""} onChange={setRouteID}>
        {routes.map(({ route, provider }) => <SelectOption key={route.id} value={route.id}>{provider.name} · {route.upstream_model}</SelectOption>)}
      </Select>
      <Input label={t("referencePlanSample")} value={sample} onChange={(e) => setSample(e.target.value)} />
      <Input label={t("simOptionsJson")} value={spec} onChange={(e) => setSpec(e.target.value)} />
      <Button type="button" variant="secondary" disabled={!loaded || busy || !chosen} onClick={() => void submit(true)}>{t("simRunBtn")}</Button>
      {preview ? <dl className="grid grid-cols-2 gap-1 text-sm">
        <dt>{t("referencePlanFixed")}</dt><dd className="tabular-mono">USD {decimal(preview.sample.retail.total_micro)}</dd>
        <dt>{t("referencePlanCost")}</dt><dd className="tabular-mono">USD {decimal(preview.sample.cost.total_micro)} · {preview.original_currency} {decimal(preview.sample.original_cost.total_micro)}</dd>
        {preview.sample.nominal_points ? <><dt>{t("referenceContractPoints")}</dt><dd className="tabular-mono">{preview.sample.nominal_points}</dd></> : null}
        <dt>{t("referencePlanMargin")}</dt><dd className="tabular-mono">{preview.sample.theoretical_margin_bps ?? "—"} / {preview.sample.settled_margin_bps ?? "—"} bps</dd>
        <dt>{t("referencePlanRounding")}</dt><dd className="tabular-mono">{preview.sample.retail_rounding_micro} / {preview.sample.cost_rounding_micro} μUSD</dd>
        {preview.monthly_fee ? <><dt>{t("referencePlanMonthly")}</dt><dd className="tabular-mono">{preview.monthly_fee.currency} {decimal(preview.monthly_fee.micro)}</dd></> : null}
        {preview.history ? <><dt>{t("referencePlanHistory")}</dt><dd className="tabular-mono">{preview.history.matched} / {preview.history.below_floor} / {preview.history.unavailable} / {preview.history.estimated}</dd></> : null}
        {preview.history?.matched ? <><dt>{t("referencePlanHistoryMargin")}</dt><dd className="tabular-mono">{preview.history.lowest_margin_bps ?? "—"} / {preview.history.below_floor_share_bps} bps · USD {decimal(preview.history.profit_micro)}</dd></> : null}
      </dl> : null}
      <Input label={t("priceReferenceReason")} value={reason} required maxLength={1024} onChange={(e) => setReason(e.target.value)} />
      <Button type="submit" disabled={!loaded || busy || !reason.trim()}>{t("referencePlanStage")}</Button>
      {plan ? <p role={saved ? "status" : undefined} className="text-sm">{t("referencePlanStaged")} · {plan.revision}</p> : null}
      {error ? <p role="alert" className="break-words text-sm text-negative-fg">{error}</p> : null}
    </form> : null}
  </details>;
}
