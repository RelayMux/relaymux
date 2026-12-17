import {
  lazy,
  Suspense,
  useEffect,
  useState,
  type CSSProperties,
  type ReactNode,
} from "react";
import type {
  BaseEventParams,
  DimensionEventParams,
  ISpec,
  ITooltipActual,
  IVChart,
  TooltipHandlerParams,
} from "@visactor/vchart";
import { cn } from "@/lib/cn";

export type VChartPlotEventName =
  | "pointerdown"
  | "pointermove"
  | "pointerup"
  | "pointertap"
  | "pointerover"
  | "pointerout"
  | "pointerleave"
  | "pointerenter"
  | "click"
  | "dimensionHover"
  | "dimensionClick";

export interface VChartPlotEvents {
  pointerdown?: (params: BaseEventParams) => void;
  pointermove?: (params: BaseEventParams) => void;
  pointerup?: (params: BaseEventParams) => void;
  pointertap?: (params: BaseEventParams) => void;
  pointerover?: (params: BaseEventParams) => void;
  pointerout?: (params: BaseEventParams) => void;
  pointerleave?: (params: BaseEventParams) => void;
  pointerenter?: (params: BaseEventParams) => void;
  click?: (params: BaseEventParams) => void;
  dimensionHover?: (params: DimensionEventParams) => void;
  dimensionClick?: (params: DimensionEventParams) => void;
}

export type VChartPlotTooltipRender = (
  tooltipElement: HTMLElement,
  actualTooltip: ITooltipActual,
  params: TooltipHandlerParams,
) => ReactNode;

export interface VChartPlotProps {
  spec: ISpec;
  className?: string;
  style?: CSSProperties;
  /** Record of VChart events to bind lazily; event names match VChart's names (e.g. pointertap). */
  events?: VChartPlotEvents;
  /** Optional catch-all callback receiving the same event names as `events`. */
  onEvent?: (
    name: VChartPlotEventName,
    params: BaseEventParams | DimensionEventParams,
  ) => void;
  /** Overrides the prefers-reduced-motion default (animation disabled when reduced motion is on). */
  animation?: boolean;
  onReady?: (chart: IVChart) => void;
  onError?: (error: Error) => void;
  tooltipRender?: VChartPlotTooltipRender;
  reserveDefaultTooltip?: boolean;
  ariaLabel?: string;
  ariaHidden?: boolean;
}

const LazyVChartRenderer = lazy(() => import("./vchart-renderer"));

function prefersReducedMotion(): boolean {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return false;
  }
  return window.matchMedia("(prefers-reduced-motion: reduce)").matches;
}

function usePrefersReducedMotion(): boolean {
  const [reduced, setReduced] = useState(prefersReducedMotion);

  useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
      return;
    }
    const media = window.matchMedia("(prefers-reduced-motion: reduce)");
    const update = () => setReduced(media.matches);
    update();
    media.addEventListener?.("change", update);
    return () => media.removeEventListener?.("change", update);
  }, []);

  return reduced;
}

export function VChartPlot({
  spec,
  className,
  style,
  animation,
  ariaLabel,
  ariaHidden,
  ...rest
}: VChartPlotProps) {
  const reducedMotion = usePrefersReducedMotion();
  const animationEnabled = animation ?? !reducedMotion;
  const specSize = spec as { height?: unknown };
  const specHeight = typeof specSize.height === "number" ? specSize.height : undefined;

  return (
    <div
      className={cn("relative w-full min-w-0", className)}
      style={{ width: "100%", height: specHeight ?? "100%", ...style }}
      role={ariaLabel ? "img" : undefined}
      aria-label={ariaLabel}
      aria-hidden={ariaHidden ? true : undefined}
    >
      <Suspense fallback={<div className="h-full w-full" aria-hidden="true" />}>
        <LazyVChartRenderer {...rest} spec={spec} animation={animationEnabled} />
      </Suspense>
    </div>
  );
}
