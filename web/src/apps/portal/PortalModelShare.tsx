import { useReferenceMoney } from "@/lib/display-currency-context";
import { useEffect, useRef, useState } from "react";
import { DonutShareChart, type ChartTone, type DonutSlice } from "@/components/charts";
import { Button, DataTable, ModelVendorIcon, Panel, PanelHeader, SkeletonBar, type ColumnDef } from "@/components/ui";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { ApiError, apiRequest } from "@/lib/api";
import { formatBpsPercent, formatSignedMicroAmount } from "./portal-format";
import { TABLE_PAGE_SIZE_OPTIONS } from "./portal-labels";
import type { PortalModelAnalyticsResponse, PortalModelShareItem } from "./types";

type ShareMetric = "spend" | "tokens" | "requests";

const METRICS: ShareMetric[] = ["spend", "tokens", "requests"];
const TONES: ChartTone[] = ["accent", "healthy", "warning", "danger", "secondary"];

function metricLabel(metric: ShareMetric, tx: (key: "surface.modelShareMetricSpend" | "surface.modelShareMetricTokens" | "surface.modelShareMetricRequests") => string): string {
  if (metric === "spend") return tx("surface.modelShareMetricSpend");
  if (metric === "tokens") return tx("surface.modelShareMetricTokens");
  return tx("surface.modelShareMetricRequests");
}

function metricValue(item: PortalModelShareItem, metric: ShareMetric): number {
  if (metric === "spend") return item.charge_micro;
  if (metric === "tokens") return item.tokens;
  return item.requests;
}

function savingsTone(value: number): string {
  if (value > 0) return "text-positive-fg";
  if (value < 0) return "text-negative-fg";
  return "text-fg";
}

