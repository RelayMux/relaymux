import { Activity, Cpu, Database, Globe, Server } from "lucide-react";
import {
  Badge,
  Button,
  DataTable,
  MetricStrip,
  Panel,
  PanelHeader,
  type ColumnDef,
} from "@/components/ui";
import type { AdminMessageKey } from "./i18n";
import { formatCount, type LogsDrilldownInput } from "./telemetry";
import type { RuntimeOpsProviderRow, RuntimeOpsResponse } from "./types-runtime-ops";

function formatBytesMiB(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 MiB";
  const mib = bytes / (1024 * 1024);
  if (mib >= 1024) return `${(mib / 1024).toFixed(2)} GiB`;
  return `${mib.toFixed(1)} MiB`;
}

function formatUptime(sec: number): string {
  if (!Number.isFinite(sec) || sec <= 0) return "0m";
  const days = Math.floor(sec / 86400);
  const hours = Math.floor((sec % 86400) / 3600);
  const mins = Math.floor((sec % 3600) / 60);
  if (days > 0) return `${days}d ${hours}h`;
  if (hours > 0) return `${hours}h ${mins}m`;
  return `${mins}m ${sec % 60}s`;
}

function limitCap(limit: number, unlimitedText: string): string {
  return limit > 0 ? formatCount(limit) : unlimitedText;
}

