import { useCallback, useEffect, useRef, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import {
  billingBasis, billingResourceLabel, billingStatus, billingTotal, currentBillingPeriod, formatComputeUSD,
} from "./computeBilling";
import { useAdminText } from "./i18n";
import type { ComputeBillingSnapshot, ComputeConnection } from "./types-compute";

type ConnectionBill = {
  snapshot: ComputeBillingSnapshot;
  account_connection_count: number;
};

export function ComputeBillingDrawer({ connection, enabled, onClose, onSynced }: {
  connection: ComputeConnection;
  enabled: boolean;
  onClose: () => void;
  onSynced: () => Promise<void>;
}) {
  const ta = useAdminText();
  const [period, setPeriod] = useState(currentBillingPeriod);
  const [data, setData] = useState<ConnectionBill>();
  const [loading, setLoading] = useState(true);
  const [syncing, setSyncing] = useState(false);
  const [error, setError] = useState("");
  const [limit, setLimit] = useState(25);
  const sequence = useRef(0);
  const address = "/api/v1/admin/compute/connections/" + encodeURIComponent(connection.id) + "/billing";
  const cancelRead = useCallback(() => { ++sequence.current; }, []);

  const load = useCallback(async (selectedPeriod: string) => {
    const request = ++sequence.current;
    setLoading(true);
    try {
      const result = await apiRequest<ConnectionBill>(address + "?period=" + encodeURIComponent(selectedPeriod));
      if (request === sequence.current) setData(result);
    } catch {
      if (request === sequence.current) setError(ta("billingReadFailed"));
    } finally {
      if (request === sequence.current) setLoading(false);
    }
  }, [address, ta]);

  useEffect(() => {
    void load(currentBillingPeriod());
    return cancelRead;
  }, [cancelRead, load]);

  function changePeriod(next: string) {
    cancelRead();
    setPeriod(next);
    setData(undefined);
    setError("");
    setLimit(25);
    if (next) void load(next);
    else setLoading(false);
  }

  async function sync() {
    setSyncing(true);
    setError("");
    try {
      const result = await apiRequest<ConnectionBill>(address + "/sync", { method: "POST", body: { period } });
      setData(result);
    } catch (err) {
      if (!(err instanceof ApiError && err.code === "compute_billing_sync_failed")) {
        setError(err instanceof ApiError ? err.message : ta("billingReadFailed"));
      }
      await load(period);
    } finally {
      await onSynced();
      setSyncing(false);
    }
  }

  const bill = data?.snapshot;
  const summary = bill?.summary;
  const resources = bill?.resources ?? [];
  const date = (value: string) => new Date(value).toLocaleString();
  return <Drawer open onOpenChange={(next) => { if (!next && !syncing) onClose(); }}
    title={ta("billingTitle").replace("{name}", connection.name)}
    footer={<>
      <Button type="button" variant="ghost" disabled={syncing} onClick={onClose}>{ta("cancel")}</Button>
      <Button type="button" variant="primary" disabled={syncing || loading || !enabled || !connection.enabled || !period}
        loading={syncing} onClick={() => void sync()}>{ta("billingSync")}</Button>
    </>}>
    <div className="space-y-4">
      <p className="text-sm text-fg-2">{ta("billingProcurement")} · {ta("billingSeparate")}</p>
      <Input id="compute-billing-period" type="month" label={ta("billingPeriod")} value={period}
        min="2000-01" max={currentBillingPeriod()} disabled={syncing} onChange={(event) => changePeriod(event.target.value)} />
      {(loading || syncing) && <p role="status">{ta("billingSyncing")}</p>}
      {error && <p role="alert" className="text-negative-fg">{error}</p>}
      {bill && <>
        <div className="space-y-1 rounded-md border border-border p-3 text-sm">
          <p>{ta(billingStatus(bill))}{bill.is_current_period && " · " + ta("billingUnsettled")}</p>
          {bill.billing_account_id && <p className="break-all">{ta("billingAccount")} · {bill.billing_account_id}</p>}
          {data && data.account_connection_count > 1 && <p>{ta("billingShared").replace("{count}", String(data.account_connection_count))}</p>}
          {bill.last_synced_at && <p>{ta("billingLastSuccess")} · {date(bill.last_synced_at)}</p>}
          {bill.last_attempt_at && <p>{ta("billingLastAttempt")} · {date(bill.last_attempt_at)}</p>}
          {bill.sync_state === "failed" && <div role="alert" className="text-negative-fg">
            {bill.last_error && <p>{bill.last_error}</p>}
            {summary && <p>{ta("billingRetained")}</p>}
          </div>}
        </div>
        {summary && <>
          <section className="space-y-2">
            <h3 className="text-sm font-medium">{ta("billingAccount")} · {bill.period}</h3>
            <p className="tabular-mono text-xl" data-testid="billing-account-total">
              {billingTotal(summary)} {summary.currency}
            </p>
            <p className="text-sm">{ta(billingBasis(summary))}</p>
            {summary.amount_basis === "adjusted" && <p className="text-sm">
              {ta("billingMetered")} {formatComputeUSD(summary.metered_micro)}
              {" · "}{ta("billingAdjustments")} {formatComputeUSD(summary.adjustments_micro)}
            </p>}
          </section>
          {Boolean(summary.breakdown_micro?.length) && <details>
            <summary className="cursor-pointer text-sm">{ta("billingBreakdown")}</summary>
            <ul className="space-y-1 text-sm">
              {summary.breakdown_micro?.map((item) => <li key={item.kind} className="break-all">
                {item.kind} · {formatComputeUSD(item.micro)}
              </li>)}
            </ul>
          </details>}
          {bill.detail_status === "no_permission" && <p role="status">
            {ta("billingNoPermission")} · {ta("billingNoDeploymentDetail")}
          </p>}
          {bill.detail_status === "unavailable" && <p role="status">{ta("billingNoResourceDetail")}</p>}
          {resources.length > 0 && <section className="space-y-2">
            <h3 className="text-sm font-medium">{ta("billingResources")}</h3>
            <ul className="space-y-1 text-sm">
              {resources.slice(0, limit).map((item, index) => <li key={index} className="break-all">
                {[ta(billingResourceLabel(item.resource_kind)), item.resource_id, item.environment, formatComputeUSD(item.metered_micro)]
                  .filter(Boolean).join(" · ")}
              </li>)}
            </ul>
            {resources.length > limit && <Button type="button" variant="secondary" onClick={() => setLimit(limit + 25)}>
              {ta("billingMoreResources")}
            </Button>}
          </section>}
        </>}
      </>}
    </div>
  </Drawer>;
}
