import { Ban } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Input,
  Modal,
  Pagination,
  Panel,
  PanelHeader,
  type ColumnDef,
} from "@/components/ui";
import { Select, SelectOption } from "@/components/ui/form-controls";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { adminEnumLabel } from "./adminEnums";
import { useStableCommerceText, type CommerceTextKey } from "./commerceI18n";

interface RedeemCodeRow {
  code_hint: string;
  batch_id: string;
  kind: string;
  amount_micro: number | null;
  plan_id: string | null;
  status: string;
  redeemed_by_email: string | null;
  redeemed_at: string | null;
  code_expires_at: string | null;
  created_at: string;
}

type RedeemCodeTableRow = RedeemCodeRow & { rowKey: string };

function codeStatusLabel(
  ta: (key: CommerceTextKey) => string,
  status: string,
): string {
  if (status === "unused") return ta("commerceStatusUnused");
  if (status === "redeemed") return ta("commerceStatusRedeemed");
  return adminEnumLabel(ta, status);
}

function codeStatusTone(status: string): "healthy" | "neutral" | "accent" {
  if (status === "redeemed") return "healthy";
  if (status === "revoked") return "neutral";
  return "accent";
}

export function RedeemCodeRowsPanel({
  refreshToken,
  currency,
  onBatchesChanged,
}: {
  refreshToken: number;
  currency: string;
  onBatchesChanged: () => Promise<void> | void;
}) {
  const ta = useStableCommerceText();
  const [rows, setRows] = useState<RedeemCodeTableRow[]>([]);
  const [total, setTotal] = useState(0);
  const [batchId, setBatchId] = useState("");
  const [status, setStatus] = useState("all");
  const [limit, setLimit] = useState(50);
  const [offset, setOffset] = useState(0);
  const [loading, setLoading] = useState(true);
  const [loadErr, setLoadErr] = useState("");
  const [msg, setMsg] = useState("");
  const [purgeOpen, setPurgeOpen] = useState(false);
  const [purging, setPurging] = useState(false);
  const [purgeErr, setPurgeErr] = useState("");

  const loadCodes = useCallback(async () => {
    setLoading(true);
    setLoadErr("");
    try {
      const qs = new URLSearchParams({
        limit: String(limit),
        offset: String(offset),
      });
      const trimmedBatch = batchId.trim();
      if (trimmedBatch) qs.set("batch_id", trimmedBatch);
      if (status !== "all") qs.set("status", status);
      const res = await apiRequest<{ items: RedeemCodeRow[]; total: number }>(
        `/api/v1/admin/redeem-codes?${qs.toString()}`,
      );
      setTotal(res.total ?? 0);
      setRows(
        (res.items ?? []).map((row, index) => ({
          ...row,
          rowKey: `${row.batch_id}:${row.code_hint}:${offset + index}`,
        })),
      );
    } catch (err) {
      setLoadErr(
        err instanceof ApiError ? err.message : ta("commerceCodesLoadFailed"),
      );
    } finally {
      setLoading(false);
    }
  }, [batchId, limit, offset, status, ta]);

  useEffect(() => {
    void loadCodes();
  }, [loadCodes, refreshToken]);

  function handleBatchFilter(value: string) {
    setBatchId(value);
    setOffset(0);
  }

  function handleStatusFilter(value: string) {
    setStatus(value);
    setOffset(0);
  }

  function resetFilters() {
    setBatchId("");
    setStatus("all");
    setOffset(0);
  }

  function openPurge() {
    setPurgeErr("");
    setMsg("");
    setPurgeOpen(true);
  }

  function handlePurgeOpenChange(next: boolean) {
    if (!next && purging) return;
    setPurgeOpen(next);
    if (!next) setPurgeErr("");
  }

  async function handlePurge() {
    if (purging) return;
    setPurging(true);
    setPurgeErr("");
    setMsg("");
    try {
      const res = await apiRequest<{ revoked: number }>(
        "/api/v1/admin/redeem-codes/purge-invalid",
        { method: "POST" },
      );
      setMsg(
        ta("commercePurgeDoneMsg").replace("{count}", String(res.revoked ?? 0)),
      );
      setPurgeOpen(false);
      await Promise.all([loadCodes(), Promise.resolve(onBatchesChanged())]);
    } catch (err) {
      setPurgeErr(err instanceof ApiError ? err.message : ta("commercePurgeFailed"));
    } finally {
      setPurging(false);
    }
  }

  const columns: ColumnDef<RedeemCodeTableRow>[] = [
    {
      key: "hint",
      header: ta("commerceCodeHintCol"),
      mono: true,
      cell: (r) => <span className="font-medium text-arco-text-1">{r.code_hint}</span>,
    },
    {
      key: "batch",
      header: ta("commerceCodeBatchCol"),
      mono: true,
      cell: (r) => <span className="text-[12px] text-arco-text-2">{r.batch_id}</span>,
    },
    {
      key: "kind",
      header: ta("kindLabel"),
      cell: (r) => <Badge>{adminEnumLabel(ta, r.kind)}</Badge>,
    },
    {
      key: "value",
      header: ta("valuePlanCol"),
      mono: true,
      cell: (r) =>
        r.kind === "wallet" && r.amount_micro !== null
          ? formatMicroAmount(r.amount_micro, currency)
          : (r.plan_id ?? "--"),
    },
    {
      key: "status",
      header: ta("statusCol"),
      cell: (r) => (
        <Badge tone={codeStatusTone(r.status)}>
          {codeStatusLabel(ta, r.status)}
        </Badge>
      ),
    },
    {
      key: "redeemer",
      header: ta("commerceRedeemedByCol"),
      cell: (r) => (
        <span className="text-arco-text-2">{r.redeemed_by_email || "--"}</span>
      ),
    },
    {
      key: "redeemed_at",
      header: ta("commerceRedeemedAtCol"),
      cell: (r) => (
        <span className="tabular-mono text-[12px]">
          {r.redeemed_at ? new Date(r.redeemed_at).toLocaleString() : "--"}
        </span>
      ),
    },
    {
      key: "expires_at",
      header: ta("codeExpiryCol"),
      cell: (r) => (
        <span className="tabular-mono text-[12px]">
          {r.code_expires_at
            ? new Date(r.code_expires_at).toLocaleString()
            : "--"}
        </span>
      ),
    },
    {
      key: "created_at",
      header: ta("createdLabel"),
      cell: (r) => (
        <span className="tabular-mono text-[12px]">
          {new Date(r.created_at).toLocaleString()}
        </span>
      ),
    },
  ];

  const hasFilters = batchId.trim() !== "" || status !== "all";

  return (
    <Panel data-testid="redeem-code-rows">
      <PanelHeader
        title={ta("commerceCodesTitle")}
        action={
          <>
            <span className="text-[12px] text-arco-text-3">
              {ta("recordsCount").replace("{count}", total.toLocaleString())}
            </span>
            <Button
              size="sm"
              variant="danger"
              disabled={purging}
              onClick={openPurge}
              data-testid="purge-invalid"
            >
              <Ban className="h-3.5 w-3.5" />
              <span>{ta("commercePurgeBtn")}</span>
            </Button>
          </>
        }
      />

      <div className="space-y-4 p-4 md:p-5">
        {msg ? (
          <div
            role="status"
            aria-live="polite"
            className="rounded-arco-medium bg-arco-success-light-1 px-3 py-2 text-[14px] text-arco-success-6"
          >
            {msg}
          </div>
        ) : null}
        {loadErr ? (
          <div
            role="alert"
            className="flex flex-wrap items-center justify-between gap-2 rounded-arco-medium bg-arco-danger-light-1 px-3 py-2 text-[14px] text-arco-danger-6"
          >
            <span>{loadErr}</span>
            <Button size="sm" variant="secondary" onClick={() => void loadCodes()}>
              {ta("refresh")}
            </Button>
          </div>
        ) : null}

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Input
            id="redeem-code-batch-filter"
            label={ta("commerceCodeBatchCol")}
            value={batchId}
            onChange={(e) => handleBatchFilter(e.target.value)}
            placeholder={ta("commerceBatchIdPlaceholder")}
            className="tabular-mono"
            data-testid="redeem-code-batch-filter"
          />
          <Select
            id="redeem-code-status-filter"
            label={ta("statusCol")}
            value={status}
            onChange={handleStatusFilter}
            data-testid="redeem-code-status-filter"
          >
            <SelectOption value="all">{ta("logsAll")}</SelectOption>
            <SelectOption value="unused">{ta("commerceStatusUnused")}</SelectOption>
            <SelectOption value="redeemed">{ta("commerceStatusRedeemed")}</SelectOption>
            <SelectOption value="revoked">{ta("statusRevoked")}</SelectOption>
          </Select>
        </div>

        <DataTable
          columns={columns}
          rows={rows}
          rowKey={(r) => r.rowKey}
          emptyMessage={loading ? ta("loadingLabel") : ta("commerceCodesEmpty")}
          framed={false}
          enableColumnToggle
          pageSize={limit}
          pageSizeOptions={[20, 50, 100]}
          onPageSizeChange={(size) => {
            setLimit(size);
            setOffset(0);
          }}
          onResetFilters={resetFilters}
          hasActiveFilters={hasFilters}
        />
      </div>
      <Pagination
        page={Math.floor(offset / limit) + 1}
        pageSize={limit}
        total={total}
        onPageChange={(page) => setOffset((page - 1) * limit)}
      />

      <Modal
        open={purgeOpen}
        onOpenChange={handlePurgeOpenChange}
        title={ta("commercePurgeTitle")}
        footer={
          <>
            <Button
              variant="ghost"
              disabled={purging}
              onClick={() => handlePurgeOpenChange(false)}
            >
              {ta("cancel")}
            </Button>
            <Button
              variant="danger"
              loading={purging}
              onClick={() => void handlePurge()}
              data-testid="purge-invalid-confirm"
            >
              {ta("commercePurgeConfirmBtn")}
            </Button>
          </>
        }
      >
        <p className="text-[14px] leading-5 text-arco-text-2">
          {ta("commercePurgeDesc")}
        </p>
        {purgeErr ? (
          <div
            role="alert"
            className="mt-4 rounded-arco-medium bg-arco-danger-light-1 px-3 py-2 text-[14px] text-arco-danger-6"
          >
            {purgeErr}
          </div>
        ) : null}
      </Modal>
    </Panel>
  );
}
