import { useEffect, useState } from "react";
import { Badge, DataTable, Panel, PanelHeader, SkeletonBar, type ColumnDef } from "@/components/ui";
import { useI18n } from "@/i18n";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import type { PortalSubscriptionHistoryItem } from "./types";

function subStatusTone(status: string): "healthy" | "warning" | "danger" | "neutral" {
  if (status === "active") return "healthy";
  if (status === "cancelled" || status === "revoked" || status === "expired") return "neutral";
  if (status === "pending") return "warning";
  return "danger";
}

export function PortalSubscriptionHistory({
  currency,
  refreshKey,
}: {
  currency: string;
  refreshKey: number;
}) {
  const { t } = useI18n();
  const [items, setItems] = useState<PortalSubscriptionHistoryItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [errorMsg, setErrorMsg] = useState("");

  useEffect(() => {
    let active = true;
    setLoading(true);
    setErrorMsg("");
    apiRequest<{ data?: PortalSubscriptionHistoryItem[] }>("/api/v1/portal/subscriptions")
      .then((res) => {
        if (active) setItems(res.data ?? []);
      })
      .catch((err) => {
        if (active) setErrorMsg(err instanceof ApiError ? err.message : "load_failed");
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [refreshKey]);

  const columns: ColumnDef<PortalSubscriptionHistoryItem>[] = [
    {
      key: "plan",
      header: t("portal.billingSubPlan"),
      cell: (r) => (
        <div className="flex flex-col gap-0.5">
          <span className="font-medium text-primary">{r.plan_name || r.plan_id}</span>
          <span className="text-[11px] text-tertiary tabular-mono">
            {r.duration_days}d · {formatMicroAmount(r.price_micro, currency)}
          </span>
        </div>
      ),
    },
    {
      key: "status",
      header: t("portal.billingSubStatus"),
      cell: (r) => <Badge tone={subStatusTone(r.status)}>{r.status}</Badge>,
    },
    {
      key: "quota",
      header: t("portal.billingSubQuota"),
      mono: true,
      align: "right",
      cell: (r) =>
        `${r.quota_5h_micro ? formatMicroAmount(r.quota_5h_micro, currency) : "--"} / ${
          r.quota_7d_micro ? formatMicroAmount(r.quota_7d_micro, currency) : "--"
        }`,
    },
    {
      key: "starts",
      header: t("portal.billingSubStarts"),
      mono: true,
      cell: (r) => (
        <span className="whitespace-nowrap text-[12px] text-secondary">
          {new Date(r.starts_at).toLocaleDateString()}
        </span>
      ),
    },
    {
      key: "expires",
      header: t("portal.billingSubExpires"),
      mono: true,
      cell: (r) => (
        <span className="whitespace-nowrap text-[12px] text-secondary">
          {new Date(r.expires_at).toLocaleDateString()}
        </span>
      ),
    },
    {
      key: "wallet",
      header: t("portal.billingSubWallet"),
      align: "right",
      cell: (r) => (
        <Badge tone={r.wallet_opt_in ? "accent" : "neutral"}>
          {r.wallet_opt_in ? t("portal.billingSubEnabled") : t("portal.billingSubDisabled")}
        </Badge>
      ),
    },
  ];

  return (
    <Panel>
      <PanelHeader
        title={t("portal.billingSubsTitle")}
        action={
          <span className="text-[12px] text-tertiary tabular-mono">
            {items.length.toLocaleString()} {t("portal.records")}
          </span>
        }
      />
      <div className="p-3">
        {errorMsg ? (
          <div role="alert" className="mb-3 rounded-control border border-danger-border bg-danger-bg px-3 py-2 text-[12px] text-danger">
            {errorMsg === "load_failed" ? t("portal.loadingFailed") : errorMsg}
          </div>
        ) : null}
        {loading && items.length === 0 ? (
          <SkeletonBar className="h-28 w-full" />
        ) : (
          <DataTable
            columns={columns}
            rows={items}
            rowKey={(r) => r.id}
            emptyMessage={t("portal.billingSubsEmpty")}
            className="border-0"
          />
        )}
      </div>
    </Panel>
  );
}
