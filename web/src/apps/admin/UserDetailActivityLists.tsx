import { Badge, Panel } from "@/components/ui";
import { formatMicroAmount } from "@/lib/api";
import type { AdminUserDetailResponse } from "./types";

export function UserDetailActivityLists({
  detail,
  currency,
}: {
  detail: AdminUserDetailResponse;
  currency: string;
}) {
  const keys = detail.keys ?? [];
  const subscriptions = detail.subscriptions ?? [];
  const ledger = detail.recent_ledger ?? [];
  const usage = detail.recent_usage ?? [];
  return (
    <>
      <Panel className="p-3">
        <h3 className="mb-1.5 text-[12px] font-medium text-primary">API Keys · {keys.length}</h3>
        {keys.length === 0 ? (
          <div className="text-[12px] text-tertiary">No API keys.</div>
        ) : (
          keys.map((k) => (
            <div key={k.id} className="flex items-center justify-between gap-2 border-b border-hairline py-1 text-[12px] last:border-b-0">
              <span className="truncate text-primary tabular-mono">{k.name || "Untitled"} · {k.key_prefix}...</span>
              <Badge tone={k.status === "active" ? "healthy" : "neutral"}>{k.status}</Badge>
            </div>
          ))
        )}
      </Panel>

      <Panel className="p-3">
        <h3 className="mb-1.5 text-[12px] font-medium text-primary">Subscriptions · {subscriptions.length}</h3>
        {subscriptions.length === 0 ? (
          <div className="text-[12px] text-tertiary">No subscriptions.</div>
        ) : (
          subscriptions.map((s) => (
            <div key={s.id} className="flex items-center justify-between gap-2 border-b border-hairline py-1 text-[12px] last:border-b-0">
              <span className="truncate text-primary tabular-mono">
                {s.plan_name || s.plan_id} · exp {s.expires_at ? new Date(s.expires_at).toLocaleDateString() : "--"}
              </span>
              <Badge tone={s.status === "active" ? "healthy" : "neutral"}>{s.status}</Badge>
            </div>
          ))
        )}
      </Panel>

      <Panel className="p-3">
        <h3 className="mb-1.5 text-[12px] font-medium text-primary">Recent Ledger · {ledger.length}</h3>
        {ledger.length === 0 ? (
          <div className="text-[12px] text-tertiary">No ledger entries.</div>
        ) : (
          ledger.map((l) => (
            <div key={l.id} className="flex flex-wrap items-center justify-between gap-2 border-b border-hairline py-1 text-[12px] last:border-b-0">
              <span className="text-primary tabular-mono">
                {l.entry_type} · {formatMicroAmount(l.amount_micro, currency)} → {formatMicroAmount(l.balance_after_micro, currency)}
              </span>
              <span className="truncate text-[11px] text-tertiary">{l.note || new Date(l.created_at).toLocaleString()}</span>
            </div>
          ))
        )}
      </Panel>

      <Panel className="p-3">
        <h3 className="mb-1.5 text-[12px] font-medium text-primary">Recent Usage · {usage.length}</h3>
        {usage.length === 0 ? (
          <div className="text-[12px] text-tertiary">No recent usage.</div>
        ) : (
          usage.map((u) => (
            <div key={u.request_id} className="flex items-center justify-between gap-2 border-b border-hairline py-1 text-[12px] last:border-b-0">
              <span className="truncate text-primary tabular-mono">
                {u.model_id} · {u.status_code} · {formatMicroAmount(u.charge_micro, currency)}
              </span>
              <span className="shrink-0 text-[11px] text-tertiary tabular-mono">
                {new Date(u.created_at).toLocaleTimeString()}
              </span>
            </div>
          ))
        )}
      </Panel>
    </>
  );
}
