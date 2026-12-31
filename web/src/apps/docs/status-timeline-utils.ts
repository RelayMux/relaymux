export type StatusState = "unknown" | "operational" | "degraded" | "outage" | "maintenance";

export type StatusBucket = {
  starts_at: number;
  state: StatusState;
  covered_minutes: number;
  impact_minutes: number;
  event_ids?: string[];
};

export type StatusComponent = {
  id: string;
  name?: string;
  group: string;
  state: StatusState;
  buckets: StatusBucket[];
  metrics: { first_token_p50_ms?: number; output_p50_tps?: number; completion_p50_ms?: number };
};

export type StatusIncident = {
  id: string;
  component: string;
  state: StatusState;
  starts_at: number;
  ends_at?: number;
};

export type StatusMaintenance = {
  id: string;
  component: string;
  starts_at: number;
  ends_at: number;
  message: string;
};

export type StatusSnapshot = {
  checked_at: number;
  stale: boolean;
  status: StatusState;
  components: StatusComponent[];
  incidents: StatusIncident[];
  maintenance?: StatusMaintenance[];
};

export type BucketRef = {
  componentId: string;
  startsAt: number;
  index: number;
};

export type BucketSelectionState = {
  pinned: BucketRef | null;
  hovered: BucketRef | null;
};

export type AnchorRect = {
  top: number;
  bottom: number;
  left: number;
  right: number;
  width: number;
  height: number;
};

export type ViewportSize = {
  width: number;
  height: number;
};

export type PopoverSize = {
  width: number;
  height: number;
};

export type PopoverPlacement = {
  left: number;
  top: number;
  width: number;
  placement: "above" | "below";
};

export type StatusFormatters = {
  timeZone: string;
  dateTime: Intl.DateTimeFormat;
  shortDateTime: Intl.DateTimeFormat;
  time: Intl.DateTimeFormat;
  dayKey: Intl.DateTimeFormat;
};

export const STATUS_BUCKET_SECONDS = 10_800;

export const EMPTY_BUCKET_SELECTION: BucketSelectionState = {
  pinned: null,
  hovered: null,
};

