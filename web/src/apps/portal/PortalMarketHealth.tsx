import { MiniSparkline } from "@/components/charts";
import { Badge } from "@/components/ui";
import { useMarketText } from "@/i18n/market";
import { formatBpsPercent, formatDurationMs } from "./portal-format";
import {
  formatTpsText,
  hasMetricSamples,
  hasSparklineSamples,
  sparklineValues,
  successToneFromBps,
  type MarketModelMetric,
} from "./PortalMarketUtils";

function SuccessRateBadge({ bps }: { bps: number | null | undefined }) {
  if (typeof bps !== "number" || !Number.isFinite(bps)) {
    return <span className="text-[12px] text-secondary tabular-mono">--</span>;
  }
  return (
    <Badge tone={successToneFromBps(bps)} className="text-[12px] tabular-mono">
      {formatBpsPercent(bps)}
    </Badge>
  );
}

export function MetricSparkline({
  metric,
  modelId,
  width = 96,
  height = 24,
}: {
  metric?: MarketModelMetric | null;
  modelId: string;
  width?: number;
  height?: number;
}) {
  const mtx = useMarketText();
  if (!metric || !hasSparklineSamples(metric)) return null;
  const toneRaw = successToneFromBps(metric.success_rate_bps);
  const tone = toneRaw === "neutral" ? "accent" : toneRaw;
  return (
    <MiniSparkline
      values={sparklineValues(metric)}
      tone={tone}
      width={width}
      height={height}
      ariaLabel={mtx("market.sparklineAria").replace("{model}", modelId)}
    />
  );
}

export function MarketHealthCell({
  metric,
  modelId,
}: {
  metric?: MarketModelMetric;
  modelId: string;
}) {
  const mtx = useMarketText();
  if (!hasMetricSamples(metric)) {
    return (
      <span className="whitespace-nowrap text-[12px] text-secondary">
        {mtx("market.noSamplesShort")}
      </span>
    );
  }
  return (
    <div className="flex items-center justify-end gap-2.5">
      <div className="flex flex-col items-end gap-0.5 whitespace-nowrap">
        <SuccessRateBadge bps={metric?.success_rate_bps} />
        <span className="text-[12px] text-secondary tabular-mono">
          {formatDurationMs(metric?.avg_latency_ms)} ·{" "}
          {formatTpsText(metric?.avg_tps, mtx("market.tpsUnit"))}
        </span>
      </div>
      <MetricSparkline metric={metric} modelId={modelId} width={72} height={22} />
    </div>
  );
}

export function MarketHealthCard({
  metric,
  modelId,
}: {
  metric?: MarketModelMetric;
  modelId: string;
}) {
  const mtx = useMarketText();
  if (!hasMetricSamples(metric)) {
    return <div className="text-[12px] text-secondary">{mtx("market.noSamples24h")}</div>;
  }
  return (
    <div className="space-y-3">
      <div className="grid grid-cols-3 gap-2">
        <div className="min-w-0">
          <div className="text-[12px] text-tertiary">{mtx("market.successRate")}</div>
          <div className="mt-1">
            <SuccessRateBadge bps={metric?.success_rate_bps} />
          </div>
        </div>
        <div className="min-w-0">
          <div className="text-[12px] text-tertiary">{mtx("market.avgLatency")}</div>
          <div className="mt-1 whitespace-nowrap text-[14px] text-primary tabular-mono">
            {formatDurationMs(metric?.avg_latency_ms)}
          </div>
        </div>
        <div className="min-w-0">
          <div className="text-[12px] text-tertiary">{mtx("market.avgThroughput")}</div>
          <div className="mt-1 whitespace-nowrap text-[14px] text-primary tabular-mono">
            {formatTpsText(metric?.avg_tps, mtx("market.tpsUnit"))}
          </div>
        </div>
      </div>
      <MetricSparkline metric={metric} modelId={modelId} width={120} height={28} />
    </div>
  );
}

export function MarketHealthDrawer({
  metric,
  modelId,
}: {
  metric?: MarketModelMetric;
  modelId: string;
}) {
  const mtx = useMarketText();
  if (!hasMetricSamples(metric)) {
    return (
      <div className="rounded-control border border-hairline bg-canvas px-3.5 py-3 text-[14px] text-secondary">
        {mtx("market.noSamples24h")}
      </div>
    );
  }
  return (
    <div className="space-y-4">
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
        <div className="rounded-control border border-hairline bg-canvas p-3">
          <div className="text-[12px] text-secondary">{mtx("market.successRate")}</div>
          <div className="mt-1">
            <SuccessRateBadge bps={metric?.success_rate_bps} />
          </div>
        </div>
        <div className="rounded-control border border-hairline bg-canvas p-3">
          <div className="text-[12px] text-secondary">{mtx("market.avgLatency")}</div>
          <div className="mt-1 text-[14px] text-primary tabular-mono">
            {formatDurationMs(metric?.avg_latency_ms)}
          </div>
        </div>
        <div className="rounded-control border border-hairline bg-canvas p-3">
          <div className="text-[12px] text-secondary">{mtx("market.avgThroughput")}</div>
          <div className="mt-1 text-[14px] text-primary tabular-mono">
            {formatTpsText(metric?.avg_tps, mtx("market.tpsUnit"))}
          </div>
        </div>
      </div>
      {hasSparklineSamples(metric) ? (
        <div className="rounded-control border border-hairline bg-canvas p-3">
          <div className="mb-2 text-[12px] font-medium text-secondary">
            {mtx("market.trendLabel")}
          </div>
          <MetricSparkline metric={metric} modelId={modelId} width={240} height={44} />
        </div>
      ) : null}
    </div>
  );
}
