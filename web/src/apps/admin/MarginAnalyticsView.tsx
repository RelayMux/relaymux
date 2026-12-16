import {
  Badge,
  DataTable,
  MetricStrip,
  Panel,
  PanelHeader,
  StatusDot,
  type ColumnDef,
} from "@/components/ui";
import { COST_MIX, SETTLEMENT_ROWS, type SettlementRow } from "./fixtures";

const SETTLEMENT_COLUMNS: ColumnDef<SettlementRow>[] = [
  {
    key: "provider",
    header: "Provider",
    cell: (r) => <span className="font-medium text-primary">{r.provider}</span>,
  },
  {
    key: "costMode",
    header: "Cost Mode",
    cell: (r) => <span className="text-secondary">{r.costMode}</span>,
  },
  {
    key: "requests",
    header: "Requests",
    mono: true,
    align: "right",
    cell: (r) => r.requests,
  },
  {
    key: "revenue",
    header: "Revenue (CNY)",
    mono: true,
    align: "right",
    cell: (r) => r.revenue,
  },
  {
    key: "cost",
    header: "Upstream Cost (CNY)",
    mono: true,
    align: "right",
    cell: (r) => r.upstreamCost,
  },
  {
    key: "margin",
    header: "Gross Margin",
    mono: true,
    align: "right",
    cell: (r) => (
      <span className={r.status === "Watch" ? "text-warning" : "text-healthy"}>
        {r.grossMargin}
      </span>
    ),
  },
  {
    key: "roi",
    header: "30d Sub ROI",
    mono: true,
    align: "right",
    cell: (r) => <span className="text-secondary">{r.roi}</span>,
  },
  {
    key: "status",
    header: "Status",
    align: "right",
    cell: (r) => (
      <StatusDot
        tone={r.status === "Healthy" ? "healthy" : "warning"}
        label={r.status}
        className="text-secondary"
      />
    ),
  },
];

export function MarginAnalyticsView() {
  return (
    <div className="mx-auto max-w-[1320px] space-y-5 p-4 md:p-6">
      <MetricStrip
        items={[
          { label: "Gross Revenue", value: "¥48,920.40" },
          { label: "Upstream Cost", value: "¥31,105.12" },
          { label: "Net Gross Profit", value: "¥17,815.28", tone: "accent" },
          { label: "Blended Margin", value: "36.4%", tone: "healthy" },
          { label: "Margin Guard Blocks", value: "14", tone: "warning" },
        ]}
      />

      <div className="grid grid-cols-1 gap-5 xl:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
        <Panel className="p-5">
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div>
              <h2 className="text-[14px] font-medium text-primary">
                Revenue vs. Cost Trend
              </h2>
              <p className="mt-0.5 text-[12px] text-secondary">
                30-day daily gross revenue against upstream procurement cost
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
            <svg
              viewBox="0 0 600 180"
              role="img"
              aria-label="30-day revenue versus upstream cost trend"
              className="h-44 w-full"
            >
              <line x1="0" y1="45" x2="600" y2="45" className="stroke-hairline" strokeWidth="1" />
              <line x1="0" y1="95" x2="600" y2="95" className="stroke-hairline" strokeWidth="1" />
              <line x1="0" y1="145" x2="600" y2="145" className="stroke-hairline" strokeWidth="1" />
              <polyline
                fill="none"
                className="stroke-accent"
                strokeWidth="2"
                points="10,126 60,115 110,118 160,104 210,96 260,88 310,92 360,80 410,72 460,64 510,58 585,48"
              />
              <polyline
                fill="none"
                className="stroke-tertiary"
                strokeWidth="1.75"
                points="10,152 60,145 110,149 160,141 210,136 260,133 310,138 360,129 410,126 460,120 510,118 585,112"
              />
            </svg>
            <div className="mt-1 flex justify-between text-[11px] text-tertiary tabular-mono">
              <span>Nov 21</span>
              <span>Nov 28</span>
              <span>Dec 05</span>
              <span>Dec 12</span>
              <span>Dec 18</span>
              <span>Dec 20</span>
            </div>
          </div>
        </Panel>

        <Panel className="flex flex-col justify-between gap-5 p-5">
          <div>
            <h2 className="text-[14px] font-medium text-primary">
              Procurement Cost Mix
            </h2>
            <div className="mt-4 space-y-3">
              {COST_MIX.map((item) => (
                <div key={item.label}>
                  <div className="flex items-center justify-between text-[12px]">
                    <span className="text-secondary">{item.label}</span>
                    <span className="text-primary tabular-mono">{item.pct}%</span>
                  </div>
                  <div className="mt-1.5 h-1.5 w-full overflow-hidden rounded-full bg-elevated">
                    <div
                      className="h-full bg-accent"
                      style={{ width: `${item.pct}%` }}
                    />
                  </div>
                </div>
              ))}
            </div>
          </div>

          <div className="border-t border-hairline pt-4">
            <div className="flex items-center justify-between text-[12px]">
              <span className="font-medium text-primary">Margin Guard Alerts</span>
              <span className="text-tertiary tabular-mono">2 routes</span>
            </div>
            <div className="mt-2.5 space-y-2">
              <div className="flex items-center justify-between rounded-control border border-hairline bg-canvas px-3 py-2 text-[12px]">
                <div className="min-w-0">
                  <div className="truncate font-medium text-primary tabular-mono">
                    claude-sonnet-direct
                  </div>
                  <div className="text-[11px] text-tertiary">Floor 10.0%</div>
                </div>
                <Badge tone="warning" className="tabular-mono">
                  +12.0%
                </Badge>
              </div>
              <div className="flex items-center justify-between rounded-control border border-hairline bg-canvas px-3 py-2 text-[12px]">
                <div className="min-w-0">
                  <div className="truncate font-medium text-primary tabular-mono">
                    fal-flux-pro-1.1-ultra
                  </div>
                  <div className="text-[11px] text-tertiary">Floor 5.0%</div>
                </div>
                <Badge tone="danger" className="tabular-mono">
                  +7.3%
                </Badge>
              </div>
            </div>
          </div>
        </Panel>
      </div>

      <Panel>
        <PanelHeader
          title="Provider Settlement"
          action={
            <span className="text-[12px] text-tertiary tabular-mono">
              {SETTLEMENT_ROWS.length} active settlement channels
            </span>
          }
        />
        <div className="p-3">
          <DataTable
            columns={SETTLEMENT_COLUMNS}
            rows={SETTLEMENT_ROWS}
            rowKey={(r) => r.provider}
            className="border-0"
          />
        </div>
      </Panel>
    </div>
  );
}
