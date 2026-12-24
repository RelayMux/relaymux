import { useEffect, useRef, useState } from "react";
import { Panel } from "@/components/ui";
import { useI18n } from "@/i18n";
import { type StorefrontKey, useStorefrontText } from "@/i18n/storefront";

type State = "unknown" | "operational" | "degraded" | "outage" | "maintenance";
type Bucket = { starts_at: number; state: State; covered_minutes: number; impact_minutes: number; event_ids?: string[] };
type Component = {
  id: string;
  name?: string;
  group: string;
  state: State;
  buckets: Bucket[];
  metrics: { first_token_p50_ms?: number; output_p50_tps?: number; completion_p50_ms?: number };
};
type Incident = { id: string; component: string; state: State; starts_at: number; ends_at?: number };
type Maintenance = { id: string; component: string; starts_at: number; ends_at: number; message: string };
type Snapshot = { checked_at: number; stale: boolean; status: State; components: Component[]; incidents: Incident[]; maintenance?: Maintenance[] };
type Translate = (key: StorefrontKey) => string;
const url = "/api/v1/public/status/v1";

const stateLabels: Record<State, StorefrontKey> = {
  unknown: "sfStatusUnknown", operational: "sfOperational", degraded: "sfDegraded",
  outage: "sfStatusOutage", maintenance: "sfStatusMaintenance",
};
const stateColors: Record<State, string> = {
  unknown: "bg-fg-3/25", operational: "bg-positive-fg", degraded: "bg-warning-fg",
  outage: "bg-negative-fg", maintenance: "bg-accent-fg",
};
const componentNames: Partial<Record<string, StorefrontKey>> = {
  gateway: "sfStatusGateway", console: "sfStatusConsole", billing: "sfStatusBilling", "group:llm": "sfStatusLLM",
  "group:image": "sfStatusImage", "group:video": "sfStatusVideo", "group:audio": "sfStatusAudio",
  "group:embedding": "sfStatusEmbedding", "group:rerank": "sfStatusRerank",
};

function eventDuration(event: Incident, checkedAt: number) {
  const minutes = Math.max(0, Math.floor(((event.ends_at ?? checkedAt) - event.starts_at) / 60));
  const hours = Math.floor(minutes / 60);
  return (hours ? hours + " h " : "") + minutes % 60 + " min";
}

function componentLabel(c: Component, t: Translate) {
  const key = componentNames[c.id];
  return c.name || (key ? t(key) : c.id.replace(/^model:/, ""));
}

function useTimeline() {
  const [snap, setSnap] = useState<Snapshot | null>(null);
  useEffect(() => {
    let controller: AbortController | undefined;
    function refresh() {
      if (document.visibilityState === "hidden") return;
      controller?.abort();
      controller = new AbortController();
      const { signal } = controller;
      void fetch(url, { signal, credentials: "omit", cache: "no-store" }).then(async (res) => {
        if (!res.ok) throw new Error("HTTP response failed");
        const next = await res.json() as Snapshot;
        if (!signal.aborted) setSnap(next);
      }).catch(() => {
        if (!signal.aborted) setSnap((previous) => previous && { ...previous, stale: true, status: "unknown" });
      });
    }
    refresh();
    const timer = window.setInterval(refresh, 30_000);
    document.addEventListener("visibilitychange", refresh);
    return () => {
      controller?.abort();
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", refresh);
    };
  }, []);
  return snap;
}

