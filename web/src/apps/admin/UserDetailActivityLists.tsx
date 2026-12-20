import { Badge } from "@/components/ui";
import { formatMicroAmount } from "@/lib/api";
import { adminEnumLabel } from "./adminEnums";
import { useCommerceText } from "./commerceI18n";
import type { AdminUserDetailResponse } from "./types";

export function UserDetailActivityLists({
  detail,
  currency,
}: {
  detail: AdminUserDetailResponse;
  currency: string;
}) {
  const ta = useCommerceText();
  const keys = detail.keys ?? [];
  const subscriptions = detail.subscriptions ?? [];
  const ledger = detail.recent_ledger ?? [];
  const usage = detail.recent_usage ?? [];
  return (
    <>
      <section className="space-y-2 border-t border-arco-border-2 pt-4">
        <h3 className="text-[14px] font-semibold text-arco-text-1">
          {ta("activityKeysTitle").replace("{count}", String(keys.length))}
        </h3>
        {keys.length === 0 ? (
          <p className="text-[14px] text-arco-text-3">{ta("activityKeysEmpty")}</p>
        ) : (
          <ul className="divide-y divide-arco-border-2 text-[14px]">
            {keys.map((k) => (
              <li key={k.id} className="flex items-center justify-between gap-2 py-2">
                <span className="truncate text-arco-text-1">
                  {k.name || ta("untitled")} · <span className="tabular-mono">{k.key_prefix}...</span>
                </span>
                <div className="flex shrink-0 flex-wrap justify-end gap-1">
                  {k.allowed_ips?.length ? (
                    <Badge>{ta("commerceKeyIPRuleCount").replace("{count}", String(k.allowed_ips.length))}</Badge>
                  ) : null}
                  <Badge tone={k.status === "active" ? "healthy" : "neutral"}>
                    {adminEnumLabel(ta, k.status)}
                  </Badge>
                </div>
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="space-y-2 border-t border-arco-border-2 pt-4">
        <h3 className="text-[14px] font-semibold text-arco-text-1">
          {ta("activitySubsTitle").replace("{count}", String(subscriptions.length))}
        </h3>
        {subscriptions.length === 0 ? (
          <p className="text-[14px] text-arco-text-3">{ta("activitySubsEmpty")}</p>
        ) : (
          <ul className="divide-y divide-arco-border-2 text-[14px]">
            {subscriptions.map((s) => (
              <li key={s.id} className="flex items-center justify-between gap-2 py-2">
                <span className="truncate text-arco-text-1">
                  {s.plan_name || s.plan_id}
                  {ta("activityExpPrefix")} {s.expires_at ? new Date(s.expires_at).toLocaleDateString() : "--"}
                </span>
                <Badge tone={s.status === "active" ? "healthy" : "neutral"}>
                  {adminEnumLabel(ta, s.status)}
                </Badge>
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="space-y-2 border-t border-arco-border-2 pt-4">
        <h3 className="text-[14px] font-semibold text-arco-text-1">
          {ta("activityLedgerTitle").replace("{count}", String(ledger.length))}
        </h3>
        {ledger.length === 0 ? (
          <p className="text-[14px] text-arco-text-3">{ta("activityLedgerEmpty")}</p>
        ) : (
          <ul className="divide-y divide-arco-border-2 text-[14px]">
            {ledger.map((l) => (
              <li key={l.id} className="flex flex-wrap items-center justify-between gap-2 py-2">
                <span className="text-arco-text-1">
                  <span className="tabular-mono">{l.entry_type}</span> ·{" "}
                  <span className="tabular-mono">{formatMicroAmount(l.amount_micro, currency)}</span> →{" "}
                  <span className="tabular-mono">{formatMicroAmount(l.balance_after_micro, currency)}</span>
                </span>
                <span className="truncate text-[12px] text-arco-text-3">
                  {l.note || new Date(l.created_at).toLocaleString()}
                </span>
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="space-y-2 border-t border-arco-border-2 pt-4">
        <h3 className="text-[14px] font-semibold text-arco-text-1">
          {ta("activityUsageTitle").replace("{count}", String(usage.length))}
        </h3>
        {usage.length === 0 ? (
          <p className="text-[14px] text-arco-text-3">{ta("activityUsageEmpty")}</p>
        ) : (
          <ul className="divide-y divide-arco-border-2 text-[14px]">
            {usage.map((u) => (
              <li key={u.request_id} className="flex items-center justify-between gap-2 py-2">
                <span className="truncate text-arco-text-1">
                  <span className="tabular-mono">{u.model_id}</span> ·{" "}
                  <span className="tabular-mono">{u.status_code}</span> ·{" "}
                  <span className="tabular-mono">{formatMicroAmount(u.charge_micro, currency)}</span>
                </span>
                <span className="shrink-0 text-[12px] text-arco-text-3">
                  {new Date(u.created_at).toLocaleTimeString()}
                </span>
              </li>
            ))}
          </ul>
        )}
      </section>
    </>
  );
}
