import { useCallback, useEffect, useRef, useState } from "react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { MetricStrip, type MetricItem } from "@/components/ui/metric-strip";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useUsageText } from "@/i18n/usage";
import { useReferenceMoney } from "@/lib/display-currency-context";
import {
  formatOutputTps,
  formatUsageDuration,
  type UsageBucket,
  type UsageBucketSize,
  type UsageTrend,
} from "@/lib/usage-trend";
import { formatCompactNumber, type TrendSeries } from "./chart-tones";
import { InteractiveTrendChart } from "./InteractiveTrendChart";

export interface UsageTrendChartsProps {
  trend: UsageTrend;
  onSelectBucket?: (bucket: UsageBucket) => void;
  currency?: string;
}

function pad2(value: number): string {
  return String(value).padStart(2, "0");
}

function parseDate(value: string): Date | null {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? null : date;
}

function utcDate(date: Date): string {
  return `${date.getUTCFullYear()}-${pad2(date.getUTCMonth() + 1)}-${pad2(date.getUTCDate())}`;
}

function utcMonthDay(date: Date): string {
  return `${pad2(date.getUTCMonth() + 1)}-${pad2(date.getUTCDate())}`;
}

function utcTime(date: Date): string {
  return `${pad2(date.getUTCHours())}:${pad2(date.getUTCMinutes())}`;
}

function utcTimestamp(value: string): string {
  const date = parseDate(value);
  return date ? `${utcDate(date)} ${utcTime(date)} UTC` : value;
}

function axisLabel(value: string, bucket: UsageBucketSize, multiDayHour: boolean): string {
  const date = parseDate(value);
  if (!date) return value;
  if (bucket === "hour") {
    return multiDayHour
      ? `${utcMonthDay(date)} ${pad2(date.getUTCHours())}:00`
      : `${pad2(date.getUTCHours())}:00`;
  }
  return utcMonthDay(date);
}

function bucketFullLabel(bucket: UsageBucket): string {
  const start = parseDate(bucket.start);
  const end = parseDate(bucket.end);
  if (!start || !end) return bucket.start;
  const startDay = utcDate(start);
  const endDay = utcDate(end);
  if (startDay === endDay) {
    return `${startDay} ${utcTime(start)}–${utcTime(end)} UTC`;
  }
  if (end.getUTCFullYear() === start.getUTCFullYear()) {
    return `${startDay} ${utcTime(start)}–${utcMonthDay(end)} ${utcTime(end)} UTC`;
  }
  return `${startDay} ${utcTime(start)}–${endDay} ${utcTime(end)} UTC`;
}

function nullableValue(value: number | null | undefined): number | null {
  return typeof value === "number" && Number.isFinite(value) ? value : null;
}

function countValue(value: number | null | undefined): number {
  return typeof value === "number" && Number.isFinite(value) ? value : 0;
}

function bucketIdentity(bucket: UsageBucket): string {
  return `${bucket.start}|${bucket.end}`;
}

function formatPercent(value: number): string {
  return `${formatCompactNumber(value)}%`;
}

function formatBpsPercent(bps: number | null | undefined): string {
  const value = nullableValue(bps);
  return value === null ? "--" : `${(value / 100).toFixed(1)}%`;
}

interface TrendChartCardProps {
  title: string;
  description: string;
  meta?: string;
  labels: string[];
  tooltipLabels: string[];
  series: TrendSeries[];
  formatValue?: (value: number) => string;
  emptyMessage: string;
  onSelectIndex?: (index: number) => void;
  onActiveIndexChange: (index: number | null) => void;
}

function TrendChartCard({
  title,
  description,
  meta,
  labels,
  tooltipLabels,
  series,
  formatValue,
  emptyMessage,
  onSelectIndex,
  onActiveIndexChange,
}: TrendChartCardProps) {
  return (
    <section className="min-w-0">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <h3 className="text-[14px] font-semibold leading-5 text-fg">{title}</h3>
        {meta ? <Badge tone="neutral">{meta}</Badge> : null}
      </div>
      <p className="mt-0.5 text-[12px] leading-5 text-fg-2">{description}</p>
      <InteractiveTrendChart
        className="mt-2.5"
        labels={labels}
        tooltipLabels={tooltipLabels}
        series={series}
        height={190}
        formatValue={formatValue}
        emptyMessage={emptyMessage}
        allowModeSwitch={false}
        onSelectIndex={onSelectIndex}
        onActiveIndexChange={onActiveIndexChange}
      />
    </section>
  );
}

