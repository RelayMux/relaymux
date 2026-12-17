import { useEffect, useState, type ReactNode } from "react";
import { Badge, Drawer, MetricStrip, Panel, SkeletonBar } from "@/components/ui";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import type { AdminUsageDetailResponse } from "./types";

function MetaRow({ label, value }: { label: string; value: ReactNode }) {
  return (
    <div className="flex items-baseline justify-between gap-3 border-b border-hairline py-1.5 text-[12px] last:border-b-0">
      <span className="shrink-0 text-secondary">{label}</span>
      <span className="min-w-0 truncate text-right text-primary tabular-mono">{value}</span>
    </div>
  );
}

export function RequestDetailDrawer({
  requestId,
  currency,
  onClose,
}: {
  requestId: string | null;
  currency: string;
  onClose: () => void;
}) {
  const [detail, setDetail] = useState<AdminUsageDetailResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [errMsg, setErrMsg] = useState("");

  useEffect(() => {
    if (!requestId) {
      setDetail(null);
      setErrMsg("");
      setLoading(false);
      return;
    }
    let active = true;
    setLoading(true);
    setErrMsg("");
    setDetail(null);
    apiRequest<AdminUsageDetailResponse>(`/api/v1/admin/usage/${encodeURIComponent(requestId)}`)
      .then((res) => {
        if (active) setDetail(res);
      })
      .catch((err) => {
        if (active) {
          setErrMsg(err instanceof ApiError ? err.message : "Failed to load request detail");
        }
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [requestId]);

  const record = detail?.record;
  const attempts = detail?.attempts ?? [];

  return (
    <Drawer
      open={Boolean(requestId)}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={requestId ? `Request ${requestId.slice(0, 14)}` : "Request Detail"}
      subtitle={record ? `${record.model_id} · ${new Date(record.created_at).toLocaleString()}` : undefined}
    >
      {loading ? (
        <div className="space-y-3">
          <SkeletonBar className="h-16 w-full" />
          <SkeletonBar className="h-48 w-full" />
        </div>
      ) : null}
      {errMsg ? (
        <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[12px] text-danger">
          {errMsg}
        </div>
      ) : null}

      {detail && record ? (
        <div className="space-y-4">
          <MetricStrip
            compact
            items={[
              { label: "Revenue", value: formatMicroAmount(detail.revenue_micro, currency) },
              { label: "Settled Cost", value: formatMicroAmount(detail.settled_cost_micro, currency) },
              {
                label: "Profit",
                value: formatMicroAmount(detail.profit_micro, currency),
                tone: detail.profit_micro >= 0 ? "healthy" : "danger",
              },
              {
                label: "Margin",
                value: `${(detail.margin_bps / 100).toFixed(1)}%`,
                tone: detail.margin_bps >= 0 ? "healthy" : "danger",
              },
            ]}
          />

          <Panel className="p-3">
            <h3 className="mb-1 text-[12px] font-medium text-primary">Token, Cache & Timing Metadata</h3>
            <div className="grid grid-cols-1 gap-x-4 md:grid-cols-2">
              <MetaRow label="Request ID" value={record.request_id} />
              <MetaRow label="User ID" value={record.user_id || "--"} />
              <MetaRow label="API Key ID" value={record.api_key_id || "--"} />
              <MetaRow label="Model ID" value={record.model_id} />
              <MetaRow label="Provider ID" value={record.provider_id || "--"} />
              <MetaRow label="Route ID" value={record.route_id || "--"} />
              <MetaRow label="Upstream Model" value={record.upstream_model || "--"} />
              <MetaRow label="Protocol" value={record.protocol || "--"} />
              <MetaRow label="Endpoint" value={record.endpoint || "--"} />
              <MetaRow label="Stream" value={record.is_stream ? "true" : "false"} />
              <MetaRow label="Input / Output Tokens" value={`${record.input_tokens.toLocaleString()} / ${record.output_tokens.toLocaleString()}`} />
              <MetaRow label="Cached Input / Cache Write" value={`${record.cached_input_tokens.toLocaleString()} / ${record.cache_write_tokens.toLocaleString()}`} />
              <MetaRow label="Reasoning Tokens" value={record.reasoning_tokens.toLocaleString()} />
              <MetaRow label="Charge" value={formatMicroAmount(record.charge_micro, currency)} />
              <MetaRow label="Funding Source" value={record.funding_source || "--"} />
              <MetaRow label="Wallet Debit" value={formatMicroAmount(record.wallet_debit_micro, currency)} />
              <MetaRow label="Debt" value={formatMicroAmount(record.debt_micro, currency)} />
              <MetaRow label="Allowance" value={formatMicroAmount(record.allowance_micro, currency)} />
              <MetaRow label="TTFT / Duration" value={`${record.ttft_ms}ms / ${record.duration_ms}ms`} />
              <MetaRow label="HTTP Status" value={record.status_code} />
              <MetaRow label="Error Code" value={record.error_code || "--"} />
              <MetaRow label="Settled Cost / Profit" value={`${formatMicroAmount(record.settled_cost_micro, currency)} / ${formatMicroAmount(record.profit_micro, currency)}`} />
            </div>
          </Panel>

          <div>
            <h3 className="mb-2 text-[12px] font-medium text-primary">
              Supplier Attempts (Retry Chain) · {attempts.length}
            </h3>
            {attempts.length === 0 ? (
              <div className="rounded-control border border-hairline bg-canvas px-3 py-3 text-[12px] text-tertiary">
                No supplier attempts recorded for this request.
              </div>
            ) : (
              <div className="space-y-2">
                {attempts
                  .slice()
                  .sort((a, b) => a.attempt - b.attempt)
                  .map((att) => (
                    <div key={`${att.attempt}-${att.route_id}`} className="rounded-control border border-hairline bg-canvas p-3 text-[12px]">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="font-medium text-primary tabular-mono">
                          #{att.attempt} · {att.provider_name || att.provider_id}
                        </span>
                        <Badge tone={att.status === "settled" ? "healthy" : att.status === "unknown" ? "warning" : "neutral"}>
                          {att.status}
                        </Badge>
                      </div>
                      <div className="mt-1.5 grid grid-cols-1 gap-x-4 text-[11px] text-secondary tabular-mono md:grid-cols-2">
                        <span>Route: {att.route_id}</span>
                        <span>Provider: {att.provider_id}</span>
                        <span>Cost Rev: {att.cost_revision}</span>
                        <span>
                          {formatMicroAmount(att.original_micro, att.currency)} → {formatMicroAmount(att.cost_micro, att.currency)}
                        </span>
                        <span>Currency: {att.currency}</span>
                        <span>{new Date(att.created_at).toLocaleString()}</span>
                      </div>
                    </div>
                  ))}
              </div>
            )}
          </div>
        </div>
      ) : null}
    </Drawer>
  );
}
