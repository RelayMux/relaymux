import { useEffect, useState } from "react";
import { Badge, DataTable, Panel, PanelHeader, SkeletonBar, type ColumnDef } from "@/components/ui";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { statusLabel, TABLE_PAGE_SIZE_OPTIONS } from "./portal-labels";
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
  const tx = useSurfaceText();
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
      sortable: true,
      sortValue: (r) => r.plan_name || r.plan_id,
      cell: (r) => (
        <div className="flex flex-col gap-0.5">
          <span className="font-medium text-primary">{r.plan_name || r.plan_id}</span>
          <span className="text-[12px] text-tertiary">
            {tx("surface.planDays").replace("{days}", String(r.duration_days))} ·{" "}
            <span className="tabular-mono">{formatMicroAmount(r.price_micro, currency)}</span>
          </span>
        </div>
      ),
    },
    {
      key: "status",
      header: t("portal.billingSubStatus"),
      sortable: true,
      sortValue: (r) => statusLabel(r.status, tx),
      cell: (r) => (
        <Badge tone={subStatusTone(r.status)} className="text-[12px]">
          {statusLabel(r.status, tx)}
        </Badge>
      ),
    },
    {
      key: "quota",
      header: t("portal.billingSubQuota"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.quota_5h_micro ?? -1,
      align: "right",
      cell: (r) =>
        `${r.quota_5h_micro ? formatMicroAmount(r.quota_5h_micro, currency) : "--"} / ${
          r.quota_7d_micro ? formatMicroAmount(r.quota_7d_micro, currency) : "--"
        }`,
    },
    {
      key: "starts",
      header: t("portal.billingSubStarts"),
      sortable: true,
      sortValue: (r) => new Date(r.starts_at).getTime(),
      cell: (r) => (
        <span className="whitespace-nowrap text-secondary">
          {new Date(r.starts_at).toLocaleDateString()}
        </span>
      ),
    },
    {
      key: "expires",
      header: t("portal.billingSubExpires"),
      sortable: true,
      sortValue: (r) => new Date(r.expires_at).getTime(),
      cell: (r) => (
        <span className="whitespace-nowrap text-secondary">
          {new Date(r.expires_at).toLocaleDateString()}
        </span>
      ),
    },
    {
      key: "wallet",
      header: t("portal.billingSubWallet"),
      sortable: true,
      sortValue: (r) => (r.wallet_opt_in ? t("portal.billingSubEnabled") : t("portal.billingSubDisabled")),
      align: "right",
      cell: (r) => (
        <Badge tone={r.wallet_opt_in ? "accent" : "neutral"} className="text-[12px]">
          {r.wallet_opt_in ? t("portal.billingSubEnabled") : t("portal.billingSubDisabled")}
        </Badge>
      ),
    },
  ];

  return (
    <Panel>
      <PanelHeader
        title={<h2 className="text-[16px] font-semibold text-primary">{t("portal.billingSubsTitle")}</h2>}
        action={
          <span className="text-[12px] text-tertiary">
            <span className="tabular-mono">{items.length.toLocaleString()}</span> {t("portal.records")}
          </span>
        }
      />
      <div className="p-5">
        {errorMsg ? (
          <div role="alert" className="mb-3 rounded-control border border-danger-border bg-danger-bg px-3.5 py-2.5 text-[14px] text-danger">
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
            framed={false}
            enableColumnToggle
            pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
          />
        )}
      </div>
    </Panel>
  );
}
