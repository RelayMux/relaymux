import { TONE_FILL, TONE_STROKE, type TrendMode, type TrendSeries } from "./chart-tones";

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

function safeValue(item: TrendSeries, idx: number): number {
  const raw = item.values[idx] ?? 0;
  return Number.isFinite(raw) ? raw : 0;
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
          const points = labels
            .map((_, idx) => `${xFor(idx)},${yFor(safeValue(item, idx))}`)
            .join(" ");
          return (
            <g key={item.key}>
              {labels.length > 1 ? (
                <polyline
                  points={points}
                  fill="none"
                  strokeWidth="2"
                  strokeLinejoin="round"
                  strokeLinecap="round"
                  className={TONE_STROKE[tone]}
                />
              ) : (
                <circle
                  cx={xFor(0)}
                  cy={yFor(safeValue(item, 0))}
                  r="3.5"
                  className={TONE_FILL[tone]}
                />
              )}
              {currentIndex !== null && labels.length > 1 ? (
                <circle
                  cx={xFor(currentIndex)}
                  cy={yFor(safeValue(item, currentIndex))}
                  r="3.5"
                  className={TONE_FILL[tone]}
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
            const yEnd = yFor(safeValue(item, idx));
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
                className={TONE_FILL[item.tone ?? "accent"]}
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
              className={TONE_FILL[item.tone ?? "accent"]}
            />
          );
        });
      })}
    </>
  );
}
