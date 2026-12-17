import { useState } from "react";
import {
  Badge,
  DataTable,
  Pagination,
  Panel,
  PanelHeader,
  type ColumnDef,
} from "@/components/ui";
import { useI18n } from "@/i18n";
import { formatMicroAmount } from "@/lib/api";
import type { PortalUsageRow } from "./types";

const PAGE_SIZE = 15;

export function PortalUsageSection({
  usage,
  currency,
}: {
  usage: PortalUsageRow[];
  currency: string;
}) {
  const { t } = useI18n();
  const [page, setPage] = useState(1);
  const totalPages = Math.max(1, Math.ceil(usage.length / PAGE_SIZE));
  const current = Math.min(page, totalPages);
  const rows = usage.slice((current - 1) * PAGE_SIZE, current * PAGE_SIZE);

  const columns: ColumnDef<PortalUsageRow>[] = [
    {
      key: "time",
      header: t("portal.usageTime"),
      mono: true,
      cell: (r) => (
        <span className="whitespace-nowrap text-[12px] text-secondary">
          {r.created_at ? new Date(r.created_at).toLocaleString() : "--"}
        </span>
      ),
    },
    {
      key: "model",
      header: "Model",
      mono: true,
      cell: (r) => (
        <div className="flex flex-col gap-0.5">
          <span className="font-medium text-primary">{r.model_id}</span>
          <Badge>{r.funding_source || "wallet"}</Badge>
        </div>
      ),
    },
    {
      key: "protocol",
      header: t("portal.usageProtocol"),
      mono: true,
      cell: (r) => <span className="text-secondary">{r.protocol || "--"}</span>,
    },
    {
      key: "tokens",
      header: "In / Out Tokens",
      mono: true,
      align: "right",
      cell: (r) => `${r.input_tokens.toLocaleString()} / ${r.output_tokens.toLocaleString()}`,
    },
    {
      key: "cached",
      header: t("portal.usageCached"),
      mono: true,
      align: "right",
      cell: (r) => (r.cached_input_tokens ?? 0).toLocaleString(),
    },
    {
      key: "latency",
      header: t("portal.usageLatency"),
      mono: true,
      align: "right",
      cell: (r) => `${r.ttft_ms ?? 0}ms / ${r.duration_ms ?? 0}ms`,
    },
    {
      key: "charge",
      header: "Charge",
      mono: true,
      align: "right",
      cell: (r) => formatMicroAmount(r.charge_micro, currency, 4),
    },
    {
      key: "status",
      header: "HTTP",
      mono: true,
      align: "right",
      cell: (r) => r.status_code,
    },
    {
      key: "error",
      header: t("portal.usageError"),
      mono: true,
      align: "right",
      cell: (r) => (
        <span className={r.error_code ? "text-danger" : "text-tertiary"}>{r.error_code || "--"}</span>
      ),
    },
  ];

  return (
    <Panel>
      <PanelHeader title={t("portal.usageLedger")} />
      <div className="space-y-3 p-3">
        <DataTable
          columns={columns}
          rows={rows}
          rowKey={(r) => r.request_id}
          emptyMessage={t("portal.noUsage")}
          className="border-0"
        />
        <Pagination
          page={current}
          pageSize={PAGE_SIZE}
          total={usage.length}
          onPageChange={setPage}
        />
      </div>
    </Panel>
  );
}
