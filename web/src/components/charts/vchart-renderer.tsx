import { useMemo, useRef } from "react";
import { VChart } from "@visactor/react-vchart";
import type { VChartProps } from "@visactor/react-vchart";
import type { BaseEventParams, DimensionEventParams } from "@visactor/vchart";
import { ensureVChartTheme } from "./vchart-bootstrap";
import { useChartTheme } from "./chart-runtime";
import type { VChartPlotEventName, VChartPlotProps } from "./VChartPlot";

const EVENT_PROP: Record<VChartPlotEventName, keyof VChartProps> = {
  pointerdown: "onPointerDown",
  pointermove: "onPointerMove",
  pointerup: "onPointerUp",
  pointertap: "onPointerTap",
  pointerover: "onPointerOver",
  pointerout: "onPointerOut",
  pointerleave: "onPointerLeave",
  pointerenter: "onPointerEnter",
  click: "onClick",
  dimensionHover: "onDimensionHover",
  dimensionClick: "onDimensionClick",
};

const EVENT_NAMES = Object.keys(EVENT_PROP) as VChartPlotEventName[];

export default function VChartPlotRenderer({
  spec,
  events,
  onEvent,
  animation = true,
  onReady,
  onError,
  tooltipRender,
  reserveDefaultTooltip,
}: VChartPlotProps) {
  const mode = useChartTheme();
  const theme = useMemo(() => ensureVChartTheme(mode), [mode]);
  const themedSpec = useMemo(() => ({ ...spec, theme }), [spec, theme]);

  const latestRef = useRef({ events, onEvent });
  latestRef.current = { events, onEvent };
  const hasEvents = Boolean(events || onEvent);

  const eventProps = useMemo(() => {
    if (!hasEvents) return {};
    // Re-create handlers when the spec changes so user events are re-bound
    // after VChart re-makes the chart (e.g. switching stacked/grouped modes).
    void spec;
    const props: Record<string, (params: unknown) => void> = {};
    for (const name of EVENT_NAMES) {
      props[EVENT_PROP[name]] = (params: unknown) => {
        const current = latestRef.current;
        const direct = current.events?.[name];
        if (direct) {
          direct(params as never);
        }
        current.onEvent?.(name, params as BaseEventParams | DimensionEventParams);
      };
    }
    return props;
  }, [hasEvents, spec]);

  return (
    <VChart
      key={animation ? "animated" : "reduced"}
      spec={themedSpec}
      options={{ animation }}
      onReady={onReady}
      onError={onError}
      tooltipRender={tooltipRender}
      reserveDefaultTooltip={reserveDefaultTooltip}
      {...(eventProps as Partial<VChartProps>)}
    />
  );
}
