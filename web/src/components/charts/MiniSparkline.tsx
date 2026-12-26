import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type FocusEvent,
  type KeyboardEvent,
} from "react";
import { createPortal } from "react-dom";
import { useSparklineText } from "@/i18n/sparkline";
import { cn } from "@/lib/cn";
import {
  SPARKLINE_MAX_BUCKETS,
  clampTooltipPosition,
  formatSparklinePercent,
  normalizeSparklineBuckets,
  sparklineBarHeight,
  sparklineBucketTone,
  sparklineWindowKey,
  type SparklineBucketTone,
  type TooltipPosition,
} from "./sparkline-utils";

export interface MiniSparklineProps {
  values: Array<number | null | undefined>;
  /** Retained for caller compatibility; each hourly bucket is colored independently by its own BPS. */
  tone?: "accent" | "healthy" | "warning" | "danger";
  width?: number;
  height?: number;
  ariaLabel?: string;
  className?: string;
}

const BUCKET_FILL: Record<SparklineBucketTone, { fill: string; opacity: number }> = {
  healthy: { fill: "var(--positive)", opacity: 1 },
  warning: { fill: "var(--warning)", opacity: 1 },
  danger: { fill: "var(--negative)", opacity: 1 },
  empty: { fill: "var(--fg-3)", opacity: 0.3 },
};

const EST_TOOLTIP_WIDTH = 132;
const EST_TOOLTIP_HEIGHT = 26;

interface ActiveBucketState {
  index: number;
  anchorEl: HTMLButtonElement;
}

