import { useEffect, useState } from "react";
import { Badge, Button, Input, Select, SelectOption } from "@/components/ui";
import { useI18n } from "@/i18n";
import { apiRequest } from "@/lib/api";
import type { AdminMessageKey } from "./i18n";
import { ReferencePublicationForm, type ReferenceSelector } from "./ReferencePublicationForm";
import type { ReferenceSourceSummary, ReferenceVersion } from "./types-reference-sync";

type Translate = (key: AdminMessageKey) => string;
type DiffStatus = "added" | "removed" | "raised" | "lowered" | "changed" | "unchanged";
type DiffPrice = { raw?: string; state: "priced" | "not_applicable" | "missing" | "unsupported"; source_label?: string };
type DiffEntry = {
  key: { vendor: string; model: string; meter: string; context?: string; context_limit?: number; retention_minutes?: number; unit: string; currency: string };
  status: DiffStatus;
  before?: DiffPrice;
  after?: DiffPrice;
};
type Risk = { route_id: string; model_id: string; change: string; assessment: string; dispatch_paused?: boolean };
type Preview = {
  version: ReferenceVersion;
  entries: DiffEntry[];
  total: number;
  offset: number;
  selectors?: ReferenceSelector[];
  risk?: Risk[];
  discovery_conflicts?: DiffEntry["key"][];
  summary: Record<Exclude<DiffStatus, "unchanged">, number> & { coverage_changed: boolean };
};

const apiPath = "/api/v1/admin/price-reference";

const statusKeys: Record<DiffStatus, AdminMessageKey> = {
  added: "priceReferenceAdded",
  removed: "priceReferenceRemoved",
  raised: "priceReferenceRaised",
  lowered: "priceReferenceLowered",
  changed: "priceReferenceChanged",
  unchanged: "priceReferenceUnchanged",
};
const priceKeys: Record<Exclude<DiffPrice["state"], "priced">, AdminMessageKey> = {
  missing: "priceReferenceMissing",
  not_applicable: "priceReferenceNA",
  unsupported: "priceReferenceUnsupported",
};
const meterKeys: Record<string, AdminMessageKey> = {
  input_tokens: "priceReferenceInput",
  output_tokens: "priceReferenceOutput",
  cache_read_tokens: "priceReferenceCacheRead",
  cache_write_tokens: "priceReferenceCacheWrite",
  model: "priceReferenceModel",
};
const riskKeys: Partial<Record<string, AdminMessageKey>> = {
  locked_reference: "referenceRiskLocked",
  fixed_contract: "referenceRiskFixed",
  below_margin_floor: "referenceRiskBelowFloor",
  above_margin_floor: "referenceRiskAboveFloor",
  unmeasurable: "referenceRiskIncompatible",
  incompatible_meters: "referenceRiskIncompatible",
  cost_unavailable: "referenceRiskUnavailable",
};