export function PortalModelShare({ currency }: { currency: string }) {
  const { t } = useI18n();
  const referenceMoney = useReferenceMoney();
  const tx = useSurfaceText();
  const [metric, setMetric] = useState<ShareMetric>("spend");
  const [analytics, setAnalytics] = useState<PortalModelAnalyticsResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<{ message?: string } | null>(null);
  const requestSeq = useRef(0);

  useEffect(() => {
    const seq = ++requestSeq.current;
    setLoading(true);
    setError(null);
    apiRequest<PortalModelAnalyticsResponse>("/api/v1/portal/analytics/models?days=7")
      .then((res) => {
        if (seq !== requestSeq.current) return;
        setAnalytics({
          items: Array.isArray(res.items) ? res.items : [],
          cache_savings_micro: res.cache_savings_micro ?? 0,
        });
      })
      .catch((err) => {
        if (seq !== requestSeq.current) return;
        setAnalytics(null);
        setError({ message: err instanceof ApiError ? err.message : undefined });
      })
      .finally(() => {
        if (seq === requestSeq.current) setLoading(false);
      });
    return () => {
      requestSeq.current += 1;
    };
  }, []);

  const items = analytics?.items ?? [];
  const hasData = items.length > 0;
  const cacheReadTotal = items.reduce((sum, item) => sum + item.cache_read_tokens, 0);
  const cacheWriteTotal = items.reduce((sum, item) => sum + item.cache_write_tokens, 0);
  const totalSavings = analytics?.cache_savings_micro ?? 0;
  const activeMetricLabel = metricLabel(metric, tx);
  const sortedItems = [...items].sort((left, right) => {
    const diff = metricValue(right, metric) - metricValue(left, metric);
    if (diff !== 0) return diff;
    return right.charge_micro - left.charge_micro || left.model_id.localeCompare(right.model_id);
  });
  const slices: DonutSlice[] = sortedItems
    .map((item, index) => ({
      id: item.model_id,
      label: item.model_id,
      value: metricValue(item, metric),
      tone: TONES[index % TONES.length],
    }))
    .filter((slice) => slice.value > 0);
  const formatMetricValue = (value: number) =>
    metric === "spend" ? referenceMoney(value, currency) : value.toLocaleString();
  const noMetricMessage = tx("surface.modelShareNoMetric").replace("{metric}", activeMetricLabel.toLowerCase());

  const columns: ColumnDef<PortalModelShareItem>[] = [
    {
      key: "model",
      header: tx("surface.modelShareModel"),
      sortable: true,
      sortValue: (r) => r.model_id,
      cell: (r) => (
        <span className="inline-flex min-w-0 items-center gap-2">
          <ModelVendorIcon modelId={r.model_id} size="sm" />
          <span className="truncate font-medium text-fg tabular-mono">{r.model_id}</span>
        </span>
      ),
    },
    {
      key: "requests",
      header: tx("surface.modelShareRequests"),
      align: "right",
      sortable: true,
      sortValue: (r) => r.requests,
      cell: (r) => (
        <div className="flex flex-col items-end gap-0.5">
          <span className="tabular-mono text-fg">{r.requests.toLocaleString()}</span>
          <span className="text-[12px] text-fg-3 tabular-mono">{formatBpsPercent(r.request_share_bps)}</span>
        </div>
      ),
    },
    {
      key: "tokens",
      header: tx("surface.modelShareTokens"),
      align: "right",
      sortable: true,
      sortValue: (r) => r.tokens,
      cell: (r) => (
        <div className="flex flex-col items-end gap-0.5">
          <span className="tabular-mono text-fg">{r.tokens.toLocaleString()}</span>
          <span className="text-[12px] text-fg-3 tabular-mono">{formatBpsPercent(r.token_share_bps)}</span>
        </div>
      ),
    },
    {
      key: "spend",
      header: tx("surface.modelShareSpend"),
      align: "right",
      sortable: true,
      sortValue: (r) => r.charge_micro,
      cell: (r) => (
        <div className="flex flex-col items-end gap-0.5">
          <span className="tabular-mono text-fg">{referenceMoney(r.charge_micro, currency)}</span>
          <span className="text-[12px] text-fg-3 tabular-mono">{formatBpsPercent(r.spend_share_bps)}</span>
        </div>
      ),
    },
    {
      key: "cacheRead",
      header: tx("surface.modelShareCacheRead"),
      mono: true,
      align: "right",
      sortable: true,
      sortValue: (r) => r.cache_read_tokens,
      cell: (r) => r.cache_read_tokens.toLocaleString(),
    },
    {
      key: "cacheWrite",
      header: tx("surface.modelShareCacheWrite"),
      mono: true,
      align: "right",
      sortable: true,
      sortValue: (r) => r.cache_write_tokens,
      cell: (r) => r.cache_write_tokens.toLocaleString(),
    },
    {
      key: "savings",
      header: tx("surface.modelShareEstSavings"),
      align: "right",
      sortable: true,
      sortValue: (r) => r.cache_savings_micro,
      cell: (r) => (
        <span className={`tabular-mono ${savingsTone(r.cache_savings_micro)}`}>
          {formatSignedMicroAmount(r.cache_savings_micro, currency, referenceMoney)}
        </span>
      ),
    },
  ];

  return (
    <Panel data-testid="portal-model-shares" className="min-w-0">
      <PanelHeader
        title={tx("surface.modelShareTitle")}
        subtitle={<span className="block max-w-2xl">{tx("surface.modelShareSubtitle")}</span>}
        action={
          hasData ? (
            <div
              role="group"
              aria-label={tx("surface.modelShareMetricAria")}
              className="flex flex-wrap items-center gap-1.5"
            >
              {METRICS.map((item) => (
                <Button
                  key={item}
                  size="sm"
                  variant={metric === item ? "primary" : "secondary"}
                  aria-pressed={metric === item}
                  onClick={() => setMetric(item)}
                  data-testid={`portal-model-share-metric-${item}`}
                >
                  {metricLabel(item, tx)}
                </Button>
              ))}
            </div>
          ) : undefined
        }
      />

      {loading ? (
        <div className="space-y-3 p-4">
          <SkeletonBar className="h-28 w-full" />
          <SkeletonBar className="h-10 w-full" />
        </div>
      ) : error ? (
        <div role="alert" className="m-4 rounded-md border border-negative/20 bg-negative-bg px-3.5 py-2.5 text-[14px] text-negative-fg">
          {error.message || tx("surface.modelShareLoadFailed")}
        </div>
      ) : !hasData ? (
        <div className="p-4 py-8 text-center">
          <h3 className="m-0 text-[14px] font-medium text-fg">{tx("surface.modelShareEmptyTitle")}</h3>
          <p className="mx-auto mt-1 max-w-md text-[14px] text-fg-2">{tx("surface.modelShareEmptyDesc")}</p>
        </div>
      ) : (
        <>
          <div className="space-y-4 p-4">
            <div className="grid grid-cols-1 gap-4 border-b border-border pb-4 sm:grid-cols-3">
              <div className="min-w-0">
                <div className="text-[12px] font-medium text-fg-2">{tx("surface.modelShareCacheRead")}</div>
                <div className="mt-1 text-[18px] font-semibold text-fg tabular-mono">
                  {cacheReadTotal.toLocaleString()}
                </div>
              </div>
              <div className="min-w-0">
                <div className="text-[12px] font-medium text-fg-2">{tx("surface.modelShareCacheWrite")}</div>
                <div className="mt-1 text-[18px] font-semibold text-fg tabular-mono">
                  {cacheWriteTotal.toLocaleString()}
                </div>
              </div>
              <div className="min-w-0">
                <div className="text-[12px] font-medium text-fg-2">{tx("surface.modelShareEstSavings")}</div>
                <div className={`mt-1 text-[18px] font-semibold tabular-mono ${savingsTone(totalSavings)}`}>
                  {formatSignedMicroAmount(totalSavings, currency, referenceMoney)}
                </div>
              </div>
            </div>

            <div className="min-w-0">
              <DonutShareChart
                key={metric}
                slices={slices}
                centerLabel={activeMetricLabel}
                formatValue={formatMetricValue}
                emptyMessage={noMetricMessage}
              />
            </div>
          </div>

          <div className="border-t border-border">
            <DataTable
              columns={columns}
              rows={sortedItems}
              rowKey={(r) => r.model_id}
              emptyMessage={t("portal.noUsage")}
              framed={false}
              pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
            />
          </div>
          <p className="m-0 px-4 pb-4 pt-3 text-[12px] text-fg-3">{tx("surface.modelShareSavingsHint")}</p>
        </>
      )}
    </Panel>
  );
}
