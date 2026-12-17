import { useEffect, useState, type ReactNode } from "react";
import { Badge, Drawer, MetricStrip, Panel, SkeletonBar } from "@/components/ui";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { adminEnumLabel } from "./adminEnums";
import { useStableAdminText } from "./adminStableText";
import { formatLogDuration, formatLogOutputTps } from "./requestLogFormat";
import { formatCount } from "./telemetry";
import type { AdminUsageDetailResponse } from "./types";

function MetaRow({ label, value, mono = true }: { label: string; value: ReactNode; mono?: boolean }) {
  return (
    <div className="flex items-baseline justify-between gap-3 border-b border-hairline py-1.5 text-[14px] last:border-b-0">
      <span className="shrink-0 text-secondary">{label}</span>
      <span className={mono ? "min-w-0 truncate text-right text-primary tabular-mono" : "min-w-0 truncate text-right text-primary"}>
        {value}
      </span>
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
  const ta = useStableAdminText();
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
          setErrMsg(err instanceof ApiError ? err.message : ta("requestDetailLoadFailed"));
        }
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [requestId, ta]);

  const record = detail?.record;
  const attempts = detail?.attempts ?? [];

  return (
    <Drawer
      open={Boolean(requestId)}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={requestId ? ta("requestDetailTitle").replace("{id}", requestId.slice(0, 14)) : ta("logsDetailTitle")}
      subtitle={record ? `${record.model_id} · ${new Date(record.created_at).toLocaleString()}` : undefined}
    >
      {loading ? (
        <div className="space-y-3">
          <SkeletonBar className="h-16 w-full" />
          <SkeletonBar className="h-48 w-full" />
        </div>
      ) : null}
      {errMsg ? (
        <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[14px] text-danger">
          {errMsg}
        </div>
      ) : null}

      {detail && record ? (
        <div className="space-y-4">
          <MetricStrip
            compact
            items={[
              { label: ta("revenueLabel"), value: formatMicroAmount(detail.revenue_micro, currency) },
              { label: ta("detailSettledCost"), value: formatMicroAmount(detail.settled_cost_micro, currency) },
              {
                label: ta("detailProfit"),
                value: formatMicroAmount(detail.profit_micro, currency),
                tone: detail.profit_micro >= 0 ? "healthy" : "danger",
              },
              {
                label: ta("detailMargin"),
                value: `${(detail.margin_bps / 100).toFixed(1)}%`,
                tone: detail.margin_bps >= 0 ? "healthy" : "danger",
              },
            ]}
          />

          <Panel className="p-5">
            <h3 className="mb-2 text-[14px] font-semibold text-primary">{ta("detailMetaTitle")}</h3>
            <div className="grid grid-cols-1 gap-x-4 md:grid-cols-2">
              <MetaRow label={ta("logsColRequestId")} value={record.request_id} />
              <MetaRow label={ta("logsUserId")} value={record.user_id || "--"} />
              <MetaRow label={ta("detailApiKeyId")} value={record.api_key_id || "--"} />
              <MetaRow label={ta("logsModelId")} value={record.model_id} />
              <MetaRow label={ta("logsProviderId")} value={record.provider_id || "--"} />
              <MetaRow label={ta("routeIdLabel")} value={record.route_id || "--"} />
              <MetaRow label={ta("colUpstreamModel")} value={record.upstream_model || "--"} />
              <MetaRow label={ta("protocolLabel")} value={record.protocol || "--"} />
              <MetaRow label={ta("endpointLabel")} value={record.endpoint || "--"} />
              <MetaRow label={ta("detailStream")} value={record.is_stream ? ta("yesLabel") : ta("noLabel")} mono={false} />
              <MetaRow label={ta("logsTokens")} value={`${formatCount(record.input_tokens)} / ${formatCount(record.output_tokens)}`} />
              <MetaRow label={ta("detailCacheRead")} value={formatCount(record.cached_input_tokens)} />
              <MetaRow label={ta("detailCacheWrite")} value={formatCount(record.cache_write_tokens)} />
              <MetaRow label={ta("detailReasoningTokens")} value={formatCount(record.reasoning_tokens)} />
              <MetaRow label={ta("logsCharge")} value={formatMicroAmount(record.charge_micro, currency)} />
              <MetaRow label={ta("detailFundingSource")} value={record.funding_source || "--"} mono={false} />
              <MetaRow label={ta("detailWalletDebit")} value={formatMicroAmount(record.wallet_debit_micro, currency)} />
              <MetaRow label={ta("debtLabel")} value={formatMicroAmount(record.debt_micro, currency)} />
              <MetaRow label={ta("detailAllowance")} value={formatMicroAmount(record.allowance_micro, currency)} />
              <MetaRow label={ta("detailTtft")} value={formatLogDuration(record.ttft_ms)} />
              <MetaRow label={ta("detailDuration")} value={formatLogDuration(record.duration_ms)} />
              <MetaRow label={ta("detailOutputSpeed")} value={formatLogOutputTps(record)} />
              <MetaRow label={ta("detailHttpStatus")} value={record.status_code} />
              <MetaRow label={ta("logsErrorCode")} value={record.error_code || "--"} />
              <MetaRow label={ta("detailSettledCostProfit")} value={`${formatMicroAmount(record.settled_cost_micro, currency)} / ${formatMicroAmount(record.profit_micro, currency)}`} />
            </div>
          </Panel>

          <div>
            <h3 className="mb-2 text-[14px] font-semibold text-primary">
              {ta("logsRetryChain")} · {attempts.length}
            </h3>
            {attempts.length === 0 ? (
              <div className="rounded-control border border-hairline bg-canvas px-3 py-3 text-[14px] text-tertiary">
                {ta("detailNoAttempts")}
              </div>
            ) : (
              <div className="space-y-2">
                {attempts
                  .slice()
                  .sort((a, b) => a.attempt - b.attempt)
                  .map((att) => (
                    <div key={`${att.attempt}-${att.route_id}`} className="rounded-control border border-hairline bg-canvas p-4 text-[14px]">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="font-medium text-primary">
                          <span className="tabular-mono">#{att.attempt}</span> · {att.provider_name || att.provider_id}
                        </span>
                        <Badge tone={att.status === "settled" ? "healthy" : att.status === "unknown" ? "warning" : "neutral"}>
                          {adminEnumLabel(ta, att.status)}
                        </Badge>
                      </div>
                      <div className="mt-2 grid grid-cols-1 gap-x-4 gap-y-1 text-[12px] text-secondary md:grid-cols-2">
                        <span>{ta("detailRouteLabel")}: <span className="tabular-mono text-primary">{att.route_id}</span></span>
                        <span>{ta("providerLabel")}: <span className="tabular-mono text-primary">{att.provider_id}</span></span>
                        <span>{ta("detailCostRevLabel")}: <span className="tabular-mono text-primary">{att.cost_revision}</span></span>
                        <span>
                          <span className="tabular-mono text-primary">{formatMicroAmount(att.original_micro, att.currency)}</span> →{" "}
                          <span className="tabular-mono text-primary">{formatMicroAmount(att.cost_micro, att.currency)}</span>
                        </span>
                        <span>{ta("currencyLabel")}: <span className="tabular-mono text-primary">{att.currency}</span></span>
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
