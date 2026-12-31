import { ChevronDown, ChevronRight } from "lucide-react";
import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Panel } from "@/components/ui";
import { useI18n } from "@/i18n";
import { type StorefrontKey, useStorefrontText } from "@/i18n/storefront";
import { StatusTimelinePopover } from "./StatusTimelinePopover";
import {
  type AnchorRect, type BucketRef, type BucketSelectionState, EMPTY_BUCKET_SELECTION,
  type StatusComponent, type StatusIncident, type StatusSnapshot, type StatusState,
  clearBuckets, createStatusFormatters, formatEventDuration, formatLocalTimeZoneLabel,
  getActiveBucket, hoverBucket, leaveBucket, navigateBucket, resolveLocalTimeZone,
  sameBucketRef, shouldShowComponentStateLabel, togglePinBucket,
} from "./status-timeline-utils";

type Translate = (key: StorefrontKey) => string;
type RowHandlers = {
  onHover: (ref: BucketRef, el: HTMLButtonElement) => void;
  onFocus: (ref: BucketRef, el: HTMLButtonElement) => void;
  onLeave: (ref: BucketRef, relatedTarget: EventTarget | null) => void;
  onBlur: (ref: BucketRef, relatedTarget: EventTarget | null) => void;
  onTogglePin: (ref: BucketRef, el: HTMLButtonElement) => void;
  onNavigate: (ref: BucketRef, el: HTMLButtonElement) => void;
};

const url = "/api/v1/public/status/v1";
const HOVER_CLOSE_DELAY_MS = 90;

const stateLabels: Record<StatusState, StorefrontKey> = {
  unknown: "sfStatusUnknown", operational: "sfOperational", degraded: "sfDegraded",
  outage: "sfStatusOutage", maintenance: "sfStatusMaintenance",
};
const bucketStateLabels: Record<StatusState, StorefrontKey> = {
  unknown: "sfStatusNoData", operational: "sfOperational", degraded: "sfDegraded",
  outage: "sfStatusOutage", maintenance: "sfStatusMaintenance",
};
const legendStates: StatusState[] = ["operational", "degraded", "outage", "maintenance", "unknown"];
const stateColors: Record<StatusState, string> = {
  unknown: "bg-fg-3/25", operational: "bg-positive-fg", degraded: "bg-warning-fg",
  outage: "bg-negative-fg", maintenance: "bg-accent-fg",
};
const componentNames: Partial<Record<string, StorefrontKey>> = {
  gateway: "sfStatusGateway", console: "sfStatusConsole", billing: "sfStatusBilling",
  "group:llm": "sfStatusLLM", "group:image": "sfStatusImage", "group:video": "sfStatusVideo",
  "group:audio": "sfStatusAudio", "group:embedding": "sfStatusEmbedding", "group:rerank": "sfStatusRerank",
};

const componentLabel = (c: StatusComponent, t: Translate) => {
  const key = componentNames[c.id];
  return c.name || (key ? t(key) : c.id.replace(/^model:/, ""));
};
const isAffected = (c: StatusComponent) => c.state === "degraded" || c.state === "outage";
const readAnchorRect = (el: HTMLElement): AnchorRect => {
  const r = el.getBoundingClientRect();
  return { top: r.top, bottom: r.bottom, left: r.left, right: r.right, width: r.width, height: r.height };
};