export function PriceReferenceAuditTab({
  sources,
  busy,
  onMutate,
  ta,
}: {
  sources: ReferenceSourceSummary[];
  busy: boolean;
  onMutate: (action: () => Promise<unknown>) => Promise<void>;
  ta: Translate;
}) {
  const { locale } = useI18n();
  const [selectedSource, setSelectedSource] = useState("openai-standard");
  const [selectedVersion, setSelectedVersion] = useState("");
  const [preview, setPreview] = useState<Preview | null>(null);
  const [model, setModel] = useState("");
  const [changed, setChanged] = useState(false);
  const [offset, setOffset] = useState(0);
  const [reason, setReason] = useState("");
  const [sourceEffectiveAt, setSourceEffectiveAt] = useState("");
  const [previewError, setPreviewError] = useState("");

  const source = sources.find((item) => item.id === selectedSource) ?? sources[0];
  const currentVersion = selectedVersion || source?.state.latest_id || "";
  const latestVersion = source?.versions.find((version) => version.id === source.state.latest_id);
  const versions = latestVersion && source
    ? [latestVersion, ...source.versions.filter((version) => version.id !== latestVersion.id)]
    : source?.versions ?? [];
  const selected = preview?.version.id === currentVersion ? preview : null;
  const dateFormat = new Intl.DateTimeFormat(locale, { dateStyle: "medium", timeStyle: "short" });
  const date = (ts: number) => dateFormat.format(ts * 1000);

  useEffect(() => {
    if (!currentVersion) return;
    let active = true;
    const query = new URLSearchParams({ model, changed: String(changed), offset: String(offset) });
    void apiRequest<Preview>(`${apiPath}/versions/${encodeURIComponent(currentVersion)}?${query}`)
      .then((res) => {
        if (!active) return;
        setPreview(res);
        setPreviewError("");
      })
      .catch((e: Error) => {
        if (active) setPreviewError(e.message);
      });
    return () => { active = false; };
  }, [currentVersion, model, changed, offset, sources]);

  function clearPreview() {
    setPreview(null);
    setPreviewError("");
    setReason("");
    setSourceEffectiveAt("");
    setOffset(0);
  }

  const canVerify = Boolean(
    source?.official &&
    !source.stale &&
    !source.state.last_error &&
    selected &&
    selected.version.id === source.state.latest_id &&
    !selected.version.reviewed_at,
  );

  if (!source) {
    return <p className="text-sm text-fg-2">{ta("priceReferenceEmpty")}</p>;
  }

  return (
    <div className="space-y-4">
      {previewError ? <p role="alert" className="text-sm text-negative-fg">{previewError}</p> : null}

      <div className="flex flex-wrap items-center gap-2">
        <Select
          aria-label={ta("priceReferenceSource")}
          value={source.id}
          disabled={busy}
          onChange={(id) => {
            setSelectedSource(id);
            setSelectedVersion("");
            clearPreview();
          }}
        >
          {sources.map((item) => (
            <SelectOption key={item.id} value={item.id}>
              {ta(item.official ? "priceReferenceOpenAI" : "priceReferenceLiteLLM")}
            </SelectOption>
          ))}
        </Select>
        <a className="text-sm text-accent-fg underline" href={source.url} target="_blank" rel="noreferrer">
          {ta("priceReferenceSource")}
        </a>
        <Button
          variant="secondary"
          size="sm"
          disabled={busy}
          onClick={() => void onMutate(async () => {
            await apiRequest(`${apiPath}/sources/${source.id}/refresh`, { method: "POST" });
            setSelectedVersion("");
            clearPreview();
          })}
        >
          {ta("priceReferenceRefresh")}
        </Button>
        <Button
          variant="secondary"
          size="sm"
          disabled={busy}
          onClick={() => void onMutate(() => apiRequest(`${apiPath}/sources/${source.id}`, {
            method: "PUT",
            body: { enabled: !source.state.enabled },
          }))}
        >
          {ta(source.state.enabled ? "priceReferenceDisable" : "priceReferenceEnable")}
        </Button>
      </div>

      <div className="flex flex-wrap items-center gap-2 text-sm text-fg-2">
        {source.state.last_success ? (
          <span>{ta("priceReferenceLastSuccess")} <time>{date(source.state.last_success)}</time></span>
        ) : (
          <span>{ta("priceReferenceNever")}</span>
        )}
        {source.state.last_success && source.stale ? <Badge tone="warning">{ta("priceReferenceStale")}</Badge> : null}
      </div>

      {source.state.last_error ? <p role="status" className="break-words text-sm text-negative-fg">{source.state.last_error}</p> : null}

      {versions.length > 0 ? (
        <div className="flex flex-wrap items-center gap-3">
          <Select aria-label={ta("priceReferenceVersion")} value={currentVersion} onChange={(id) => { setSelectedVersion(id); clearPreview(); }}>
            {versions.map((version) => (
              <SelectOption key={version.id} value={version.id}>
                {date(version.observed_at)} · {version.digest.slice(0, 8)}
              </SelectOption>
            ))}
          </Select>
          <Input
            aria-label={ta("priceReferenceFilter")}
            placeholder={ta("priceReferenceFilter")}
            value={model}
            onChange={(e) => { setModel(e.target.value); setOffset(0); }}
          />
          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" checked={changed} onChange={(e) => { setChanged(e.target.checked); setOffset(0); }} />
            {ta("priceReferenceChangedOnly")}
          </label>
        </div>
      ) : null}

      {selected ? (
        <>
          <p className="flex flex-wrap items-center gap-2 text-sm text-fg-2">
            <span>{selected.version.entry_count} {ta("priceReferenceEntries")}</span>
            <span>·</span>
            <span>{ta("priceReferenceParser")} {selected.version.parser_version}</span>
            <Badge tone={selected.version.reviewed_at ? "healthy" : "neutral"}>
              {ta(selected.version.reviewed_at ? "priceReferenceVerified" : source.official ? "priceReferenceCandidate" : "priceReferenceDiscovery")}
            </Badge>
          </p>
          {selected.version.review_reason ? <p className="break-words text-sm">{selected.version.review_reason}</p> : null}
          {selected.version.effective_at ? (
            <p className="text-sm text-fg-2">{ta("referenceSourceEffectiveAt")} · <time>{date(selected.version.effective_at)}</time></p>
          ) : null}
          {selected.summary.coverage_changed ? (
            <p role="status" className="text-sm text-negative-fg">{ta("priceReferenceCoverage")}</p>
          ) : null}
          {selected.discovery_conflicts?.length ? (
            <details className="rounded-md border border-border p-2 text-sm">
              <summary className="cursor-pointer">{ta("referenceDiscoveryConflict")} · {selected.discovery_conflicts.length}</summary>
              <ul className="mt-2 space-y-2">
                {selected.discovery_conflicts.map((key) => (
                  <li key={JSON.stringify(key)}>{key.model} · {meterKeys[key.meter] ? ta(meterKeys[key.meter]) : key.meter}</li>
                ))}
              </ul>
            </details>
          ) : null}

          <div className="flex flex-wrap gap-2" aria-live="polite">
            {(["raised", "removed", "lowered", "added", "changed"] as const).map((status) => selected.summary[status] > 0 ? (
              <Badge key={status} tone={status === "raised" || status === "removed" ? "warning" : "neutral"}>
                {ta(statusKeys[status])} {selected.summary[status]}
              </Badge>
            ) : null)}
          </div>

          {selected.risk?.length ? (
            <details className="rounded-md border border-border p-2 text-sm">
              <summary className="cursor-pointer">{ta("referenceRiskTitle")} · {selected.risk.length}</summary>
              <ul className="mt-2 space-y-2">
                {selected.risk.map((row) => (
                  <li key={row.route_id} className="break-words">
                    {row.model_id} · {row.route_id} · {ta(row.change === "increase" ? "priceReferenceRaised" : row.change === "decrease" ? "priceReferenceLowered" : "priceReferenceChanged")} ·{" "}
                    {ta(riskKeys[row.assessment] ?? "referenceRiskReview")}
                    {row.dispatch_paused ? <Badge tone="warning">{ta("referenceDispatchPaused")}</Badge> : null}
                  </li>
                ))}
              </ul>
            </details>
          ) : null}

          <ReferenceEntries selected={selected} official={source.official} ta={ta} />

          {selected.total > 50 ? (
            <div className="flex items-center gap-3 text-sm tabular-mono">
              <Button variant="secondary" size="sm" disabled={selected.offset === 0} onClick={() => setOffset(Math.max(0, selected.offset - 50))}>
                {ta("priceReferencePrevious")}
              </Button>
              <span>{selected.offset + 1}–{selected.offset + selected.entries.length} / {selected.total}</span>
              <Button variant="secondary" size="sm" disabled={selected.offset + 50 >= selected.total} onClick={() => setOffset(selected.offset + 50)}>
                {ta("priceReferenceNext")}
              </Button>
            </div>
          ) : null}

          {canVerify ? (
            <form
              className="flex flex-wrap items-end gap-3"
              onSubmit={(event) => {
                event.preventDefault();
                void onMutate(async () => {
                  await apiRequest(`${apiPath}/versions/${selected.version.id}/verify`, {
                    method: "POST",
                    body: {
                      digest: selected.version.digest,
                      reason,
                      effective_at: sourceEffectiveAt ? Math.floor(new Date(sourceEffectiveAt).getTime() / 1000) : 0,
                    },
                  });
                  setReason("");
                });
              }}
            >
              <label className="min-w-48 flex-1 space-y-1 text-sm">
                <span>{ta("priceReferenceReason")}</span>
                <Input value={reason} maxLength={256} onChange={(event) => setReason(event.target.value)} required />
              </label>
              <label className="space-y-1 text-sm">
                <span>{ta("referenceSourceEffectiveAt")}</span>
                <Input type="datetime-local" value={sourceEffectiveAt} onChange={(event) => setSourceEffectiveAt(event.target.value)} />
              </label>
              <Button type="submit" variant="primary" disabled={busy || !reason.trim()}>
                {ta("priceReferenceVerify")}
              </Button>
            </form>
          ) : null}

          {source.official && selected.version.reviewed_at && selected.selectors?.length ? (
            <ReferencePublicationForm key={selected.version.id} version={selected.version.id} selectors={selected.selectors} ta={ta} />
          ) : null}
        </>
      ) : null}
    </div>
  );
}