export function RuntimeOpsPanels({
  data,
  ta,
  onOpenLogs,
}: {
  data: RuntimeOpsResponse;
  ta: (key: AdminMessageKey) => string;
  onOpenLogs: (drilldown: LogsDrilldownInput) => void;
}) {
  const rl = data.ratelimit;
  const rt = data.router;
  const db = data.db_pool;
  const eg = data.egress_pool;
  const proc = data.process;
  const unlimited = ta("unlimited");

  function openProviderLogs(row: RuntimeOpsProviderRow) {
    const hasErr = row.circuit_open || row.err_429_5m + row.err_5xx_5m + row.net_err_5m > 0;
    onOpenLogs({
      days: 1,
      providerId: row.provider_id,
      ...(hasErr ? { status: "error" } : {}),
    });
  }

  const providerCols: ColumnDef<RuntimeOpsProviderRow>[] = [
    {
      key: "provider",
      header: ta("providerLabel"),
      cell: (r) => (
        <div className="min-w-0">
          <div className="truncate font-medium text-fg">{r.provider_name}</div>
          {r.provider_name !== r.provider_id ? (
            <div className="truncate font-mono text-[11px] text-fg-2">{r.provider_id}</div>
          ) : null}
        </div>
      ),
    },
    {
      key: "in_flight",
      header: ta("runtimeColInFlight"),
      mono: true,
      align: "right",
      cell: (r) => (
        <span className={r.in_flight >= r.max_concurrency ? "font-semibold text-warning-fg" : ""}>
          {r.in_flight} / {r.max_concurrency}
        </span>
      ),
    },
    {
      key: "queue",
      header: ta("runtimeColQueue"),
      mono: true,
      align: "right",
      cell: (r) => (
        <span className={r.queue_depth > 0 ? "font-semibold text-warning-fg" : "text-fg-2"}>
          {r.queue_depth} / {r.max_queue_depth}
        </span>
      ),
    },
    {
      key: "rpm_1m",
      header: ta("runtimeColRpm1m"),
      mono: true,
      align: "right",
      cell: (r) => `${formatCount(r.rpm_1m)} / ${limitCap(r.rpm_limit, unlimited)}`,
    },
    {
      key: "tpm_1m",
      header: ta("runtimeColTpm1m"),
      mono: true,
      align: "right",
      cell: (r) => `${formatCount(r.tpm_1m)} / ${limitCap(r.tpm_limit, unlimited)}`,
    },
    {
      key: "circuit",
      header: ta("runtimeColCircuit"),
      cell: (r) =>
        r.circuit_open ? (
          <div className="min-w-0 space-y-0.5">
            <Badge tone="danger">
              {ta("runtimeCircuitCooling").replace("{sec}", String(r.circuit_remaining_sec))}
            </Badge>
            {r.circuit_reason ? (
              <div className="max-w-[180px] truncate text-[11px] text-fg-2" title={r.circuit_reason}>
                {r.circuit_reason}
              </div>
            ) : null}
          </div>
        ) : (
          <Badge tone={r.enabled ? "healthy" : "neutral"}>
            {r.enabled ? ta("runtimeCircuitHealthy") : ta("disabledLabel")}
          </Badge>
        ),
    },
    {
      key: "err_5m",
      header: ta("runtimeColErr5m"),
      mono: true,
      align: "right",
      cell: (r) => {
        const total = r.err_429_5m + r.err_5xx_5m + r.net_err_5m;
        return (
          <span className={total > 0 ? "font-semibold text-negative-fg" : "text-fg-2"}>
            {r.err_429_5m} / {r.err_5xx_5m} / {r.net_err_5m}
          </span>
        );
      },
    },
    {
      key: "actions",
      header: ta("actionsCol"),
      align: "right",
      cell: (r) => (
        <Button
          size="sm"
          variant="ghost"
          className="h-7 px-2 text-[12px]"
          data-testid={`runtime-provider-logs-${r.provider_id}`}
          onClick={(e) => {
            e.stopPropagation();
            openProviderLogs(r);
          }}
        >
          {ta("runtimeDrilldownLogs")}
        </Button>
      ),
    },
  ];

  const dbSaturated = db.max_open_conns > 0 && db.in_use >= db.max_open_conns;

  return (
    <div className="space-y-6">
      <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
        <Panel className="min-w-0">
          <PanelHeader title={ta("runtimeRateLimitTitle")} />
          <MetricStrip
            compact
            framed={false}
            items={[
              {
                label: ta("runtimeActiveQueue"),
                value: `${formatCount(rl.active_in_flight)} / ${formatCount(rl.queued_waiters)}`,
                tone: rl.queued_waiters > 0 ? "warning" : "accent",
              },
              {
                label: ta("runtimeConcDenials"),
                value: `${rl.denials.concurrency.user} / ${rl.denials.concurrency.key} / ${rl.denials.concurrency.model}`,
                tone:
                  rl.denials.concurrency.user + rl.denials.concurrency.key + rl.denials.concurrency.model > 0
                    ? "warning"
                    : "default",
              },
              {
                label: ta("runtimeRpmDenials"),
                value: `${rl.denials.rpm.user} / ${rl.denials.rpm.key} / ${rl.denials.rpm.model}`,
                tone:
                  rl.denials.rpm.user + rl.denials.rpm.key + rl.denials.rpm.model > 0
                    ? "warning"
                    : "default",
              },
              {
                label: ta("runtimeTpmAsyncDenials"),
                value: `${rl.denials.tpm.model} / ${rl.denials.async_task}`,
              },
              {
                label: ta("runtimeQueueOutcomes"),
                value: `${rl.queue.admitted} / ${rl.queue.timed_out} / ${rl.queue.queue_full} / ${rl.queue.canceled}`,
                tone: rl.queue.timed_out + rl.queue.queue_full > 0 ? "warning" : "default",
              },
            ]}
          />
        </Panel>

        <Panel className="min-w-0">
          <PanelHeader title={ta("runtimeRouterShapingTitle")} />
          <MetricStrip
            compact
            framed={false}
            items={[
              {
                label: ta("runtimeCircuitTrips"),
                value: `${rt.open_circuits_count} / ${formatCount(rt.circuit_trips)}`,
                tone: rt.open_circuits_count > 0 ? "danger" : "healthy",
              },
              {
                label: ta("runtimeShapingRateSlot"),
                value: `${formatCount(rt.shaping_rate_saturated)} / ${formatCount(rt.shaping_slot_saturated)}`,
                tone: rt.shaping_rate_saturated + rt.shaping_slot_saturated > 0 ? "accent" : "default",
              },
              {
                label: ta("runtimeQueueOutcomes"),
                value: `${rt.queue.admitted} / ${rt.queue.timed_out} / ${rt.queue.queue_full} / ${rt.queue.canceled}`,
                tone: rt.queue.timed_out + rt.queue.queue_full > 0 ? "warning" : "default",
              },
            ]}
          />
        </Panel>
      </div>

      <Panel className="min-w-0" data-testid="runtime-providers-panel">
        <PanelHeader
          title={ta("runtimeProvidersTitle")}
          subtitle={ta("runtimeProvidersSubtitle")}
          action={
            <Badge tone={rt.open_circuits_count > 0 ? "danger" : "neutral"}>
              <Server className="mr-1 h-3 w-3" />
              {data.providers.length}
            </Badge>
          }
        />
        <div className="overflow-x-auto px-2 pb-3">
          <DataTable
            columns={providerCols}
            rows={data.providers}
            rowKey={(r) => r.provider_id}
            onRowSelect={openProviderLogs}
            emptyMessage={ta("runtimeProvidersEmpty")}
            framed={false}
          />
        </div>
      </Panel>

      <section aria-label={ta("runtimeInfraTitle")} className="grid grid-cols-1 gap-4 lg:grid-cols-3">
        <Panel className="min-w-0" data-testid="runtime-db-pool-card">
          <PanelHeader
            title={ta("runtimeDbPoolTitle")}
            action={
              <Badge tone={dbSaturated ? "danger" : "neutral"}>
                <Database className="mr-1 h-3 w-3" />
                {db.driver || "--"}
              </Badge>
            }
          />
          <dl className="space-y-2.5 px-5 pt-2 pb-5 text-[13px]">
            <div className="flex items-center justify-between gap-2">
              <dt className="text-fg-2">{ta("runtimeDbOpenInUse")}</dt>
              <dd className="font-mono font-semibold text-fg tabular-nums">
                {db.in_use} / {db.open_connections} / {db.max_open_conns}
              </dd>
            </div>
            <div className="flex items-center justify-between gap-2">
              <dt className="text-fg-2">{ta("runtimeDbIdleWait")}</dt>
              <dd className="font-mono text-fg tabular-nums">
                {db.idle} · {formatCount(db.wait_count)} / {db.wait_duration_ms}ms
              </dd>
            </div>
            <div className="flex items-center justify-between gap-2">
              <dt className="text-fg-2">{ta("runtimeDbClosed")}</dt>
              <dd className="font-mono text-fg-2 tabular-nums">
                {formatCount(db.max_idle_closed)} / {formatCount(db.max_lifetime_closed)}
              </dd>
            </div>
          </dl>
        </Panel>

        <Panel className="min-w-0" data-testid="runtime-egress-pool-card">
          <PanelHeader
            title={ta("runtimeEgressPoolTitle")}
            action={
              <Badge tone="neutral">
                <Globe className="mr-1 h-3 w-3" />
                {eg.active_proxy_pools}
              </Badge>
            }
          />
          <dl className="space-y-2.5 px-5 pt-2 pb-5 text-[13px]">
            <div className="flex items-center justify-between gap-2">
              <dt className="text-fg-2">{ta("runtimeEgressProxies")}</dt>
              <dd className="font-mono font-semibold text-fg tabular-nums">
                {eg.active_proxy_pools} / {eg.max_pooled_proxies}
              </dd>
            </div>
            <div className="flex items-center justify-between gap-2">
              <dt className="text-fg-2">{ta("runtimeEgressIdleConns")}</dt>
              <dd className="font-mono text-fg tabular-nums">
                {eg.max_idle_conns} / {eg.max_idle_conns_per_host}
              </dd>
            </div>
            <div className="flex items-center justify-between gap-2">
              <dt className="text-fg-2">{ta("runtimeEgressTimeout")}</dt>
              <dd className="font-mono text-fg-2 tabular-nums">{eg.idle_conn_timeout_sec}s</dd>
            </div>
          </dl>
        </Panel>

        <Panel className="min-w-0" data-testid="runtime-process-card">
          <PanelHeader
            title={ta("runtimeProcessTitle")}
            action={
              <Badge tone="neutral">
                <Cpu className="mr-1 h-3 w-3" />
                {formatUptime(proc.uptime_sec)}
              </Badge>
            }
          />
          <dl className="space-y-2.5 px-5 pt-2 pb-5 text-[13px]">
            <div className="flex items-center justify-between gap-2">
              <dt className="text-fg-2">{ta("runtimeProcessGoroutines")}</dt>
              <dd className="font-mono font-semibold text-fg tabular-nums">
                <Activity className="mr-1 inline h-3.5 w-3.5 text-primary" />
                {formatCount(proc.goroutines)} · P={proc.gomaxprocs}
              </dd>
            </div>
            <div className="flex items-center justify-between gap-2">
              <dt className="text-fg-2">{ta("runtimeProcessHeap")}</dt>
              <dd className="font-mono text-fg tabular-nums">
                {formatBytesMiB(proc.heap_alloc_bytes)} / {formatBytesMiB(proc.heap_inuse_bytes)}
              </dd>
            </div>
            <div className="flex items-center justify-between gap-2">
              <dt className="text-fg-2">{ta("runtimeProcessGc")}</dt>
              <dd className="font-mono text-fg-2 tabular-nums">
                {formatCount(proc.gc_cycles)} · {proc.last_gc_pause_ms.toFixed(2)}ms
              </dd>
            </div>
          </dl>
        </Panel>
      </section>
    </div>
  );
}
