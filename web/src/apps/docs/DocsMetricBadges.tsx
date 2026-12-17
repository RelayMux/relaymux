import { MiniSparkline } from "@/components/charts";
import { Badge } from "@/components/ui";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import {
  formatHealthRate,
  formatLatency,
  formatThroughput,
  hasMetricSamples,
  hasSparklineSamples,
  healthTone,
  sparklineValues,
} from "./m6-metrics";
import type { PublicModelMetric } from "./m6-types";

export function DocsMetricBadges({
  metric,
  size = "compact",
  testId,
  showSparkline = true,
  className,
}: {
  metric: PublicModelMetric | null | undefined;
  size?: "compact" | "wide";
  testId?: string;
  showSparkline?: boolean;
  className?: string;
}) {
  const { t } = useI18n();
  if (!metric) return null;
  const hasSamples = hasMetricSamples(metric);
  const tone = healthTone(metric.success_rate_bps);
  const sparkTone = tone === "neutral" ? "accent" : tone;
  const badgeClass = size === "compact" ? "px-1.5 py-0 text-[12px]" : "text-[12px]";
  const sparkWidth = size === "compact" ? 56 : 140;
  const sparkHeight = size === "compact" ? 18 : 30;
  const sparkline =
    showSparkline && hasSparklineSamples(metric) ? (
      <MiniSparkline
        values={sparklineValues(metric)}
        tone={sparkTone}
        width={sparkWidth}
        height={sparkHeight}
        ariaLabel={`${t("docs.sparkline24hAria")} ${metric.id}`}
      />
    ) : null;

  if (!hasSamples) {
    return (
      <div
        data-testid={testId}
        className={cn("flex flex-wrap items-center gap-1.5", className)}
      >
        <Badge tone="neutral" className={badgeClass}>
          {t("docs.metricsNoData")}
        </Badge>
        {sparkline}
      </div>
    );
  }

  return (
    <div
      data-testid={testId}
      className={cn("flex flex-wrap items-center gap-1.5", className)}
    >
      <Badge tone={tone} className={badgeClass} title={t("docs.metricsHealth")}>
        <span className="sr-only">{t("docs.metricsHealth")}: </span>
        <span className="tabular-mono">{formatHealthRate(metric.success_rate_bps)}</span>
      </Badge>
      <Badge tone="neutral" className={badgeClass} title={t("docs.metricsLatency")}>
        <span className="sr-only">{t("docs.metricsLatency")}: </span>
        <span className="tabular-mono">{formatLatency(metric.avg_latency_ms)}</span>
      </Badge>
      <Badge tone="neutral" className={badgeClass} title={t("docs.metricsThroughput")}>
        <span className="sr-only">{t("docs.metricsThroughput")}: </span>
        <span className="tabular-mono">{formatThroughput(metric.avg_tps)}</span>
      </Badge>
      {sparkline}
    </div>
  );
}
