import { useEffect, useState } from "react";
import { Button, Input, Select, SelectOption, TextArea } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { useAdminText } from "./i18n";

type Contract = {
  mode: "usd" | "bundle" | "custom" | "monthly";
  currency: "USD" | "CNY";
  multiplier?: string;
  bundle_micro?: string;
  bundle_points?: string;
  custom?: string;
  follows_official?: boolean;
};
type Draft = { revision: number; effective_at: number; contract: Contract };

const newDraft: Draft = { revision: 0, effective_at: 0, contract: { mode: "usd", currency: "USD", multiplier: "1" } };

export function ReferenceContractDraft({ providerID }: { providerID: string }) {
  const t = useAdminText();
  const [draft, setDraft] = useState(newDraft);
  const [nextTime, setNextTime] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [message, setMessage] = useState("");
  const [saved, setSaved] = useState(false);
  const path = `/api/v1/admin/providers/${encodeURIComponent(providerID)}/reference-contract`;
  const c = draft.contract;

  useEffect(() => {
    let active = true;
    void apiRequest<Draft>(path).then((value) => { if (active) setDraft(value); }).catch((err: unknown) => {
      if (active && !(err instanceof ApiError && err.status === 404)) setMessage(err instanceof Error ? err.message : "HTTP error");
    }).finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [path]);

  function update(values: Partial<Contract>) {
    setDraft((current) => ({ ...current, contract: { ...current.contract, ...values } }));
    setSaved(false);
  }

  async function submit() {
    setSaving(true);
    setSaved(false);
    setMessage("");
    const { mode, currency, multiplier, bundle_points, bundle_micro, custom, follows_official } = c;
    const contract: Contract = { mode, currency };
    if (mode === "usd" || mode === "bundle") {
      contract.multiplier = multiplier;
      contract.follows_official = follows_official;
      if (mode === "bundle") {
        contract.bundle_micro = bundle_micro;
        contract.bundle_points = bundle_points;
      }
    } else {
      contract.custom = custom;
    }
    try {
      const next = await apiRequest<Draft>(path, { method: "PUT", body: {
        revision: draft.revision,
        effective_at: nextTime ? Math.floor(new Date(nextTime).getTime() / 1000) : 0,
        contract,
      } });
      setDraft(next);
      setSaved(true);
    } catch (err) {
      setMessage(err instanceof Error ? err.message : t("commerceLoadFailed"));
    } finally {
      setSaving(false);
    }
  }

  return <details className="mt-4 border-t border-border pt-3">
    <summary className="cursor-pointer font-medium">{t("referenceContractDraft")}</summary>
    <form className="mt-3 grid gap-3" onSubmit={(event) => { event.preventDefault(); void submit(); }}>
      <Select aria-label={t("referenceContractMode")} value={c.mode} onChange={(value) => {
        const mode = value as Contract["mode"];
        update({ mode, ...(mode === "usd" ? { currency: "USD", multiplier: c.multiplier || "1" } : {}) });
      }}>
        <SelectOption value="usd">{t("referenceContractUSD")}</SelectOption>
        <SelectOption value="bundle">{t("referenceContractBundle")}</SelectOption>
        <SelectOption value="custom">{t("referenceContractCustom")}</SelectOption>
        <SelectOption value="monthly">{t("referenceContractMonthly")}</SelectOption>
      </Select>
      {c.mode === "bundle" ? <>
        <Select aria-label={t("referenceContractCurrency")} value={c.currency} onChange={(value) => update({ currency: value === "CNY" ? "CNY" : "USD" })}>
          <SelectOption value="USD">USD</SelectOption><SelectOption value="CNY">CNY</SelectOption>
        </Select>
        <Input label={t("referenceContractPaidMicro")} inputMode="numeric" value={c.bundle_micro ?? ""} onChange={(event) => update({ bundle_micro: event.target.value })} required />
        <Input label={t("referenceContractPoints")} inputMode="numeric" value={c.bundle_points ?? ""} onChange={(event) => update({ bundle_points: event.target.value })} required />
      </> : null}
      {c.mode === "usd" || c.mode === "bundle" ? <>
        <Input label={t("referenceContractMultiplier")} inputMode="decimal" value={c.multiplier ?? ""} onChange={(event) => update({ multiplier: event.target.value })} required={c.mode === "bundle"} />
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" checked={!!c.follows_official} onChange={(event) => update({ follows_official: event.target.checked })} />
          {t("referenceContractFollows")}
        </label>
      </> : <label className="space-y-1 text-sm">
        <span>{t("referenceContractCustom")}</span>
        <TextArea value={c.custom ?? ""} onChange={(event) => update({ custom: event.target.value })} required />
      </label>}
      <Input label={t("priceReferenceEffectiveAt")} type="datetime-local" value={nextTime} onChange={(event) => setNextTime(event.target.value)} />
      <Button type="submit" className="justify-self-start" disabled={loading || saving}>{t("referenceContractSave")}</Button>
      {message ? <p role="alert" className="text-sm text-negative-fg">{message}</p> : null}
      {saved ? <p role="status" className="text-sm">{t("referenceContractSaved")} · {draft.revision}</p> : null}
    </form>
  </details>;
}