export function UsageTrendCharts({
  trend,
  onSelectBucket,
  currency,
}: UsageTrendChartsProps) {
  const u = useUsageText();
  const referenceMoney = useReferenceMoney();
  const buckets = trend.buckets;
  const summary = trend.summary;
  const windowKey = `${trend.from}|${trend.until}|${trend.bucket}`;
  const latestRef = useRef({ buckets, windowKey });
  latestRef.current = { buckets, windowKey };
  const [selection, setSelection] = useState<{ windowKey: string; bucketKey: string } | null>(null);
  useEffect(() => {
    setSelection(null);
  }, [windowKey]);
  const activeBucket =
    selection && selection.windowKey === windowKey
      ? buckets.find((bucket) => bucketIdentity(bucket) === selection.bucketKey) ?? null
      : null;
  const handleActiveIndexChange = useCallback((index: number | null) => {
    // Tooltip blur/leave/Escape reports null; keep the last valid bucket.
    if (index === null) return;
    const latest = latestRef.current;
    const bucket = latest.buckets[index];
    if (bucket) setSelection({ windowKey: latest.windowKey, bucketKey: bucketIdentity(bucket) });
  }, []);
  const handleSelectBucketIndex = useCallback(
    (index: number) => {
      const latest = latestRef.current;
      const bucket = latest.buckets[index];
      if (!bucket) return;
      setSelection({ windowKey: latest.windowKey, bucketKey: bucketIdentity(bucket) });
      if (onSelectBucket) onSelectBucket(bucket);
    },
    [onSelectBucket],
  );

  const start = parseDate(trend.from);
  const end = parseDate(trend.until);
  const multiDayHour =
    trend.bucket === "hour" &&
    start !== null &&
    end !== null &&
    end.getTime() - start.getTime() > 86_400_000;
  const labels = buckets.map((bucket) => axisLabel(bucket.start, trend.bucket, multiDayHour));
  const tooltipLabels = buckets.map(bucketFullLabel);
  const emptyMessage = u("usage.trendEmpty");
  const selectIndex = onSelectBucket ? handleSelectBucketIndex : undefined;
  const bucketLabel =
    trend.bucket === "hour" ? u("usage.trendBucketHour") : u("usage.trendBucketDay");
  const windowLabel = u("usage.trendWindow")
    .replace("{from}", utcTimestamp(trend.from))
    .replace("{until}", utcTimestamp(trend.until))
    .replace("{bucket}", bucketLabel);
  const sampleLabel = (count: number) =>
    u("usage.trendSamples").replace("{count}", countValue(count).toLocaleString());

  const cacheHitSummary = nullableValue(summary.cache_hit_bps);
  const summaryItems: MetricItem[] = [
    {
      label: u("usage.trendSummaryRequests"),
      value: countValue(summary.requests).toLocaleString(),
    },
    {
      label: u("usage.trendSummaryErrors"),
      value: countValue(summary.errors).toLocaleString(),
      tone: countValue(summary.errors) > 0 ? "danger" : "default",
    },
    {
      label: u("usage.trendSummaryTokens"),
      value: `${countValue(summary.input_tokens).toLocaleString()} / ${countValue(summary.output_tokens).toLocaleString()}`,
    },
    {
      label: u("usage.trendSummaryCacheHit"),
      value: formatBpsPercent(summary.cache_hit_bps),
      tone: cacheHitSummary !== null && cacheHitSummary > 0 ? "healthy" : "default",
    },
    {
      label: u("usage.trendSummaryCharge"),
      value: referenceMoney(countValue(summary.charge_micro), currency, 4),
      tone: "accent",
    },
  ];

  const makeSeries = (
    key: string,
    label: string,
    tone: NonNullable<TrendSeries["tone"]>,
    values: Array<number | null>,
  ): TrendSeries => ({ key, label, tone, values });
  const requestsSeries = [
    makeSeries("requests", u("usage.seriesRequests"), "accent", buckets.map((b) => countValue(b.requests))),
    makeSeries("errors", u("usage.seriesErrors"), "danger", buckets.map((b) => countValue(b.errors))),
  ];
  const tokensSeries = [
    makeSeries("input", u("usage.seriesInputTokens"), "accent", buckets.map((b) => countValue(b.input_tokens))),
    makeSeries("output", u("usage.seriesOutputTokens"), "healthy", buckets.map((b) => countValue(b.output_tokens))),
  ];
  const cacheTokensSeries = [
    makeSeries("cache_read", u("usage.seriesCacheRead"), "healthy", buckets.map((b) => countValue(b.cache_read_tokens))),
    makeSeries("cache_write", u("usage.seriesCacheWrite"), "warning", buckets.map((b) => countValue(b.cache_write_tokens))),
  ];
  const cacheHitSeries = [
    makeSeries(
      "cache_hit",
      u("usage.seriesCacheHit"),
      "accent",
      buckets.map((b) => {
        const bps = nullableValue(b.cache_hit_bps);
        return bps === null ? null : bps / 100;
      }),
    ),
  ];
  const durationSeries = [
    makeSeries("duration_p50", u("usage.seriesP50"), "accent", buckets.map((b) => nullableValue(b.duration_p50_ms))),
    makeSeries("duration_p95", u("usage.seriesP95"), "warning", buckets.map((b) => nullableValue(b.duration_p95_ms))),
  ];
  const ttftSeries = [
    makeSeries("ttft_p50", u("usage.seriesP50"), "accent", buckets.map((b) => nullableValue(b.ttft_p50_ms))),
    makeSeries("ttft_p95", u("usage.seriesP95"), "warning", buckets.map((b) => nullableValue(b.ttft_p95_ms))),
  ];
  const outputTpsSeries = [
    makeSeries("output_tps", u("usage.seriesOutputTps"), "healthy", buckets.map((b) => nullableValue(b.output_tps))),
  ];
  const asyncSeries = [
    makeSeries("async_requests", u("usage.seriesAsyncRequests"), "accent", buckets.map((b) => countValue(b.async_requests))),
    makeSeries("async_errors", u("usage.seriesAsyncErrors"), "danger", buckets.map((b) => countValue(b.async_errors))),
  ];
  const asyncDurationSeries = [
    makeSeries("async_duration_p95", u("usage.seriesAsyncP95"), "warning", buckets.map((b) => nullableValue(b.async_duration_p95_ms))),
  ];

  const renderCharts = (
    specs: Array<{
      key: string;
      title: string;
      description: string;
      meta?: string;
      series: TrendSeries[];
      formatValue?: (value: number) => string;
    }>,
  ) =>
    specs.map((spec) => (
      <TrendChartCard
        key={spec.key}
        title={spec.title}
        description={spec.description}
        meta={spec.meta}
        labels={labels}
        tooltipLabels={tooltipLabels}
        series={spec.series}
        formatValue={spec.formatValue}
        emptyMessage={emptyMessage}
        onSelectIndex={selectIndex}
        onActiveIndexChange={handleActiveIndexChange}
      />
    ));
  const gridClass = "grid grid-cols-1 gap-4 lg:grid-cols-2";

  return (
    <div data-testid="usage-trend-charts" className="min-w-0 space-y-4">
      <MetricStrip
        compact
        framed={false}
        className="rounded-md bg-surface"
        items={summaryItems}
      />

      <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
        <p className="text-[12px] leading-5 text-fg-2 tabular-mono">{windowLabel}</p>
        {onSelectBucket ? (
          <div className="flex flex-wrap items-center gap-2">
            {activeBucket ? (
              <>
                <Badge tone="accent">
                  {u("usage.trendSelectedBucket").split("{range}")[0].trim()}
                </Badge>
                <span className="min-w-0 break-words text-[12px] leading-5 text-fg-2 tabular-mono">
                  {bucketFullLabel(activeBucket)}
                </span>
              </>
            ) : (
              <span className="text-[12px] leading-5 text-fg-2">
                {u("usage.trendSelectBucket")}
              </span>
            )}
            <Button
              size="sm"
              variant="secondary"
              data-testid="usage-bucket-open"
              disabled={!activeBucket}
              // Keep the keyboard chart readout in place until the pointer click commits.
              onMouseDown={(event) => event.preventDefault()}
              onClick={() => {
                if (activeBucket) onSelectBucket(activeBucket);
              }}
            >
              {u("usage.trendOpenBucket")}
            </Button>
          </div>
        ) : null}
      </div>

      <Tabs defaultValue="traffic">
        <TabsList
          className="h-auto w-full flex-wrap justify-start sm:w-auto"
          aria-label={u("usage.trendTabsAria")}
        >
          <TabsTrigger value="traffic" data-testid="usage-trend-tab-traffic">
            {u("usage.trendTabTraffic")}
          </TabsTrigger>
          <TabsTrigger value="cache" data-testid="usage-trend-tab-cache">
            {u("usage.trendTabCache")}
          </TabsTrigger>
          <TabsTrigger value="performance" data-testid="usage-trend-tab-performance">
            {u("usage.trendTabPerformance")}
          </TabsTrigger>
          <TabsTrigger value="async" data-testid="usage-trend-tab-async">
            {u("usage.trendTabAsync")}
          </TabsTrigger>
        </TabsList>

        <TabsContent value="traffic" className={gridClass}>
          {renderCharts([
            {
              key: "requests",
              title: u("usage.chartRequestsErrorsTitle"),
              description: u("usage.chartRequestsErrorsDesc"),
              series: requestsSeries,
            },
            {
              key: "tokens",
              title: u("usage.chartTokensTitle"),
              description: u("usage.chartTokensDesc"),
              series: tokensSeries,
            },
          ])}
        </TabsContent>

        <TabsContent value="cache" className={gridClass}>
          {renderCharts([
            {
              key: "cache_tokens",
              title: u("usage.chartCacheTokensTitle"),
              description: u("usage.chartCacheTokensDesc"),
              series: cacheTokensSeries,
            },
            {
              key: "cache_hit",
              title: u("usage.chartCacheHitTitle"),
              description: u("usage.chartCacheHitDesc"),
              series: cacheHitSeries,
              formatValue: formatPercent,
            },
          ])}
        </TabsContent>

        <TabsContent value="performance" className={gridClass}>
          {renderCharts([
            {
              key: "duration",
              title: u("usage.chartDurationTitle"),
              description: u("usage.chartDurationDesc"),
              meta: sampleLabel(summary.duration_samples),
              series: durationSeries,
              formatValue: formatUsageDuration,
            },
            {
              key: "ttft",
              title: u("usage.chartTtftTitle"),
              description: u("usage.chartTtftDesc"),
              meta: sampleLabel(summary.ttft_samples),
              series: ttftSeries,
              formatValue: formatUsageDuration,
            },
            {
              key: "output_tps",
              title: u("usage.chartOutputTpsTitle"),
              description: u("usage.chartOutputTpsDesc"),
              meta: sampleLabel(summary.output_tps_samples),
              series: outputTpsSeries,
              formatValue: formatOutputTps,
            },
          ])}
        </TabsContent>

        <TabsContent value="async" className={gridClass}>
          {renderCharts([
            {
              key: "async",
              title: u("usage.chartAsyncTitle"),
              description: u("usage.chartAsyncDesc"),
              series: asyncSeries,
            },
            {
              key: "async_duration",
              title: u("usage.chartAsyncDurationTitle"),
              description: u("usage.chartAsyncDurationDesc"),
              series: asyncDurationSeries,
              formatValue: formatUsageDuration,
            },
          ])}
        </TabsContent>
      </Tabs>
    </div>
  );
}
