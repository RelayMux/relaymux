import { MetricStrip, Panel, PanelHeader } from "@/components/ui";
import { formatOutputTps } from "@/lib/usage-trend";
import type { AdminMessageKey } from "./i18n";
import {
  formatCount,
  formatDecimal,
  formatNullableBps,
  type AdminModelTelemetry,
} from "./telemetry";

export function ModelTelemetrySummary({
  data,
  ta,
}: {
  data: AdminModelTelemetry;
  ta: (key: AdminMessageKey) => string;
}) {
  const summary = data.trend?.summary;
  const totalRequests = summary ? summary.requests : data.total_requests;
  const totalTokens = data.total_tokens;
  const cacheRead = summary ? summary.cache_read_tokens : data.cache_read_tokens;
  const cacheWrite = summary ? summary.cache_write_tokens : data.cache_write_tokens;
  const cacheHit = summary ? summary.cache_hit_bps : data.cache_hit_bps;
  const outputSamples = summary?.output_tps_samples ?? 0;

  return (
    <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
      <Panel className="min-w-0">
        <PanelHeader title={ta("telemetryTrafficTitle")} />
        <MetricStrip
          compact
          framed={false}
          items={[
            {
              label: ta("telemetryTotalRequests"),
              value: formatCount(totalRequests),
              tone: "accent",
            },
            { label: ta("telemetryAvgRpm"), value: formatDecimal(data.avg_rpm, 2) },
            { label: ta("telemetryAvgTpm"), value: formatDecimal(data.avg_tpm, 2) },
            {
              label: ta("telemetryOutputSpeed"),
              value: formatOutputTps(summary ? summary.output_tps : null),
              tone: "accent",
              meta: ta("telemetryOutputSamples").replace("{count}", formatCount(outputSamples)),
            },
          ]}
        />
      </Panel>

      <Panel className="min-w-0">
        <PanelHeader title={ta("telemetryCacheTitle")} />
        <MetricStrip
          compact
          framed={false}
          items={[
            { label: ta("telemetryTotalTokens"), value: formatCount(totalTokens) },
            {
              label: ta("telemetryCacheRead"),
              value: formatCount(cacheRead),
              tone: "healthy",
            },
            { label: ta("telemetryCacheWrite"), value: formatCount(cacheWrite) },
            {
              label: ta("telemetryCacheHit"),
              value: formatNullableBps(cacheHit),
              tone: cacheHit != null && cacheHit > 0 ? "healthy" : "default",
            },
          ]}
        />
      </Panel>
    </div>
  );
}
