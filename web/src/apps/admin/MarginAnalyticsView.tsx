import { useCallback, useEffect, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  MetricStrip,
  Panel,
  PanelHeader,
  SkeletonBar,
  StatusDot,
  type ColumnDef,
} from "@/components/ui";
import { apiRequest, formatMicroAmount } from "@/lib/api";
import type { MarginAnalyticsResponse } from "./types";

function buildPolyline(values: number[], maxVal: number, width: number, height: number): string {
  if (values.length === 0) return "";
  if (values.length === 1) {
    const y = height - Math.round((values[0] / maxVal) * (height - 20)) - 10;
    return `10,${y} ${width - 10},${y}`;
  }
  const stepX = (width - 20) / (values.length - 1);
  return values
    .map((v, idx) => {
      const x = Math.round(10 + idx * stepX);
      const y = height - Math.round((v / maxVal) * (height - 24)) - 12;
      return `${x},${y}`;
    })
    .join(" ");
}

export function MarginAnalyticsView({ exportSignal }: { exportSignal: number }) {
  const [days, setDays] = useState(30);
  const [data, setData] = useState<MarginAnalyticsResponse | null>(null);
  const [loading, setLoading] = useState(true);

  const load = useCallback(async (d: number) => {
    setLoading(true);
    try {
      const res = await apiRequest<MarginAnalyticsResponse>(`/api/v1/admin/analytics/margin?days=${d}`);
      setData(res);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load(days);
  }, [days, load]);

  useEffect(() => {
    if (exportSignal <= 0 || !data) return;
    const header = "provider,cost_mode,requests,revenue_micro,total_cost_micro,margin_bps,roi_bps,status\n";
    const body = data.providers
      .map((r) => `${r.provider_name},${r.cost_mode},${r.requests},${r.revenue_micro},${r.total_cost_micro},${r.margin_bps},${r.roi_bps ?? ""},${r.status}`)
      .join("\n");
    const blob = new Blob([header + body], { type: "text/csv;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `margin-analytics-${data.days}d.csv`;
    a.click();
    URL.revokeObjectURL(url);
  }, [exportSignal, data]);

  if (loading && !data) {
    return (
      <div className="mx-auto max-w-[1320px] space-y-5 p-4 md:p-6">
        <Panel className="space-y-3 p-5">
          <SkeletonBar className="h-6 w-1/3" />
          <SkeletonBar className="h-32 w-full" />
        </Panel>
      </div>
    );
  }

  const currency = data?.base_currency || "";
  const providers = data?.providers ?? [];
  const daily = data?.daily ?? [];
  const maxDaily = Math.max(1, ...daily.map((d) => Math.max(d.revenue_micro, d.cost_micro)));
  const revPoints = buildPolyline(daily.map((d) => d.revenue_micro), maxDaily, 600, 180);
  const costPoints = buildPolyline(daily.map((d) => d.cost_micro), maxDaily, 600, 180);

  const settlementColumns: ColumnDef<MarginAnalyticsResponse["providers"][number]>[] = [
    { key: "provider", header: "Provider", cell: (r) => <span className="font-medium text-primary">{r.provider_name}</span> },
    { key: "costMode", header: "Cost Mode", cell: (r) => <span className="text-secondary">{r.cost_mode}</span> },
    { key: "requests", header: "Requests", mono: true, align: "right", cell: (r) => r.requests.toLocaleString() },
    {
      key: "revenue",
      header: `Revenue (${currency || "Base"})`,
      mono: true,
      align: "right",
      cell: (r) => formatMicroAmount(r.revenue_micro, currency),
    },
    {
      key: "cost",
      header: `Upstream Cost (${currency || "Base"})`,
      mono: true,
      align: "right",
      cell: (r) => formatMicroAmount(r.total_cost_micro, currency),
    },
    {
      key: "margin",
      header: "Gross Margin",
      mono: true,
      align: "right",
      cell: (r) => (
        <span className={r.status === "watch" ? "text-warning" : "text-healthy"}>
          {(r.margin_bps / 100).toFixed(1)}%
        </span>
      ),
    },
    {
      key: "roi",
      header: "30d Sub ROI",
      mono: true,
      align: "right",
      cell: (r) => (
        <span className="text-secondary">
          {r.roi_bps !== undefined ? `${(r.roi_bps / 10000).toFixed(2)}x ROI` : "--"}
        </span>
      ),
    },
    {
      key: "status",
      header: "Status",
      align: "right",
      cell: (r) => (
        <StatusDot
          tone={r.status === "healthy" ? "healthy" : "warning"}
          label={r.status === "healthy" ? "Healthy" : "Watch"}
          className="text-secondary"
        />
      ),
    },
  ];

  const firstDate = daily[0]?.date.slice(5) ?? "";
  const midDate = daily[Math.floor(daily.length / 2)]?.date.slice(5) ?? "";
  const lastDate = daily[daily.length - 1]?.date.slice(5) ?? "";

  return (
    <div className="mx-auto max-w-[1320px] space-y-5 p-4 md:p-6">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-[12px] text-secondary">
          Base Currency: <span className="font-medium text-primary tabular-mono">{currency || "Unconfigured"}</span>
          {" · "}Floor: <span className="tabular-mono">{((data?.margin_floor_bps ?? 0) / 100).toFixed(1)}%</span>
        </span>
        <div className="flex items-center gap-1.5">
          {[7, 30, 90].map((d) => (
            <Button
              key={d}
              size="sm"
              variant={days === d ? "primary" : "secondary"}
              onClick={() => setDays(d)}
            >
              {d}d
            </Button>
          ))}
        </div>
      </div>

      <MetricStrip
        items={[
          { label: "Gross Revenue", value: formatMicroAmount(data?.gross_revenue_micro ?? 0, currency) },
          { label: "Upstream Cost", value: formatMicroAmount(data?.upstream_cost_micro ?? 0, currency) },
          { label: "Net Gross Profit", value: formatMicroAmount(data?.net_profit_micro ?? 0, currency), tone: "accent" },
          { label: "Blended Margin", value: `${((data?.blended_margin_bps ?? 0) / 100).toFixed(1)}%`, tone: "healthy" },
          { label: "Margin Guard Blocks", value: String(data?.margin_guard_blocks ?? 0), tone: "warning" },
        ]}
      />

      <div className="grid grid-cols-1 gap-5 xl:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
        <Panel className="p-5">
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div>
              <h2 className="text-[14px] font-medium text-primary">Revenue vs. Cost Trend</h2>
              <p className="mt-0.5 text-[12px] text-secondary">
                {days}-day daily gross revenue against upstream procurement cost
              </p>
            </div>
            <div className="flex items-center gap-4 text-[12px] text-secondary">
              <span className="inline-flex items-center gap-1.5">
                <span className="h-0.5 w-3 bg-accent" />
                Daily Revenue
              </span>
              <span className="inline-flex items-center gap-1.5">
                <span className="h-0.5 w-3 bg-tertiary" />
                Upstream Cost
              </span>
            </div>
          </div>

          <div className="mt-4 w-full overflow-hidden rounded-control border border-hairline bg-canvas p-3">
            <svg viewBox="0 0 600 180" role="img" aria-label="Revenue versus upstream cost trend" className="h-44 w-full">
              <line x1="0" y1="45" x2="600" y2="45" className="stroke-hairline" strokeWidth="1" />
              <line x1="0" y1="95" x2="600" y2="95" className="stroke-hairline" strokeWidth="1" />
              <line x1="0" y1="145" x2="600" y2="145" className="stroke-hairline" strokeWidth="1" />
              {revPoints ? <polyline fill="none" className="stroke-accent" strokeWidth="2" points={revPoints} /> : null}
              {costPoints ? <polyline fill="none" className="stroke-tertiary" strokeWidth="1.75" points={costPoints} /> : null}
            </svg>
            <div className="mt-1 flex justify-between text-[11px] text-tertiary tabular-mono">
              <span>{firstDate}</span>
              <span>{midDate}</span>
              <span>{lastDate}</span>
            </div>
          </div>
        </Panel>

        <Panel className="flex flex-col justify-between gap-5 p-5">
          <div>
            <h2 className="text-[14px] font-medium text-primary">Procurement Cost Mix</h2>
            <div className="mt-4 space-y-3">
              {(data?.cost_mix ?? []).length === 0 ? (
                <div className="text-[12px] text-tertiary">No settled procurement cost recorded yet.</div>
              ) : (
                (data?.cost_mix ?? []).map((item) => (
                  <div key={item.label}>
                    <div className="flex items-center justify-between text-[12px]">
                      <span className="text-secondary">{item.label}</span>
                      <span className="text-primary tabular-mono">{item.pct}%</span>
                    </div>
                    <div className="mt-1.5 h-1.5 w-full overflow-hidden rounded-full bg-elevated">
                      <div className="h-full bg-accent" style={{ width: `${item.pct}%` }} />
                    </div>
                  </div>
                ))
              )}
            </div>
          </div>

          <div className="border-t border-hairline pt-4">
            <div className="flex items-center justify-between text-[12px]">
              <span className="font-medium text-primary">Margin Guard Alerts</span>
              <span className="text-tertiary tabular-mono">{(data?.alerts ?? []).length} routes</span>
            </div>
            <div className="mt-2.5 space-y-2">
              {(data?.alerts ?? []).length === 0 ? (
                <div className="text-[12px] text-tertiary">All enabled routes satisfy the margin floor.</div>
              ) : (
                (data?.alerts ?? []).slice(0, 4).map((a) => (
                  <div
                    key={a.route_id}
                    className="flex items-center justify-between rounded-control border border-hairline bg-canvas px-3 py-2 text-[12px]"
                  >
                    <div className="min-w-0">
                      <div className="truncate font-medium text-primary tabular-mono">{a.model_id}</div>
                      <div className="text-[11px] text-tertiary">{a.provider_name}</div>
                    </div>
                    <Badge tone={a.status === "margin_inversion" ? "danger" : "warning"}>
                      {a.status}
                    </Badge>
                  </div>
                ))
              )}
            </div>
          </div>
        </Panel>
      </div>

      <Panel>
        <PanelHeader
          title="Provider Settlement"
          action={
            <span className="text-[12px] text-tertiary tabular-mono">
              {providers.length} active settlement channels
            </span>
          }
        />
        <div className="p-3">
          <DataTable
            columns={settlementColumns}
            rows={providers}
            rowKey={(r) => r.provider_id}
            emptyMessage="No provider settlement activity recorded in this window."
            className="border-0"
          />
        </div>
      </Panel>
    </div>
  );
}