export function resolveLocalTimeZone(timeZoneOverride?: string): string {
  if (timeZoneOverride && timeZoneOverride.trim()) return timeZoneOverride.trim();
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

export function formatUtcOffsetLabel(date: Date = new Date(), timeZone?: string): string {
  const tz = resolveLocalTimeZone(timeZone);
  try {
    const parts = new Intl.DateTimeFormat("en-US", {
      timeZone: tz,
      timeZoneName: "shortOffset",
    }).formatToParts(date);
    const offset = parts.find((part) => part.type === "timeZoneName")?.value;
    if (offset) {
      return offset === "GMT" || offset === "GMT+0" || offset === "GMT-0" ? "UTC" : offset.replace(/^GMT/, "UTC");
    }
  } catch {
    // Fallback below when runtime lacks shortOffset or rejects an exotic zone.
  }
  const offsetMinutes = -date.getTimezoneOffset();
  if (offsetMinutes === 0) return "UTC";
  const sign = offsetMinutes > 0 ? "+" : "-";
  const abs = Math.abs(offsetMinutes);
  const hours = Math.floor(abs / 60);
  const mins = abs % 60;
  return mins ? `UTC${sign}${hours}:${String(mins).padStart(2, "0")}` : `UTC${sign}${hours}`;
}

export function formatLocalTimeZoneLabel(date: Date = new Date(), timeZone?: string): string {
  const tz = resolveLocalTimeZone(timeZone);
  const offset = formatUtcOffsetLabel(date, tz);
  if (tz.toUpperCase() === "UTC" || tz.toUpperCase() === "ETC/UTC") return "UTC";
  return `${tz} (${offset})`;
}

export function createStatusFormatters(locale: string, timeZone?: string): StatusFormatters {
  const tz = resolveLocalTimeZone(timeZone);
  return {
    timeZone: tz,
    dateTime: new Intl.DateTimeFormat(locale, { dateStyle: "medium", timeStyle: "short", timeZone: tz }),
    shortDateTime: new Intl.DateTimeFormat(locale, {
      month: "short",
      day: "numeric",
      hour: "2-digit",
      minute: "2-digit",
      hour12: false,
      timeZone: tz,
    }),
    time: new Intl.DateTimeFormat(locale, {
      hour: "2-digit",
      minute: "2-digit",
      hour12: false,
      timeZone: tz,
    }),
    dayKey: new Intl.DateTimeFormat("en-CA", {
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
      timeZone: tz,
    }),
  };
}

export function formatBucketRange(
  startsAt: number,
  formatters: StatusFormatters,
  durationSeconds: number = STATUS_BUCKET_SECONDS,
): string {
  const startDate = new Date(startsAt * 1000);
  const endDate = new Date((startsAt + durationSeconds) * 1000);
  const sameDay = formatters.dayKey.format(startDate) === formatters.dayKey.format(endDate);
  if (sameDay) {
    return `${formatters.shortDateTime.format(startDate)} – ${formatters.time.format(endDate)}`;
  }
  return `${formatters.shortDateTime.format(startDate)} – ${formatters.shortDateTime.format(endDate)}`;
}

export function formatEventDuration(startsAt: number, endsAt: number | undefined, checkedAt: number): string {
  const minutes = Math.max(0, Math.floor(((endsAt ?? checkedAt) - startsAt) / 60));
  const hours = Math.floor(minutes / 60);
  return (hours ? hours + " h " : "") + (minutes % 60) + " min";
}

export function computePopoverPosition(
  anchor: AnchorRect,
  popover: PopoverSize,
  viewport: ViewportSize,
  options?: { margin?: number; gap?: number },
): PopoverPlacement {
  const margin = options?.margin ?? 12;
  const gap = options?.gap ?? 8;
  const maxWidth = Math.max(180, viewport.width - margin * 2);
  const width = Math.min(Math.max(180, popover.width), maxWidth);
  const center = (anchor.left + anchor.right) / 2;
  const maxLeft = Math.max(margin, viewport.width - margin - width);
  const left = Math.min(Math.max(margin, center - width / 2), maxLeft);

  const aboveTop = anchor.top - gap - popover.height;
  const belowTop = anchor.bottom + gap;
  const spaceAbove = anchor.top - margin - gap;
  const spaceBelow = viewport.height - margin - gap - anchor.bottom;

  let placement: "above" | "below" = "above";
  let rawTop = aboveTop;
  if (aboveTop < margin && (belowTop + popover.height <= viewport.height - margin || spaceBelow >= spaceAbove)) {
    placement = "below";
    rawTop = belowTop;
  }

  const maxTop = Math.max(margin, viewport.height - margin - popover.height);
  const top = Math.min(Math.max(margin, rawTop), maxTop);

  return {
    left: Math.round(left),
    top: Math.round(top),
    width: Math.round(width),
    placement,
  };
}

export function sameBucketRef(a: BucketRef | null, b: BucketRef | null): boolean {
  if (a === b) return true;
  if (!a || !b) return false;
  return a.componentId === b.componentId && a.startsAt === b.startsAt && a.index === b.index;
}

export function getActiveBucket(state: BucketSelectionState): BucketRef | null {
  return state.hovered ?? state.pinned;
}

export function hoverBucket(state: BucketSelectionState, ref: BucketRef): BucketSelectionState {
  if (sameBucketRef(state.hovered, ref)) return state;
  return { pinned: state.pinned, hovered: ref };
}

export function leaveBucket(state: BucketSelectionState, ref: BucketRef): BucketSelectionState {
  if (!sameBucketRef(state.hovered, ref)) return state;
  return { pinned: state.pinned, hovered: null };
}

export function togglePinBucket(state: BucketSelectionState, ref: BucketRef): BucketSelectionState {
  if (sameBucketRef(state.pinned, ref)) {
    return EMPTY_BUCKET_SELECTION;
  }
  return { pinned: ref, hovered: null };
}

export function navigateBucket(state: BucketSelectionState, ref: BucketRef): BucketSelectionState {
  if (state.pinned) {
    return { pinned: ref, hovered: null };
  }
  return { pinned: null, hovered: ref };
}

export function clearBuckets(): BucketSelectionState {
  return EMPTY_BUCKET_SELECTION;
}

export function shouldShowComponentStateLabel(
  component: Pick<StatusComponent, "group" | "state">,
  stale: boolean,
): boolean {
  if (component.state !== "unknown") return true;
  return stale || component.group === "platform";
}
