import { useEffect, useState } from "react";
import { Button, Input, Select, SelectOption } from "@/components/ui";
import { apiRequest } from "@/lib/api";
import type { AdminMessageKey } from "./i18n";

export type ReferenceSelector = {
  vendor: string;
  model: string;
  region: string;
  service_tier: string;
  modality: string;
  currency: string;
};
type Target = {
  id: string;
  label: string;
  revision: number;
  active?: { batch_id: string; version_id: string; locked: boolean; follow_official?: boolean; selector: ReferenceSelector };
};
type Batch = { id: string; published_at?: number; effective_at: number; failure?: string };
type Purpose = "retail" | "procurement";

const path = "/api/v1/admin/price-reference";

function selectorLabel(item: ReferenceSelector) {
  return [item.vendor, item.model, item.region, item.service_tier, item.modality, item.currency].join(" · ");
}

export function ReferencePublicationForm({ version, selectors, ta }: {
  version: string;
  selectors: ReferenceSelector[];
  ta: (key: AdminMessageKey) => string;
}) {
  const [purpose, setPurpose] = useState<Purpose>("retail");
  const [targets, setTargets] = useState<Target[]>([]);
  const [targetID, setTargetID] = useState("");
  const [identity, setIdentity] = useState("");
  const [reason, setReason] = useState("");
  const [effectiveAt, setEffectiveAt] = useState("");
  const [locked, setLocked] = useState(false);
  const [follows, setFollows] = useState(false);
  const [unlock, setUnlock] = useState(false);
  const [batch, setBatch] = useState<Batch | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const target = targets.find((row) => row.id === targetID);
  const selector = selectors.find((row) => selectorLabel(row) === identity);
  const pendingBatch = batch && !batch.published_at && !batch.failure ? batch.id : "";
  const publishedAt = batch?.published_at;

  useEffect(() => {
    let active = true;
    void apiRequest<{ data: Target[] }>(`${path}/bindings?purpose=${purpose}`).then(({ data }) => {
      if (active) setTargets(data);
    }).catch((err: Error) => { if (active) setError(err.message); });
    return () => { active = false; };
  }, [purpose, publishedAt]);

  useEffect(() => {
    if (!pendingBatch) return;
    let active = true;
    const timer = window.setInterval(() => {
      void apiRequest<Batch>(`${path}/batches/${encodeURIComponent(pendingBatch)}`)
        .then((current) => { if (active) setBatch(current); })
        .catch((err: Error) => { if (active) setError(err.message); });
    }, 15_000);
    return () => { active = false; window.clearInterval(timer); };
  }, [pendingBatch]);

  async function publish() {
    if (!target || !selector) return;
    setError("");
    setBusy(true);
    try {
      setBatch(await apiRequest<Batch>(`${path}/batches`, {
        method: "POST",
        body: {
          reason,
          effective_at: effectiveAt ? Math.floor(new Date(effectiveAt).getTime() / 1000) : 0,
          items: [{ purpose, target_id: target.id, target_revision: target.revision, previous_id: target.active?.batch_id ?? "",
            selector, version_id: version, locked, unlock, follow_official: purpose === "procurement" && !locked && follows }],
        },
      }));
      setReason("");
      setUnlock(false);
    } catch (err) {
      setError(err instanceof Error ? err.message : ta("commerceLoadFailed"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form aria-label={ta("priceReferencePublish")} className="space-y-3 border-t border-border pt-4" aria-busy={busy} onSubmit={(event) => {
      event.preventDefault();
      void publish();
    }}>
      <h3 className="font-semibold">{ta("priceReferencePublish")}</h3>
      <div className="grid gap-3 sm:grid-cols-2">
        <Select aria-label={ta("priceReferencePurpose")} value={purpose} onChange={(value) => {
          setTargetID(""); setTargets([]); setUnlock(false); setFollows(false); setError(""); setPurpose(value === "retail" ? "retail" : "procurement");
        }}>
          <SelectOption value="retail">{ta("priceReferenceRetail")}</SelectOption>
          <SelectOption value="procurement">{ta("priceReferenceProcurement")}</SelectOption>
        </Select>
        <select className="min-h-9 min-w-0 rounded-md border border-border bg-input-bg px-2 text-sm text-fg" aria-label={ta("priceReferenceTarget")} value={targetID} onChange={(event) => {
          const value = event.target.value;
          setTargetID(value);
          setUnlock(false);
          const active = targets.find((row) => row.id === value)?.active;
          setLocked(!!active?.locked);
          setFollows(!!active?.follow_official);
        }}>
          <option value="" disabled>{ta("priceReferenceTarget")}</option>
          {targets.map((row) => <option key={row.id} value={row.id}>{row.label === row.id ? row.id : `${row.label} · ${row.id}`}</option>)}
        </select>
      </div>
      <select className="min-h-9 w-full min-w-0 rounded-md border border-border bg-input-bg px-2 text-sm text-fg"
        aria-label={ta("priceReferenceIdentity")} value={identity} onChange={(event) => setIdentity(event.target.value)}>
        <option value="" disabled>{ta("priceReferenceIdentity")}</option>
        {selectors.map((row) => <option key={selectorLabel(row)} value={selectorLabel(row)}>{selectorLabel(row)}</option>)}
      </select>
      {target?.active ? <p className="break-words text-sm text-fg-2">
        {ta("priceReferenceActive")} {selectorLabel(target.active.selector)} · {target.active.version_id}
      </p> : null}
      <div className="grid gap-3 sm:grid-cols-2">
        <label className="space-y-1 text-sm">
          <span>{ta("priceReferenceReason")}</span>
          <Input value={reason} onChange={(event) => setReason(event.target.value)} required maxLength={256} />
        </label>
        <label className="space-y-1 text-sm">
          <span>{ta("priceReferenceEffectiveAt")}</span>
          <Input type="datetime-local" value={effectiveAt} onChange={(event) => setEffectiveAt(event.target.value)} />
        </label>
      </div>
      <div className="flex flex-wrap gap-4 text-sm">
        <label className="flex items-center gap-2">
          <input type="checkbox" checked={locked} onChange={(event) => setLocked(event.target.checked)} />
          {ta("priceReferenceLock")}
        </label>
        {purpose === "procurement" && !locked ? <label className="flex items-center gap-2">
          <input type="checkbox" checked={follows} onChange={(event) => setFollows(event.target.checked)} />
          {ta("referenceTrackOfficial")}
        </label> : null}
        {target?.active?.locked || target?.active?.follow_official && (!follows || locked) ? <label className="flex items-center gap-2">
          <input type="checkbox" checked={unlock} onChange={(event) => setUnlock(event.target.checked)} />
          {ta(target.active.locked ? "priceReferenceUnlock" : "referenceStopTracking")}
        </label> : null}
      </div>
      <Button type="submit" variant="primary" disabled={!target || !selector || !reason.trim() || busy}>
        {ta(effectiveAt ? "priceReferenceSchedule" : "priceReferencePublish")}
      </Button>
      {batch ? <p role="status" className="break-words text-sm">
        {ta(batch.failure ? "referenceActivationRejected" : batch.published_at ? "priceReferencePublished" : "priceReferenceScheduled")} · {batch.id}
        {batch.failure ? ` · ${batch.failure}` : null}
      </p> : null}
      {error ? <p role="alert" className="break-words text-sm text-negative-fg">{error}</p> : null}
    </form>
  );
}
