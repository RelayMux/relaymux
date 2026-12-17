import { MetricStrip, Panel } from "@/components/ui";
import { formatOutputTps, formatUsageDuration } from "@/lib/usage-trend";
import type { AdminMessageKey } from "./i18n";
import {
  formatBps,
  formatCount,
  formatDecimal,
  formatNullableBps,
  successTone,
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
  const errors = summary?.errors ?? 0;
  const totalTokens = data.total_tokens;
  const cacheRead = summary ? summary.cache_read_tokens : data.cache_read_tokens;
  const cacheWrite = summary ? summary.cache_write_tokens : data.cache_write_tokens;
  const cacheHit = summary ? summary.cache_hit_bps : data.cache_hit_bps;
  const outputSamples = summary?.output_tps_samples ?? 0;
  const durationSamples = summary?.duration_samples ?? 0;
  const ttftSamples = summary?.ttft_samples ?? 0;
  const asyncErrors = summary?.async_errors ?? 0;
  const samplesText = (count: number) =>
    ta("telemetrySamples").replace("{count}", formatCount(count));

  return (
    <>
      <Panel className="p-5">
        <h2 className="text-[16px] font-semibold text-primary">{ta("telemetryTrafficTitle")}</h2>
        <MetricStrip
          compact
          framed={false}
          className="mt-3"
          items={[
            {
              label: ta("telemetryTotalRequests"),
              value: formatCount(totalRequests),
              tone: "accent",
            },
            {
              label: ta("telemetrySuccessRate"),
              value: formatBps(data.success_rate_bps),
              tone: successTone(data.success_rate_bps),
            },
            {
              label: ta("telemetryErrors"),
              value: formatCount(errors),
              tone: errors > 0 ? "warning" : "default",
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

      <div className="grid grid-cols-1 gap-6 xl:grid-cols-2">
        <Panel className="p-5">
          <h2 className="text-[16px] font-semibold text-primary">{ta("telemetryCacheTitle")}</h2>
          <MetricStrip
            compact
            framed={false}
            className="mt-3"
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

        <Panel className="p-5">
          <h2 className="text-[16px] font-semibold text-primary">{ta("telemetryLatencyTitle")}</h2>
          <p className="mt-1 text-[12px] leading-4 text-tertiary">
            {ta("telemetryLatencySubtitle")}
          </p>
          <MetricStrip
            compact
            framed={false}
            className="mt-3"
            items={[
              {
                label: ta("telemetryDurationP50"),
                value: formatUsageDuration(summary?.duration_p50_ms),
                meta: samplesText(durationSamples),
              },
              {
                label: ta("telemetryDurationP95"),
                value: formatUsageDuration(summary?.duration_p95_ms),
              },
              {
                label: ta("telemetryTtftP50"),
                value: formatUsageDuration(summary?.ttft_p50_ms),
                tone: "warning",
                meta: samplesText(ttftSamples),
              },
              {
                label: ta("telemetryTtftP95"),
                value: formatUsageDuration(summary?.ttft_p95_ms),
                tone: "warning",
              },
            ]}
          />
        </Panel>
      </div>

      <Panel className="p-5">
        <h2 className="text-[16px] font-semibold text-primary">{ta("telemetryAsyncTitle")}</h2>
        <MetricStrip
          compact
          framed={false}
          className="mt-3"
          items={[
            {
              label: ta("telemetryAsyncRequests"),
              value: formatCount(summary?.async_requests ?? 0),
            },
            {
              label: ta("telemetryAsyncErrors"),
              value: formatCount(asyncErrors),
              tone: asyncErrors > 0 ? "warning" : "default",
            },
            {
              label: ta("telemetryAsyncDurationP95"),
              value: formatUsageDuration(summary?.async_duration_p95_ms),
            },
          ]}
        />
      </Panel>
    </>
  );
}