export function MiniSparkline({
  values,
  width = 96,
  height = 28,
  ariaLabel,
  className,
}: MiniSparklineProps) {
  const ts = useSparklineText();
  const tooltipId = useId();
  const containerRef = useRef<HTMLDivElement>(null);
  const tooltipRef = useRef<HTMLDivElement>(null);
  const buttonRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const [active, setActive] = useState<ActiveBucketState | null>(null);
  const [tooltipPos, setTooltipPos] = useState<TooltipPosition | null>(null);

  const safeWidth = Number.isFinite(width) && width > 0 ? width : 96;
  const safeHeight = Number.isFinite(height) && height > 0 ? height : 28;
  const buckets = useMemo(
    () => normalizeSparklineBuckets(values, SPARKLINE_MAX_BUCKETS),
    [values],
  );
  const label = ariaLabel ?? ts("sparkline.ariaDefault");
  const hasMeasured = buckets.some((value) => value !== null);
  const [rovingIndex, setRovingIndex] = useState(0);
  const clampedRovingIndex =
    buckets.length > 0 ? Math.min(rovingIndex, buckets.length - 1) : 0;

  const formatBucketLabel = useCallback(
    (index: number, total: number, value: number | null) => {
      const descriptor = sparklineWindowKey(index, total);
      const windowLabel =
        descriptor.key === "sparkline.lastHour"
          ? ts("sparkline.lastHour")
          : ts("sparkline.hoursAgo").replace("{n}", String(descriptor.count));
      const valueLabel =
        value === null ? ts("sparkline.noSamples") : formatSparklinePercent(value);
      return `${windowLabel} · ${valueLabel}`;
    },
    [ts],
  );

  const closeTooltip = useCallback(() => {
    setActive(null);
    setTooltipPos(null);
  }, []);

  const showTooltip = useCallback((index: number, anchorEl: HTMLButtonElement) => {
    setRovingIndex(index);
    setActive({ index, anchorEl });
  }, []);

  const positionTooltip = useCallback(() => {
    if (!active || typeof window === "undefined") return;
    const rect = active.anchorEl.getBoundingClientRect();
    const measured = tooltipRef.current?.getBoundingClientRect();
    setTooltipPos(
      clampTooltipPosition({
        anchorLeft: rect.left,
        anchorTop: rect.top,
        anchorWidth: rect.width,
        anchorHeight: rect.height,
        tooltipWidth: measured?.width || EST_TOOLTIP_WIDTH,
        tooltipHeight: measured?.height || EST_TOOLTIP_HEIGHT,
        viewportWidth: window.innerWidth,
        viewportHeight: window.innerHeight,
      }),
    );
  }, [active]);

  useLayoutEffect(() => {
    if (!active) return;
    positionTooltip();
  }, [active, positionTooltip]);

  useEffect(() => {
    if (!active || typeof window === "undefined") return;
    const handleDismiss = () => closeTooltip();
    window.addEventListener("scroll", handleDismiss, { capture: true, passive: true });
    window.addEventListener("resize", handleDismiss);
    return () => {
      window.removeEventListener("scroll", handleDismiss, true);
      window.removeEventListener("resize", handleDismiss);
    };
  }, [active, closeTooltip]);

  const handleBlur = useCallback(
    (event: FocusEvent<HTMLButtonElement>) => {
      const nextTarget = event.relatedTarget;
      if (nextTarget instanceof Node && containerRef.current?.contains(nextTarget)) {
        return;
      }
      closeTooltip();
    },
    [closeTooltip],
  );

  const handleKeyDown = useCallback(
    (index: number, event: KeyboardEvent<HTMLButtonElement>) => {
      if (event.key === "Escape") {
        event.stopPropagation();
        closeTooltip();
        return;
      }
      let nextIndex: number | null = null;
      if (event.key === "ArrowLeft") nextIndex = Math.max(0, index - 1);
      else if (event.key === "ArrowRight") nextIndex = Math.min(buckets.length - 1, index + 1);
      else if (event.key === "Home") nextIndex = 0;
      else if (event.key === "End") nextIndex = buckets.length - 1;
      if (nextIndex === null || nextIndex === index) return;
      event.preventDefault();
      event.stopPropagation();
      setRovingIndex(nextIndex);
      buttonRefs.current[nextIndex]?.focus();
    },
    [buckets.length, closeTooltip],
  );

  if (buckets.length === 0 || !hasMeasured) {
    return (
      <div
        role="img"
        aria-label={label}
        className={cn("relative z-10 shrink-0", className)}
        style={{ width: safeWidth, height: safeHeight }}
      >
        <span
          aria-hidden="true"
          className="absolute inset-x-0 bottom-0 block h-px bg-border"
        />
      </div>
    );
  }

  const slotWidth = safeWidth / buckets.length;
  const gap = slotWidth >= 8 ? 2 : slotWidth >= 3 ? 1 : 0.5;
  const barWidth = Math.min(8, Math.max(1, slotWidth - gap));
  const cornerRadius = Math.min(1, barWidth / 2);
  const activeText =
    active && active.index < buckets.length
      ? formatBucketLabel(active.index, buckets.length, buckets[active.index])
      : null;

  return (
    <div
      ref={containerRef}
      role="group"
      aria-label={label}
      data-chart="mini-sparkline"
      className={cn("relative z-10 inline-flex shrink-0 items-end", className)}
      style={{ width: safeWidth, height: safeHeight }}
      onMouseLeave={closeTooltip}
    >
      <svg
        width={safeWidth}
        height={safeHeight}
        viewBox={`0 0 ${safeWidth} ${safeHeight}`}
        aria-hidden="true"
        className="block overflow-visible"
      >
        {buckets.map((value, index) => {
          const barTone = sparklineBucketTone(value);
          const style = BUCKET_FILL[barTone];
          const barHeight = sparklineBarHeight(value, safeHeight);
          const x = index * slotWidth + (slotWidth - barWidth) / 2;
          const y = safeHeight - barHeight;
          const isActive = active?.index === index;
          return (
            <g key={index}>
              {isActive ? (
                <rect
                  x={index * slotWidth}
                  y={0}
                  width={slotWidth}
                  height={safeHeight}
                  fill="var(--fg)"
                  fillOpacity={0.08}
                  rx={1}
                />
              ) : null}
              <rect
                data-sparkline-bucket={index}
                data-tone={barTone}
                x={x}
                y={y}
                width={barWidth}
                height={barHeight}
                rx={cornerRadius}
                fill={style.fill}
                fillOpacity={style.opacity}
              />
            </g>
          );
        })}
      </svg>

      {/* Roving tabindex keeps keyboard navigation to a single tab stop per sparkline. */}
      <div className="absolute inset-0 flex">
        {buckets.map((value, index) => {
          const bucketLabel = formatBucketLabel(index, buckets.length, value);
          const isActive = active?.index === index;
          return (
            <button
              key={index}
              ref={(el) => {
                buttonRefs.current[index] = el;
              }}
              type="button"
              tabIndex={index === clampedRovingIndex ? 0 : -1}
              aria-label={bucketLabel}
              aria-describedby={isActive ? tooltipId : undefined}
              onClick={(event) => {
                event.stopPropagation();
                showTooltip(index, event.currentTarget);
              }}
              onMouseEnter={(event) => showTooltip(index, event.currentTarget)}
              onFocus={(event) => showTooltip(index, event.currentTarget)}
              onBlur={handleBlur}
              onKeyDown={(event) => handleKeyDown(index, event)}
              className="h-full flex-1 cursor-pointer appearance-none border-0 bg-transparent p-0 focus-visible:outline-none focus-visible:shadow-none focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-fg/40"
            />
          );
        })}
      </div>

      {active && activeText && typeof document !== "undefined"
        ? createPortal(
            <div
              ref={tooltipRef}
              id={tooltipId}
              role="tooltip"
              style={{
                left: tooltipPos ? `${tooltipPos.left}px` : "-9999px",
                top: tooltipPos ? `${tooltipPos.top}px` : "-9999px",
                visibility: tooltipPos ? "visible" : "hidden",
              }}
              className="pointer-events-none fixed z-50 whitespace-nowrap rounded-md border border-border-strong bg-surface-2 px-2 py-1 text-[12px] leading-tight text-fg shadow-floating tabular-mono"
            >
              {activeText}
            </div>,
            document.body,
          )
        : null}
    </div>
  );
}
