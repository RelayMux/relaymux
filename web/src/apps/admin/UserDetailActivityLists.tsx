import { Badge, Panel } from "@/components/ui";
import { formatMicroAmount } from "@/lib/api";
import { adminEnumLabel } from "./adminEnums";
import { useAdminText } from "./i18n";
import type { AdminUserDetailResponse } from "./types";

export function UserDetailActivityLists({
  detail,
  currency,
}: {
  detail: AdminUserDetailResponse;
  currency: string;
}) {
  const ta = useAdminText();
  const keys = detail.keys ?? [];
  const subscriptions = detail.subscriptions ?? [];
  const ledger = detail.recent_ledger ?? [];
  const usage = detail.recent_usage ?? [];
  return (
    <>
      <Panel className="p-5">
        <h3 className="mb-2 text-[14px] font-semibold text-primary">{ta("activityKeysTitle").replace("{count}", String(keys.length))}</h3>
        {keys.length === 0 ? (
          <div className="text-[14px] text-tertiary">{ta("activityKeysEmpty")}</div>
        ) : (
          keys.map((k) => (
            <div key={k.id} className="flex items-center justify-between gap-2 border-b border-hairline py-1.5 text-[14px] last:border-b-0">
              <span className="truncate text-primary">{k.name || ta("untitled")} · <span className="tabular-mono">{k.key_prefix}...</span></span>
              <Badge tone={k.status === "active" ? "healthy" : "neutral"}>{adminEnumLabel(ta, k.status)}</Badge>
            </div>
          ))
        )}
      </Panel>

      <Panel className="p-5">
        <h3 className="mb-2 text-[14px] font-semibold text-primary">{ta("activitySubsTitle").replace("{count}", String(subscriptions.length))}</h3>
        {subscriptions.length === 0 ? (
          <div className="text-[14px] text-tertiary">{ta("activitySubsEmpty")}</div>
        ) : (
          subscriptions.map((s) => (
            <div key={s.id} className="flex items-center justify-between gap-2 border-b border-hairline py-1.5 text-[14px] last:border-b-0">
              <span className="truncate text-primary">
                {s.plan_name || s.plan_id}{ta("activityExpPrefix")} {s.expires_at ? new Date(s.expires_at).toLocaleDateString() : "--"}
              </span>
              <Badge tone={s.status === "active" ? "healthy" : "neutral"}>{adminEnumLabel(ta, s.status)}</Badge>
            </div>
          ))
        )}
      </Panel>

      <Panel className="p-5">
        <h3 className="mb-2 text-[14px] font-semibold text-primary">{ta("activityLedgerTitle").replace("{count}", String(ledger.length))}</h3>
        {ledger.length === 0 ? (
          <div className="text-[14px] text-tertiary">{ta("activityLedgerEmpty")}</div>
        ) : (
          ledger.map((l) => (
            <div key={l.id} className="flex flex-wrap items-center justify-between gap-2 border-b border-hairline py-1.5 text-[14px] last:border-b-0">
              <span className="text-primary">
                <span className="tabular-mono">{l.entry_type}</span> ·{" "}
                <span className="tabular-mono">{formatMicroAmount(l.amount_micro, currency)}</span> →{" "}
                <span className="tabular-mono">{formatMicroAmount(l.balance_after_micro, currency)}</span>
              </span>
              <span className="truncate text-[12px] text-tertiary">{l.note || new Date(l.created_at).toLocaleString()}</span>
            </div>
          ))
        )}
      </Panel>

      <Panel className="p-5">
        <h3 className="mb-2 text-[14px] font-semibold text-primary">{ta("activityUsageTitle").replace("{count}", String(usage.length))}</h3>
        {usage.length === 0 ? (
          <div className="text-[14px] text-tertiary">{ta("activityUsageEmpty")}</div>
        ) : (
          usage.map((u) => (
            <div key={u.request_id} className="flex items-center justify-between gap-2 border-b border-hairline py-1.5 text-[14px] last:border-b-0">
              <span className="truncate text-primary">
                <span className="tabular-mono">{u.model_id}</span> · <span className="tabular-mono">{u.status_code}</span> ·{" "}
                <span className="tabular-mono">{formatMicroAmount(u.charge_micro, currency)}</span>
              </span>
              <span className="shrink-0 text-[12px] text-tertiary">
                {new Date(u.created_at).toLocaleTimeString()}
              </span>
            </div>
          ))
        )}
      </Panel>
    </>
  );
}
