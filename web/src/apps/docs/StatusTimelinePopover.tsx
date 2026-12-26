import { X } from "lucide-react";
import { type RefObject, useLayoutEffect, useState } from "react";
import { popupClass } from "@/components/ui/control-styles";
import type { StorefrontKey } from "@/i18n/storefront";
import { cn } from "@/lib/cn";
import {
  type AnchorRect,
  type PopoverPlacement,
  type StatusBucket,
  type StatusFormatters,
  type StatusState,
  computePopoverPosition,
  formatBucketRange,
} from "./status-timeline-utils";

const DEFAULT_POPOVER_WIDTH = 288;
const DEFAULT_POPOVER_HEIGHT = 128;

export function StatusTimelinePopover({
  popoverRef,
  componentName,
  bucket,
  anchorRect,
  pinned,
  timeZoneLabel,
  formatters,
  stateLabels,
  stateColors,
  t,
  onClose,
  onMouseEnter,
  onMouseLeave,
  onShowIncident,
}: {
  popoverRef: RefObject<HTMLDivElement | null>;
  componentName: string;
  bucket: StatusBucket;
  anchorRect: AnchorRect;
  pinned: boolean;
  timeZoneLabel: string;
  formatters: StatusFormatters;
  stateLabels: Record<StatusState, StorefrontKey>;
  stateColors: Record<StatusState, string>;
  t: (key: StorefrontKey) => string;
  onClose: () => void;
  onMouseEnter: () => void;
  onMouseLeave: (relatedTarget: EventTarget | null) => void;
  onShowIncident: (id: string) => void;
}) {
  const [size, setSize] = useState({ width: DEFAULT_POPOVER_WIDTH, height: DEFAULT_POPOVER_HEIGHT });

  useLayoutEffect(() => {
    const el = popoverRef.current;
    if (!el) return;
    const rect = el.getBoundingClientRect();
    if (rect.width > 0 && rect.height > 0) {
      setSize((prev) =>
        Math.abs(prev.width - rect.width) > 1 || Math.abs(prev.height - rect.height) > 1
          ? { width: rect.width, height: rect.height }
          : prev,
      );
    }
  }, [popoverRef, bucket.starts_at, bucket.event_ids?.length, pinned]);

  const placement: PopoverPlacement = computePopoverPosition(
    anchorRect,
    { width: Math.max(DEFAULT_POPOVER_WIDTH, Math.min(size.width, 320)), height: size.height },
    { width: window.innerWidth, height: window.innerHeight },
  );

  const rangeText = formatBucketRange(bucket.starts_at, formatters);

  return (
    <div
      ref={popoverRef}
      role="dialog"
      aria-modal="false"
      aria-label={`${componentName} · ${rangeText}`}
      data-testid="status-timeline-popover"
      data-pinned={pinned ? "true" : "false"}
      data-placement={placement.placement}
      style={{
        position: "fixed",
        left: `${placement.left}px`,
        top: `${placement.top}px`,
        width: `${placement.width}px`,
      }}
      onMouseEnter={onMouseEnter}
      onMouseLeave={(event) => onMouseLeave(event.relatedTarget)}
      className={cn(popupClass, "p-3 text-xs")}
    >
      <div className="flex items-start justify-between gap-2">
        <div className="min-w-0">
          <div className="break-words font-medium text-fg">{componentName}</div>
          <div className="mt-0.5 tabular-nums text-fg-2">{rangeText}</div>
        </div>
        {pinned ? (
          <button
            type="button"
            aria-label={t("sfStatusCloseDetails")}
            onClick={onClose}
            className="shrink-0 rounded p-0.5 text-fg-2 hover:bg-hover hover:text-fg focus-visible:outline-2 focus-visible:outline-offset-1"
          >
            <X className="size-3.5" aria-hidden="true" />
          </button>
        ) : null}
      </div>

      <div className="mt-2 flex flex-wrap items-center gap-1.5 font-medium text-fg">
        <span aria-hidden="true" className={`size-2 shrink-0 rounded-sm ${stateColors[bucket.state]}`} />
        <span>{t(stateLabels[bucket.state])}</span>
      </div>

      <dl className="mt-2 grid grid-cols-2 gap-x-3 gap-y-1 text-fg-2">
        <div>
          <dt className="sr-only">{t("sfStatusCoverage")}</dt>
          <dd className="tabular-nums">
            {t("sfStatusCoverage")} <span className="font-medium text-fg">{bucket.covered_minutes}</span>
          </dd>
        </div>
        <div>
          <dt className="sr-only">{t("sfStatusImpact")}</dt>
          <dd className="tabular-nums">
            {t("sfStatusImpact")} <span className="font-medium text-fg">{bucket.impact_minutes}</span>
          </dd>
        </div>
      </dl>

      {bucket.event_ids?.length ? (
        <div className="mt-2 flex flex-wrap gap-2 border-t border-border pt-2">
          {bucket.event_ids.map((id, index) => (
            <button
              key={id}
              type="button"
              className="text-accent-fg underline hover:text-fg focus-visible:outline-2 focus-visible:outline-offset-1"
              onClick={() => onShowIncident(id)}
            >
              {t("sfStatusIncidents")} {index + 1}
            </button>
          ))}
        </div>
      ) : null}

      <div className="mt-2 flex flex-wrap items-center justify-between gap-1 border-t border-border pt-1.5 text-[11px] text-fg-2">
        <span className="truncate">{timeZoneLabel}</span>
        {pinned ? <span>{t("sfStatusPinnedHint")}</span> : null}
      </div>
    </div>
  );
}