export function StatusTimeline() {
  const t = useStorefrontText();
  const { locale } = useI18n();
  const snap = useTimeline();
  const format = new Intl.DateTimeFormat(locale, { dateStyle: "medium", timeStyle: "short", timeZone: "UTC" });
  const date = (unix: number) => format.format(unix * 1000) + " UTC";
  const components = snap?.components ?? [];
  const groups = components.filter((c) => c.group === "modality");
  const affected = (c: Component) => c.state === "degraded" || c.state === "outage";
  const events = [...(snap?.incidents ?? [])].sort((a, b) => Number(!!a.ends_at) - Number(!!b.ends_at) || b.starts_at - a.starts_at);
  function showIncident(id: string) {
    const incident = document.getElementById(id);
    if (incident instanceof HTMLDetailsElement) {
      incident.open = true;
      incident.focus();
      incident.scrollIntoView({ block: "nearest" });
    }
  }

  return (
    <Panel bodyPadding="default">
      <div className="flex flex-wrap justify-between gap-2">
        <h2 className="text-base font-semibold">{t("sfStatusTimeline")}</h2>
        <a className="text-sm text-accent-fg underline" href={url}>{t("sfStatusAPILink")}</a>
      </div>
      <p className="mt-1 text-xs text-fg-2">{t("sfStatusHistoryNote")}</p>
      {snap?.stale ? <p role="status" className="my-2 text-warning-fg">{t("sfStatusSnapshotStale")}</p> : null}
      {(snap?.maintenance ?? []).filter((window) => window.ends_at >= (snap?.checked_at ?? 0)).map((window) => {
        const component = components.find((row) => row.id === window.component);
        return component ? <details key={window.id} className="mt-2 rounded border border-border p-2 text-sm">
          <summary className="cursor-pointer">{t("sfStatusMaintenance")} · {componentLabel(component, t)}</summary>
          <p className="text-fg-2">{date(window.starts_at)} – {date(window.ends_at)}</p>
          <p className="whitespace-pre-wrap break-words">{window.message}</p>
        </details> : null;
      })}
      {events.filter((event) => !event.ends_at).map((event) => {
        const c = components.find((row) => row.id === event.component);
        return c ? <details key={event.id} id={event.id} tabIndex={-1} className="mt-2 rounded border border-border p-2 text-sm">
          <summary className="cursor-pointer">{componentLabel(c, t)} · {t(stateLabels[event.state])} · {t("sfStatusActive")}</summary>
          <p className="mt-1 text-fg-2">{date(event.starts_at)} · {eventDuration(event, snap?.checked_at ?? 0)}</p>
        </details> : null;
      })}
      <div className="my-3 flex flex-wrap gap-x-3 gap-y-1 text-xs">
        {(Object.keys(stateLabels) as State[]).map((state) => <span key={state} className="flex items-center gap-1.5">
          <span aria-hidden className={`size-2 rounded ${stateColors[state]}`} />{t(stateLabels[state])}
        </span>)}
      </div>
      {components.length ? <>
        <h3 className="mt-4 text-sm font-semibold">{t("sfStatusPlatform")}</h3>
        {components.filter((c) => c.group === "platform").map((c) => <StatusRow key={c.id} c={c} t={t} date={date} showIncident={showIncident} />)}
        {groups.length ? <h3 className="mt-5 text-sm font-semibold">{t("sfStatusModels")}</h3> : null}
        {groups.map((group) => <div key={group.id}>
          <StatusRow c={group} t={t} date={date} showIncident={showIncident} />
          <details className="ml-3 border-l border-border pl-3" open={affected(group)}>
            <summary className="cursor-pointer py-1 text-sm text-accent-fg">{componentLabel(group, t)}</summary>
            {components.filter((c) => c.group === group.id.slice(6)).sort((a, b) => Number(affected(b)) - Number(affected(a))).map((c) =>
              <StatusRow key={c.id} c={c} t={t} date={date} showIncident={showIncident} />)}
          </details>
        </div>)}
      </> : <p role="status" className="text-sm text-fg-2">{t(stateLabels.unknown)}</p>}
      <section className="mt-5 space-y-2" aria-labelledby="status-incidents">
        <h3 id="status-incidents" className="text-sm font-semibold">{t("sfStatusIncidents")}</h3>
        {events.filter((event) => event.ends_at).map((event) => {
          const c = components.find((row) => row.id === event.component);
          return c ? <details key={event.id} id={event.id} tabIndex={-1} className="rounded border border-border p-2 text-sm">
            <summary className="cursor-pointer">{componentLabel(c, t)} · {t(stateLabels[event.state])} · {t(event.ends_at ? "sfStatusResolved" : "sfStatusActive")}</summary>
            <p className="mt-1 text-fg-2">{date(event.starts_at)}{event.ends_at ? ` – ${date(event.ends_at)}` : ""} · {eventDuration(event, snap?.checked_at ?? 0)}</p>
          </details> : null;
        })}
        {snap?.checked_at && !events.length ? <p className="text-sm text-fg-2">{t("sfStatusHistoryEmpty")}</p> : null}
      </section>
    </Panel>
  );
}