function ReferenceEntries({ selected, official, ta }: { selected: Preview; official: boolean; ta: Translate }) {
  const price = (entry?: DiffPrice) => (entry?.state === "priced" ? entry.raw : entry ? ta(priceKeys[entry.state]) : "—");
  if (!selected.entries.length) return <p className="text-sm text-fg-2">{ta("priceReferenceEmpty")}</p>;
  return (
    <div className="overflow-x-auto rounded-lg border border-border">
      <table className="w-full min-w-[520px] text-left text-sm">
        <thead className="border-b border-border bg-surface text-fg-2">
          <tr>
            {(["priceReferenceModel", "priceReferenceDimension", "priceReferenceBefore", "priceReferenceAfter", "priceReferenceChange"] as const).map((key) => (
              <th key={key} scope="col" className="px-2 py-2 font-medium">{ta(key)}</th>
            ))}
          </tr>
        </thead>
        <tbody>
          {selected.entries.map(({ key, before, after, status }) => (
            <tr key={JSON.stringify(key)} className="border-b border-border last:border-b-0 align-top">
              <th scope="row" className="max-w-48 break-all px-2 py-2 font-medium" title={after?.source_label ?? before?.source_label}>
                {key.model}
              </th>
              <td className="px-2 py-2 text-fg-2">
                <div>{ta(meterKeys[key.meter] ?? "priceReferenceModel")}{key.retention_minutes ? ` · ${key.retention_minutes} min` : ""}</div>
                {key.context ? <div>{key.context === "short" ? "≤" : ">"} {key.context_limit?.toLocaleString()}</div> : null}
                <div>{key.unit === "token" ? ta(official ? "priceReferenceUSDPerMillion" : "priceReferenceUSDPerToken") : key.vendor}</div>
              </td>
              <td className="break-all px-2 py-2 tabular-mono">{price(before)}</td>
              <td className="break-all px-2 py-2 tabular-mono">{price(after)}</td>
              <td className="px-2 py-2">{ta(statusKeys[status])}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