function useTimeline() {
  const [snap, setSnap] = useState<StatusSnapshot | null>(null);
  const etagRef = useRef<string | null>(null);

  useEffect(() => {
    let controller: AbortController | undefined;
    function refresh() {
      if (document.visibilityState === "hidden") return;
      controller?.abort();
      controller = new AbortController();
      const { signal } = controller;
      const headers: Record<string, string> = etagRef.current ? { "If-None-Match": etagRef.current } : {};
      void fetch(url, { signal, credentials: "omit", cache: "no-store", headers })
        .then(async (res) => {
          if (res.status === 304) return;
          if (!res.ok) throw new Error("HTTP response failed");
          const nextEtag = res.headers.get("etag");
          if (nextEtag) etagRef.current = nextEtag;
          const next = (await res.json()) as StatusSnapshot;
          if (!signal.aborted) setSnap(next);
        })
        .catch(() => {
          if (!signal.aborted) {
            etagRef.current = null;
            setSnap((prev) => prev && { ...prev, stale: true, status: "unknown" });
          }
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

  const timeZone = useMemo(() => resolveLocalTimeZone(), []);
  const formatters = useMemo(() => createStatusFormatters(locale, timeZone), [locale, timeZone]);
  const formatDate = useCallback((unix: number) => formatters.dateTime.format(unix * 1000), [formatters]);
  const checkedAt = snap?.checked_at ?? 0;
  const timeZoneLabel = useMemo(
    () => formatLocalTimeZoneLabel(checkedAt ? new Date(checkedAt * 1000) : new Date(), timeZone),
    [checkedAt, timeZone],
  );

  const components = useMemo(() => snap?.components ?? [], [snap?.components]);
  const componentMap = useMemo(() => new Map(components.map((c) => [c.id, c])), [components]);
  const platformComponents = useMemo(() => components.filter((c) => c.group === "platform"), [components]);
  const groups = useMemo(() => components.filter((c) => c.group === "modality"), [components]);
  const childrenByGroup = useMemo(() => {
    const map = new Map<string, StatusComponent[]>();
    for (const group of groups) {
      const modality = group.id.slice(6);
      map.set(
        group.id,
        components.filter((c) => c.group === modality).sort((a, b) => Number(isAffected(b)) - Number(isAffected(a))),
      );
    }
    return map;
  }, [components, groups]);

  const events: StatusIncident[] = useMemo(
    () => [...(snap?.incidents ?? [])].sort((a, b) => Number(Boolean(a.ends_at)) - Number(Boolean(b.ends_at)) || b.starts_at - a.starts_at),
    [snap?.incidents],
  );

  const [groupOverrides, setGroupOverrides] = useState<Record<string, boolean>>({});
  const [selection, setSelection] = useState<BucketSelectionState>(EMPTY_BUCKET_SELECTION);
  const [pinnedAnchorRect, setPinnedAnchorRect] = useState<AnchorRect | null>(null);
  const [hoveredAnchorRect, setHoveredAnchorRect] = useState<AnchorRect | null>(null);

  const pinnedAnchorElRef = useRef<HTMLButtonElement | null>(null);
  const hoveredAnchorElRef = useRef<HTMLButtonElement | null>(null);
  const pinnedBucketRef = useRef<BucketRef | null>(null);
  const hoveredBucketRef = useRef<BucketRef | null>(null);
  const popoverElRef = useRef<HTMLDivElement | null>(null);
  const hideTimerRef = useRef<number | null>(null);
  const suppressFocusRef = useRef(false);

  pinnedBucketRef.current = selection.pinned;
  hoveredBucketRef.current = selection.hovered;

  const cancelHideTimer = useCallback(() => {
    if (hideTimerRef.current !== null) {
      window.clearTimeout(hideTimerRef.current);
      hideTimerRef.current = null;
    }
  }, []);

  const clearHoveredAnchor = useCallback(() => {
    hoveredAnchorElRef.current = null;
    hoveredBucketRef.current = null;
    setHoveredAnchorRect(null);
  }, []);

  const clearPinnedAnchor = useCallback(() => {
    pinnedAnchorElRef.current = null;
    pinnedBucketRef.current = null;
    setPinnedAnchorRect(null);
  }, []);

  const refreshPinnedAnchor = useCallback(() => {
    const el = pinnedAnchorElRef.current;
    if (!el || !el.isConnected) {
      if (pinnedBucketRef.current) {
        clearPinnedAnchor();
        setSelection((prev) => (prev.pinned ? { pinned: null, hovered: prev.hovered } : prev));
      }
      return;
    }
    setPinnedAnchorRect(readAnchorRect(el));
  }, [clearPinnedAnchor]);

  const dismissSelection = useCallback((restoreFocus = false) => {
    cancelHideTimer();
    const target = restoreFocus
      ? (hoveredBucketRef.current ? hoveredAnchorElRef.current : pinnedAnchorElRef.current)
      : null;
    clearHoveredAnchor();
    clearPinnedAnchor();
    setSelection(clearBuckets());
    if (target && target.isConnected && document.activeElement !== target) {
      suppressFocusRef.current = true;
      try {
        target.focus();
      } finally {
        suppressFocusRef.current = false;
      }
    }
  }, [cancelHideTimer, clearHoveredAnchor, clearPinnedAnchor]);

  const rowHandlers = useMemo<RowHandlers>(() => {
    const activateHover = (ref: BucketRef, el: HTMLButtonElement) => {
      cancelHideTimer();
      hoveredAnchorElRef.current = el;
      hoveredBucketRef.current = ref;
      setHoveredAnchorRect(readAnchorRect(el));
      setSelection((prev) => hoverBucket(prev, ref));
    };
    const releaseHover = (ref: BucketRef) => {
      if (sameBucketRef(hoveredBucketRef.current, ref)) {
        clearHoveredAnchor();
        if (pinnedBucketRef.current) refreshPinnedAnchor();
      }
      setSelection((prev) => leaveBucket(prev, ref));
    };
    return {
      onHover: activateHover,
      onFocus: (ref, el) => {
        if (suppressFocusRef.current) return;
        activateHover(ref, el);
      },
      onLeave: (ref, relatedTarget) => {
        if (relatedTarget instanceof Node && popoverElRef.current?.contains(relatedTarget)) return;
        cancelHideTimer();
        hideTimerRef.current = window.setTimeout(() => {
          hideTimerRef.current = null;
          releaseHover(ref);
        }, HOVER_CLOSE_DELAY_MS);
      },
      onBlur: (ref, relatedTarget) => {
        if (relatedTarget instanceof Node && popoverElRef.current?.contains(relatedTarget)) return;
        cancelHideTimer();
        releaseHover(ref);
      },
      onTogglePin: (ref, el) => {
        cancelHideTimer();
        clearHoveredAnchor();
        if (sameBucketRef(pinnedBucketRef.current, ref)) {
          clearPinnedAnchor();
        } else {
          pinnedAnchorElRef.current = el;
          pinnedBucketRef.current = ref;
          setPinnedAnchorRect(readAnchorRect(el));
        }
        setSelection((prev) => togglePinBucket(prev, ref));
      },
      onNavigate: (ref, el) => {
        cancelHideTimer();
        if (pinnedBucketRef.current) {
          pinnedAnchorElRef.current = el;
          pinnedBucketRef.current = ref;
          setPinnedAnchorRect(readAnchorRect(el));
          clearHoveredAnchor();
        } else {
          hoveredAnchorElRef.current = el;
          hoveredBucketRef.current = ref;
          setHoveredAnchorRect(readAnchorRect(el));
        }
        setSelection((prev) => navigateBucket(prev, ref));
      },
    };
  }, [cancelHideTimer, clearHoveredAnchor, clearPinnedAnchor, refreshPinnedAnchor]);

  const handlePopoverMouseLeave = useCallback((relatedTarget: EventTarget | null) => {
    cancelHideTimer();
    if (relatedTarget instanceof Node && hoveredAnchorElRef.current?.contains(relatedTarget)) return;
    if (hoveredBucketRef.current) {
      clearHoveredAnchor();
      if (pinnedBucketRef.current) refreshPinnedAnchor();
    }
    setSelection((prev) => (prev.hovered ? { pinned: prev.pinned, hovered: null } : prev));
  }, [cancelHideTimer, clearHoveredAnchor, refreshPinnedAnchor]);

  const showIncident = useCallback((id: string) => {
    dismissSelection(false);
    const incident = document.getElementById(id);
    if (incident instanceof HTMLDetailsElement) {
      incident.open = true;
      incident.focus();
      incident.scrollIntoView({ block: "nearest" });
    }
  }, [dismissSelection]);

  const activeRef = getActiveBucket(selection);
  const activeAnchorRect = selection.hovered ? hoveredAnchorRect : pinnedAnchorRect;
  const activeComponent = activeRef ? componentMap.get(activeRef.componentId) : undefined;
  const activeBucket = activeComponent?.buckets[activeRef?.index ?? -1];
  const validPopover = Boolean(activeRef && activeComponent && activeBucket && activeBucket.starts_at === activeRef.startsAt && activeAnchorRect);
  const isPinnedActive = Boolean(validPopover && selection.pinned && sameBucketRef(selection.pinned, activeRef));

  useEffect(() => cancelHideTimer, [cancelHideTimer]);

  useEffect(() => {
    if (!activeRef) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        dismissSelection(true);
      }
    };
    const onPointerDown = (event: PointerEvent) => {
      const target = event.target;
      if (!(target instanceof Node) || popoverElRef.current?.contains(target)) return;
      if (target instanceof Element && target.closest('[data-status-bucket="true"]')) return;
      dismissSelection(false);
    };
    let raf = 0;
    const syncPosition = () => {
      if (raf) return;
      raf = window.requestAnimationFrame(() => {
        raf = 0;
        const activeEl = hoveredBucketRef.current ? hoveredAnchorElRef.current : pinnedAnchorElRef.current;
        if (!activeEl || !activeEl.isConnected) return dismissSelection(false);
        if (pinnedAnchorElRef.current?.isConnected) {
          setPinnedAnchorRect(readAnchorRect(pinnedAnchorElRef.current));
        }
        if (hoveredAnchorElRef.current?.isConnected) {
          setHoveredAnchorRect(readAnchorRect(hoveredAnchorElRef.current));
        }
      });
    };
    document.addEventListener("keydown", onKeyDown);
    document.addEventListener("pointerdown", onPointerDown);
    window.addEventListener("scroll", syncPosition, true);
    window.addEventListener("resize", syncPosition);
    return () => {
      if (raf) window.cancelAnimationFrame(raf);
      document.removeEventListener("keydown", onKeyDown);
      document.removeEventListener("pointerdown", onPointerDown);
      window.removeEventListener("scroll", syncPosition, true);
      window.removeEventListener("resize", syncPosition);
    };
  }, [activeRef, dismissSelection]);

  const toggleGroup = useCallback((groupId: string, currentlyExpanded: boolean) => {
    const nextExpanded = !currentlyExpanded;
    setGroupOverrides((prev) => ({ ...prev, [groupId]: nextExpanded }));
    if (nextExpanded) return;
    const childIds = new Set((childrenByGroup.get(groupId) ?? []).map((child) => child.id));
    const pinnedInGroup = Boolean(pinnedBucketRef.current && childIds.has(pinnedBucketRef.current.componentId));
    const hoveredInGroup = Boolean(hoveredBucketRef.current && childIds.has(hoveredBucketRef.current.componentId));
    if (!pinnedInGroup && !hoveredInGroup) return;
    cancelHideTimer();
    if (pinnedInGroup) clearPinnedAnchor();
    if (hoveredInGroup) clearHoveredAnchor();
    if (hoveredInGroup && !pinnedInGroup && pinnedBucketRef.current) refreshPinnedAnchor();
    setSelection((prev) => ({
      pinned: prev.pinned && childIds.has(prev.pinned.componentId) ? null : prev.pinned,
      hovered: prev.hovered && childIds.has(prev.hovered.componentId) ? null : prev.hovered,
    }));
  }, [cancelHideTimer, childrenByGroup, clearHoveredAnchor, clearPinnedAnchor, refreshPinnedAnchor]);

  const pinnedId = selection.pinned?.componentId;
  const pinnedIdx = selection.pinned?.index ?? null;
  const lastCheckedText = checkedAt ? formatDate(checkedAt) : t(stateLabels.unknown);

  return (
    <Panel bodyPadding="default">
      <div className="flex flex-wrap justify-between gap-2">
        <h2 className="text-base font-semibold">{t("sfStatusTimeline")}</h2>
        <a className="text-sm text-accent-fg underline" href={url}>{t("sfStatusAPILink")}</a>
      </div>
      <p className="mt-1 text-xs text-fg-2">{t("sfStatusHistoryNote")}</p>
      {snap?.stale ? <p role="status" className="my-2 text-warning-fg">{t("sfStatusSnapshotStale")}</p> : null}

      {(snap?.maintenance ?? []).filter((w) => w.ends_at >= checkedAt).map((w) => {
        const component = componentMap.get(w.component);
        return component ? (
          <details key={w.id} className="mt-2 rounded border border-border p-2 text-sm">
            <summary className="cursor-pointer">{t("sfStatusMaintenance")} · {componentLabel(component, t)}</summary>
            <p className="text-fg-2">{formatDate(w.starts_at)} – {formatDate(w.ends_at)}</p>
            <p className="whitespace-pre-wrap break-words">{w.message}</p>
          </details>
        ) : null;
      })}

      {events.filter((ev) => !ev.ends_at).map((ev) => {
        const c = componentMap.get(ev.component);
        return c ? (
          <details key={ev.id} id={ev.id} tabIndex={-1} className="mt-2 rounded border border-border p-2 text-sm">
            <summary className="cursor-pointer">{componentLabel(c, t)} · {t(stateLabels[ev.state])} · {t("sfStatusActive")}</summary>
            <p className="mt-1 text-fg-2">{formatDate(ev.starts_at)} · {formatEventDuration(ev.starts_at, ev.ends_at, checkedAt)}</p>
          </details>
        ) : null;
      })}

      <div className="my-3 flex flex-wrap gap-x-3 gap-y-1 text-xs">
        {legendStates.map((state) => (
          <span key={state} className="flex items-center gap-1.5">
            <span aria-hidden="true" className={`size-2 rounded ${stateColors[state]}`} />{t(bucketStateLabels[state])}
          </span>
        ))}
      </div>

      {components.length ? (
        <>
          <div data-testid="status-timeline-ruler" className="mt-2 rounded-md border border-border bg-surface/50 px-3 py-2 text-xs text-fg-2">
            <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1">
              <span className="tabular-nums">{t("sfStatusLastChecked")}: <span className="font-medium text-fg">{lastCheckedText}</span></span>
              <span>{t("sfStatusLocalTime")}: <span className="font-medium text-fg">{timeZoneLabel}</span></span>
            </div>
            <div aria-hidden="true" className="mt-1.5 flex items-center justify-between border-t border-border/70 pt-1.5 text-[11px] tabular-nums">
              <span>{t("sfStatusRulerStart")}</span><span>{t("sfStatusRulerMid")}</span><span>{t("sfStatusRulerNow")}</span>
            </div>
          </div>

          <h3 className="mt-4 text-sm font-semibold">{t("sfStatusPlatform")}</h3>
          {platformComponents.map((c) => (
            <StatusRow key={c.id} c={c} stale={Boolean(snap?.stale)} t={t} pinnedIndex={pinnedId === c.id ? pinnedIdx : null} handlers={rowHandlers} />
          ))}

          {groups.length ? <h3 className="mt-5 text-sm font-semibold">{t("sfStatusModels")}</h3> : null}
          {groups.map((group) => {
            const expanded = groupOverrides[group.id] ?? isAffected(group);
            const children = childrenByGroup.get(group.id) ?? [];
            const panelId = `status-group-${group.id.replace(/[^a-zA-Z0-9_-]/g, "-")}`;
            return (
              <div key={group.id}>
                <StatusRow c={group} stale={Boolean(snap?.stale)} t={t} pinnedIndex={pinnedId === group.id ? pinnedIdx : null} handlers={rowHandlers} />
                {children.length ? (
                  <div className="ml-3 border-l border-border pl-3">
                    <button
                      type="button" aria-expanded={expanded} aria-controls={panelId}
                      data-testid={`status-modality-toggle-${group.id.slice(6)}`}
                      onClick={() => toggleGroup(group.id, expanded)}
                      className="flex cursor-pointer items-center gap-1 py-1 text-sm text-accent-fg hover:text-fg focus-visible:outline-2 focus-visible:outline-offset-1"
                    >
                      {expanded ? <ChevronDown className="size-3.5 shrink-0" aria-hidden="true" /> : <ChevronRight className="size-3.5 shrink-0" aria-hidden="true" />}
                      <span>{componentLabel(group, t)}</span>
                      <span className="text-xs text-fg-2">({children.length})</span>
                    </button>
                    {expanded ? (
                      <div id={panelId}>
                        {children.map((c) => (
                          <StatusRow key={c.id} c={c} stale={Boolean(snap?.stale)} t={t} pinnedIndex={pinnedId === c.id ? pinnedIdx : null} handlers={rowHandlers} />
                        ))}
                      </div>
                    ) : null}
                  </div>
                ) : null}
              </div>
            );
          })}
        </>
      ) : (
        <p role="status" className="text-sm text-fg-2">{t(stateLabels.unknown)}</p>
      )}

      {validPopover && activeComponent && activeBucket && activeAnchorRect ? (
        <StatusTimelinePopover
          popoverRef={popoverElRef} componentName={componentLabel(activeComponent, t)} bucket={activeBucket}
          anchorRect={activeAnchorRect} pinned={isPinnedActive} timeZoneLabel={timeZoneLabel} formatters={formatters}
          stateLabels={bucketStateLabels} stateColors={stateColors} t={t} onClose={() => dismissSelection(true)}
          onMouseEnter={cancelHideTimer} onMouseLeave={handlePopoverMouseLeave} onShowIncident={showIncident}
        />
      ) : null}

      <section className="mt-5 space-y-2" aria-labelledby="status-incidents">
        <h3 id="status-incidents" className="text-sm font-semibold">{t("sfStatusIncidents")}</h3>
        {events.filter((ev) => Boolean(ev.ends_at)).map((ev) => {
          const c = componentMap.get(ev.component);
          return c ? (
            <details key={ev.id} id={ev.id} tabIndex={-1} className="rounded border border-border p-2 text-sm">
              <summary className="cursor-pointer">{componentLabel(c, t)} · {t(stateLabels[ev.state])} · {t(ev.ends_at ? "sfStatusResolved" : "sfStatusActive")}</summary>
              <p className="mt-1 text-fg-2">{formatDate(ev.starts_at)}{ev.ends_at ? ` – ${formatDate(ev.ends_at)}` : ""} · {formatEventDuration(ev.starts_at, ev.ends_at, checkedAt)}</p>
            </details>
          ) : null;
        })}
        {checkedAt && !events.length ? <p className="text-sm text-fg-2">{t("sfStatusHistoryEmpty")}</p> : null}
      </section>
    </Panel>
  );
}

const StatusRow = memo(function StatusRow({ c, stale, t, pinnedIndex, handlers }: {
  c: StatusComponent; stale: boolean; t: Translate; pinnedIndex: number | null; handlers: RowHandlers;
}) {
  const [focused, setFocused] = useState(Math.max(0, c.buckets.length - 1));
  const ticks = useRef<Array<HTMLButtonElement | null>>([]);
  const name = componentLabel(c, t);
  const impactText = t("sfStatusImpact");
  const hasMetrics = c.metrics.first_token_p50_ms != null || c.metrics.output_p50_tps != null || c.metrics.completion_p50_ms != null;
  const showStateLabel = shouldShowComponentStateLabel(c, stale);

  return (
    <div className="min-w-0 space-y-1.5 border-b border-border py-2">
      <div className="flex flex-wrap items-baseline justify-between gap-2 text-sm">
        <span className="min-w-0 break-words font-medium">{name}</span>
        {showStateLabel ? <span className="text-xs text-fg-2">{t(stateLabels[c.state])}</span> : null}
      </div>
      <div className="overflow-x-auto">
        <div className="flex min-w-[28rem] gap-[2px]" role="group" aria-label={name}>
          {c.buckets.map((b, index) => {
            const isPinned = pinnedIndex === index;
            const ref: BucketRef = { componentId: c.id, startsAt: b.starts_at, index };
            return (
              <button
                key={b.starts_at} type="button" data-status-bucket="true"
                aria-label={`${name} · ${index + 1}/${c.buckets.length} · ${t(bucketStateLabels[b.state])} · ${impactText} ${b.impact_minutes}`}
                aria-pressed={isPinned} tabIndex={index === focused ? 0 : -1}
                ref={(el) => { ticks.current[index] = el; }}
                onFocus={(event) => { setFocused(index); handlers.onFocus(ref, event.currentTarget); }}
                onMouseEnter={(event) => handlers.onHover(ref, event.currentTarget)}
                onMouseLeave={(event) => handlers.onLeave(ref, event.relatedTarget)}
                onBlur={(event) => handlers.onBlur(ref, event.relatedTarget)}
                onClick={(event) => handlers.onTogglePin(ref, event.currentTarget)}
                onKeyDown={(event) => {
                  if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
                  event.preventDefault();
                  const next = Math.max(0, Math.min(c.buckets.length - 1, index + (event.key === "ArrowLeft" ? -1 : 1)));
                  const nextBucket = c.buckets[next];
                  const nextEl = ticks.current[next];
                  if (nextBucket && nextEl) {
                    setFocused(next);
                    nextEl.focus();
                    handlers.onNavigate({ componentId: c.id, startsAt: nextBucket.starts_at, index: next }, nextEl);
                  }
                }}
                className={`h-5 min-w-1 flex-1 rounded-[2px] outline-offset-1 focus-visible:outline-2 ${isPinned ? "ring-2 ring-accent-fg ring-offset-1 ring-offset-card" : ""} ${stateColors[b.state]}`}
              />
            );
          })}
        </div>
      </div>
      {hasMetrics ? (
        <div className="flex flex-wrap gap-2 text-xs text-fg-2">
          {c.metrics.first_token_p50_ms == null ? null : <span>{t("sfStatusTTFT")} {c.metrics.first_token_p50_ms} ms</span>}
          {c.metrics.output_p50_tps == null ? null : <span>{t("sfStatusTPS")} {c.metrics.output_p50_tps.toFixed(1)}</span>}
          {c.metrics.completion_p50_ms == null ? null : <span>{t("sfStatusCompletion")} {c.metrics.completion_p50_ms} ms</span>}
        </div>
      ) : null}
    </div>
  );
});
