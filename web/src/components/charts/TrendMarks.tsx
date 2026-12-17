import { chartToneColor, type TrendMode, type TrendSeries } from "./chart-tones";

export interface TrendMarksProps {
  mode: TrendMode;
  labels: string[];
  series: TrendSeries[];
  minValue: number;
  maxValue: number;
  currentIndex: number | null;
  plotLeft: number;
  plotTop: number;
  plotWidth: number;
  plotHeight: number;
  xFor: (idx: number) => number;
}

function safeValue(item: TrendSeries, idx: number): number | null {
  const raw = item.values[idx];
  return typeof raw === "number" && Number.isFinite(raw) ? raw : null;
}

export function TrendMarks({
  mode,
  labels,
  series,
  minValue,
  maxValue,
  currentIndex,
  plotLeft,
  plotTop,
  plotWidth,
  plotHeight,
  xFor,
}: TrendMarksProps) {
  const slotX = plotWidth / Math.max(1, labels.length);
  const span = Math.max(1e-9, maxValue - minValue);
  const yFor = (value: number) => plotTop + ((maxValue - value) / span) * plotHeight;
  const zeroY = yFor(0);

  if (mode === "line") {
    return (
      <>
        {series.map((item) => {
          const tone = item.tone ?? "accent";
          const segments: Array<Array<{ idx: number; value: number }>> = [];
          let current: Array<{ idx: number; value: number }> = [];
          for (let idx = 0; idx < labels.length; idx += 1) {
            const value = safeValue(item, idx);
            if (value === null) {
              if (current.length > 0) segments.push(current);
              current = [];
            } else {
              current.push({ idx, value });
            }
          }
          if (current.length > 0) segments.push(current);
          const currentValue = currentIndex !== null ? safeValue(item, currentIndex) : null;
          return (
            <g key={item.key}>
              {segments.map((segment) => {
                if (segment.length > 1) {
                  return (
                    <polyline
                      key={`seg-${segment[0].idx}`}
                      points={segment.map((point) => `${xFor(point.idx)},${yFor(point.value)}`).join(" ")}
                      fill="none"
                      strokeWidth="2"
                      strokeLinejoin="round"
                      strokeLinecap="round"
                      style={{ stroke: chartToneColor(tone) }}
                    />
                  );
                }
                const point = segment[0];
                return (
                  <circle
                    key={`pt-${point.idx}`}
                    cx={xFor(point.idx)}
                    cy={yFor(point.value)}
                    r="3.5"
                    style={{ fill: chartToneColor(tone) }}
                  />
                );
              })}
              {currentIndex !== null && labels.length > 1 && currentValue !== null ? (
                <circle
                  cx={xFor(currentIndex)}
                  cy={yFor(currentValue)}
                  r="3.5"
                  style={{ fill: chartToneColor(tone) }}
                />
              ) : null}
            </g>
          );
        })}
      </>
    );
  }

  if (mode === "bar") {
    if (series.length === 0) return null;
    return (
      <>
        {labels.map((_, idx) => {
          const groupWidth = slotX * 0.62;
          const groupX = plotLeft + idx * slotX + (slotX - groupWidth) / 2;
          const barWidth = groupWidth / series.length;
          return series.map((item, seriesIdx) => {
            const value = safeValue(item, idx);
            if (value === null) return null;
            const yEnd = yFor(value);
            const height = Math.abs(yEnd - zeroY);
            if (height <= 0) return null;
            return (
              <rect
                key={`${item.key}-${idx}`}
                x={groupX + seriesIdx * barWidth + 1}
                y={Math.min(yEnd, zeroY)}
                width={Math.max(1, barWidth - 2)}
                height={height}
                rx="1.5"
                style={{ fill: chartToneColor(item.tone) }}
              />
            );
          });
        })}
      </>
    );
  }

  if (series.length === 0) return null;
  return (
    <>
      {labels.map((_, idx) => {
        const barWidth = Math.min(28, Math.max(6, slotX * 0.55));
        const x = xFor(idx) - barWidth / 2;
        let positiveAccum = 0;
        let negativeAccum = 0;
        return series.map((item) => {
          const value = safeValue(item, idx);
          if (value === null) return null;
          let yStart: number;
          let yEnd: number;
          if (value >= 0) {
            yStart = yFor(positiveAccum);
            positiveAccum += value;
            yEnd = yFor(positiveAccum);
          } else {
            yStart = yFor(negativeAccum);
            negativeAccum += value;
            yEnd = yFor(negativeAccum);
          }
          const height = Math.abs(yEnd - yStart);
          if (height <= 0) return null;
          return (
            <rect
              key={`${item.key}-${idx}`}
              x={x}
              y={Math.min(yStart, yEnd)}
              width={barWidth}
              height={height}
              rx="1.5"
              style={{ fill: chartToneColor(item.tone) }}
            />
          );
        });
      })}
    </>
  );
}
