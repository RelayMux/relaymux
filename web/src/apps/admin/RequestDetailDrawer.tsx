import { useEffect, useState, type ReactNode } from "react";
import { Badge, Drawer, MetricStrip, ModelVendorIcon, Panel, PanelHeader, SkeletonBar } from "@/components/ui";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { adminEnumLabel } from "./adminEnums";
import { useStableAdminText } from "./adminStableText";
import { formatLogDuration, formatLogOutputTps, sourceLabels } from "./requestLogFormat";
import { formatCount } from "./telemetry";
import type { AdminUsageDetailResponse } from "./types";

function MetaRow({ label, value, mono = true }: { label: string; value: ReactNode; mono?: boolean }) {
  return (
    <div className="min-w-0 py-2">
      <dt className="text-[12px] font-medium text-fg-2">{label}</dt>
      <dd
        className={
          mono
            ? "mt-0.5 break-all font-mono text-[14px] tabular-nums text-fg"
            : "mt-0.5 break-words text-[14px] text-fg"
        }
      >
        {value}
      </dd>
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
        <div
          role="alert"
          className="rounded-md bg-negative-bg px-3 py-2 text-[14px] text-negative-fg"
        >
          <span className="break-words">{errMsg}</span>
        </div>
      ) : null}

      {detail && record ? (
        <div className="space-y-5">
          <MetricStrip
            compact
            items={[
              { label: ta("revenueLabel"), value: formatMicroAmount(detail.revenue_micro, record.currency || currency) },
              { label: ta("detailSettledCost"), value: formatMicroAmount(detail.settled_cost_micro, record.currency || currency) },
              {
                label: ta("detailProfit"),
                value: formatMicroAmount(detail.profit_micro, record.currency || currency),
                tone: detail.profit_micro >= 0 ? "healthy" : "danger",
              },
              {
                label: ta("detailMargin"),
                value: `${(detail.margin_bps / 100).toFixed(1)}%`,
                tone: detail.margin_bps >= 0 ? "healthy" : "danger",
              },
            ]}
          />

          <Panel className="min-w-0">
            <PanelHeader title={ta("detailMetaTitle")} />
            <dl className="grid grid-cols-1 gap-x-5 px-4 pb-2 sm:grid-cols-2 md:px-5">
              <MetaRow label={ta("logsColRequestId")} value={record.request_id} />
              <MetaRow
                label={ta("logsSessionSource")}
                mono={false}
                value={
                  <Badge tone={record.session_source ? "accent" : "neutral"}>
                    {ta(sourceLabels[record.session_source ?? ""])}
                  </Badge>
                }
              />
              <MetaRow label={ta("logsUserId")} value={record.user_id || "--"} />
              <MetaRow label={ta("detailApiKeyId")} value={record.api_key_id || "--"} />
              <MetaRow
                label={ta("logsModelId")}
                value={
                  <span className="inline-flex max-w-full items-center gap-1.5">
                    <ModelVendorIcon modelId={record.model_id} size="sm" />
                    <span className="min-w-0 break-all">{record.model_id}</span>
                  </span>
                }
              />
              <MetaRow label={ta("logsProviderId")} value={record.provider_id || "--"} />
              <MetaRow label={ta("routeIdLabel")} value={record.route_id || "--"} />
              <MetaRow
                label={ta("colUpstreamModel")}
                value={
                  record.upstream_model ? (
                    <span className="inline-flex max-w-full items-center gap-1.5">
                      <ModelVendorIcon modelId={record.upstream_model} size="sm" />
                      <span className="min-w-0 break-all">{record.upstream_model}</span>
                    </span>
                  ) : "--"
                }
              />
              <MetaRow label={ta("protocolLabel")} value={record.protocol || "--"} />
              <MetaRow label={ta("endpointLabel")} value={record.endpoint || "--"} />
              <MetaRow label={ta("detailStream")} value={record.is_stream ? ta("yesLabel") : ta("noLabel")} mono={false} />
              <MetaRow label={ta("logsTokens")} value={`${formatCount(record.input_tokens)} / ${formatCount(record.output_tokens)}`} />
              <MetaRow label={ta("detailCacheRead")} value={formatCount(record.cached_input_tokens)} />
              <MetaRow label={ta("detailCacheWrite")} value={formatCount(record.cache_write_tokens)} />
              <MetaRow label={ta("detailReasoningTokens")} value={formatCount(record.reasoning_tokens)} />
              <MetaRow label={ta("logsCharge")} value={formatMicroAmount(record.charge_micro_exact ?? record.charge_micro, record.currency || currency)} />
              <MetaRow label={ta("detailFundingSource")} value={record.funding_source || "--"} mono={false} />
              <MetaRow label={ta("detailWalletDebit")} value={formatMicroAmount(record.wallet_debit_micro, record.currency || currency)} />
              <MetaRow label={ta("debtLabel")} value={formatMicroAmount(record.debt_micro, record.currency || currency)} />
              <MetaRow label={ta("detailAllowance")} value={formatMicroAmount(record.allowance_micro, record.currency || currency)} />
              <MetaRow label={ta("detailTtft")} value={formatLogDuration(record.ttft_ms)} />
              <MetaRow label={ta("detailDuration")} value={formatLogDuration(record.duration_ms)} />
              <MetaRow label={ta("detailOutputSpeed")} value={formatLogOutputTps(record)} />
              <MetaRow label={ta("detailHttpStatus")} value={record.status_code} />
              <MetaRow label={ta("logsErrorCode")} value={record.error_code || "--"} />
              <MetaRow label={ta("detailSettledCostProfit")} value={`${formatMicroAmount(record.settled_cost_micro, record.currency || currency)} / ${formatMicroAmount(record.profit_micro, record.currency || currency)}`} />
            </dl>
          </Panel>

          <Panel className="min-w-0">
            <PanelHeader title={`${ta("logsRetryChain")} · ${attempts.length}`} />
            {attempts.length === 0 ? (
              <div className="p-4 text-[14px] text-fg-2 md:p-5">{ta("detailNoAttempts")}</div>
            ) : (
              <div className="flex flex-col gap-4 p-4 md:p-5">
                {attempts
                  .slice()
                  .sort((a, b) => a.attempt - b.attempt)
                  .map((att) => (
                    <div key={`${att.attempt}-${att.route_id}`} className="min-w-0 space-y-2 text-[14px]">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="min-w-0 break-all font-medium text-fg">
                          <span className="font-mono tabular-nums">#{att.attempt}</span> · {att.provider_name || att.provider_id}
                        </span>
                        <Badge tone={att.status === "settled" ? "healthy" : att.status === "unknown" ? "warning" : "neutral"}>
                          {adminEnumLabel(ta, att.status)}
                        </Badge>
                      </div>
                      <div className="grid grid-cols-1 gap-x-4 gap-y-1 text-[12px] text-fg-2 sm:grid-cols-2">
                        <span className="min-w-0 break-all">
                          {ta("detailRouteLabel")}: <span className="font-mono tabular-nums text-fg">{att.route_id}</span>
                        </span>
                        <span className="min-w-0 break-all">
                          {ta("providerLabel")}: <span className="font-mono tabular-nums text-fg">{att.provider_id}</span>
                        </span>
                        <span>
                          {ta("detailCostRevLabel")}: <span className="font-mono tabular-nums text-fg">{att.cost_revision}</span>
                        </span>
                        <span className="min-w-0 break-all">
                          <span className="font-mono tabular-nums text-fg">{formatMicroAmount(att.original_micro, att.currency)}</span> →{" "}
                          <span className="font-mono tabular-nums text-fg">{formatMicroAmount(att.cost_micro, record.currency || currency)}</span>
                        </span>
                        <span>
                          {ta("currencyLabel")}: <span className="font-mono tabular-nums text-fg">{att.currency}</span>
                        </span>
                        <span>{new Date(att.created_at).toLocaleString()}</span>
                      </div>
                    </div>
                  ))}
              </div>
            )}
          </Panel>
        </div>
      ) : null}
    </Drawer>
  );
}