function StatusRow({ c, t, date, showIncident }: { c: Component; t: Translate; date: (unix: number) => string; showIncident: (id: string) => void }) {
  const [selected, setSelected] = useState<number | null>(null);
  const [focused, setFocused] = useState(c.buckets.length - 1);
  const ticks = useRef<Array<HTMLButtonElement | null>>([]);
  const bucket = selected == null ? null : c.buckets[selected];
  return <div className="min-w-0 space-y-1.5 border-b border-border py-2">
    <div className="flex flex-wrap items-baseline justify-between gap-2 text-sm">
      <span className="min-w-0 break-words font-medium">{componentLabel(c, t)}</span>
      <span className="text-xs text-fg-2">{t(stateLabels[c.state])}</span>
    </div>
    <div className="overflow-x-auto">
      <div className="flex min-w-[28rem] gap-[2px]" role="group" aria-label={componentLabel(c, t)}>
        {c.buckets.map((b, index) => {
          const label = `${date(b.starts_at)} – ${date(b.starts_at + 10_800)} · ${t(stateLabels[b.state])} · ${t("sfStatusImpact")} ${b.impact_minutes}`;
          return <button key={b.starts_at} type="button" aria-label={label} title={label} aria-pressed={index === selected}
            tabIndex={index === focused ? 0 : -1} ref={(el) => { ticks.current[index] = el; }}
            onFocus={() => { setFocused(index); setSelected(index); }} onMouseEnter={() => setSelected(index)} onClick={() => setSelected(index)}
            onKeyDown={(event) => {
              if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
              event.preventDefault();
              const next = Math.max(0, Math.min(c.buckets.length - 1, index + (event.key === "ArrowLeft" ? -1 : 1)));
              ticks.current[next]?.focus();
              setSelected(next);
            }}
            className={`h-5 min-w-1 flex-1 rounded-[2px] outline-offset-1 focus-visible:outline-2 ${stateColors[b.state]}`} />;
        })}
      </div>
    </div>
    {bucket ? <div aria-live="polite" className="flex flex-wrap gap-x-3 gap-y-1 text-xs text-fg-2">
      <span>{date(bucket.starts_at)} – {date(bucket.starts_at + 10_800)} · {t(stateLabels[bucket.state])}</span>
      <span>{t("sfStatusCoverage")} {bucket.covered_minutes}</span><span>{t("sfStatusImpact")} {bucket.impact_minutes}</span>
      {bucket.event_ids?.map((id, index) => <button key={id} type="button" className="text-accent-fg underline" onClick={() => showIncident(id)}>
        {t("sfStatusIncidents")} {index + 1}
      </button>)}
    </div> : null}
    <div className="flex flex-wrap gap-2 text-xs text-fg-2">
      {c.metrics.first_token_p50_ms == null ? null : <span>{t("sfStatusTTFT")} {c.metrics.first_token_p50_ms} ms</span>}
      {c.metrics.output_p50_tps == null ? null : <span>{t("sfStatusTPS")} {c.metrics.output_p50_tps.toFixed(1)}</span>}
      {c.metrics.completion_p50_ms == null ? null : <span>{t("sfStatusCompletion")} {c.metrics.completion_p50_ms} ms</span>}
    </div>
  </div>;
}
