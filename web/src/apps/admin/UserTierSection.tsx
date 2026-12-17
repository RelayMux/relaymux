import { type FormEvent, useState } from "react";
import { Button, Input, Panel } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { useAdminText } from "./i18n";
import type { AdminAccessTier, AdminUserDetailResponse } from "./types";

function parseNullableInt(raw: string): number | null {
  const value = raw.trim();
  if (value === "") return null;
  const n = Number(value);
  return Number.isFinite(n) ? Math.trunc(n) : null;
}

export function UserTierSection({
  detail,
  tiers,
  onChanged,
}: {
  detail: AdminUserDetailResponse;
  tiers: AdminAccessTier[];
  onChanged: () => Promise<void>;
}) {
  const ta = useAdminText();
  const ov = detail.explicit_override ?? null;
  const limits = detail.effective_limits;
  const [tierId, setTierId] = useState(ov?.tier_id || detail.effective_tier?.id || "");
  const [ovRpm, setOvRpm] = useState(ov?.rpm_limit_override != null ? String(ov.rpm_limit_override) : "");
  const [ovConc, setOvConc] = useState(
    ov?.max_concurrency_override != null ? String(ov.max_concurrency_override) : "",
  );
  const [ovAsync, setOvAsync] = useState(
    ov?.max_async_tasks_override != null ? String(ov.max_async_tasks_override) : "",
  );
  const [ovBypass, setOvBypass] = useState(Boolean(ov?.bypass_rate_limits));
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");

  const ovTierName = ov ? tiers.find((t) => t.id === ov.tier_id)?.name ?? ov.tier_id : "";
  const tierLabel = `${detail.effective_tier?.name ?? detail.effective_tier?.id ?? ""} (${limits?.tier_slug ?? detail.effective_tier?.slug ?? ""})`;

  async function handleSaveOverride(e: FormEvent) {
    e.preventDefault();
    setErrMsg("");
    setMsg("");
    setBusy(true);
    try {
      await apiRequest(`/api/v1/admin/users/${encodeURIComponent(detail.user.id)}/tier`, {
        method: "PUT",
        body: {
          tier_id: tierId || detail.effective_tier?.id || "",
          rpm_limit_override: parseNullableInt(ovRpm),
          max_concurrency_override: parseNullableInt(ovConc),
          max_async_tasks_override: parseNullableInt(ovAsync),
          bypass_rate_limits: ovBypass,
        },
      });
      setMsg(ta("tierOverrideAppliedMsg"));
      await onChanged();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("tierOverrideSaveFailed"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Panel className="p-5">
      <h3 className="text-[14px] font-semibold text-primary">{ta("tierOverrideTitle")}</h3>
      {msg ? (
        <div className="mt-2 rounded-control border border-healthy-border bg-healthy-subtle px-3 py-1.5 text-[12px] text-healthy">
          {msg}
        </div>
      ) : null}
      {errMsg ? (
        <div role="alert" className="mt-2 rounded-control border border-danger-border bg-danger-subtle px-3 py-1.5 text-[12px] text-danger">
          {errMsg}
        </div>
      ) : null}
      <div className="mt-2 space-y-1.5 text-[12px]">
        <div className="text-secondary">
          {ta("explicitOverrideLabel")}{" "}
          <span className="text-primary">
            {ov
              ? `${ovTierName} · RPM ${ov.rpm_limit_override ?? ta("tierDefaultWord")} · ${ta("tierFieldConc")} ${ov.max_concurrency_override ?? ta("tierDefaultWord")} · ${ta("tierFieldAsync")} ${ov.max_async_tasks_override ?? ta("tierDefaultWord")} · ${ta("bypassLabel")} ${ov.bypass_rate_limits ? ta("yesLabel") : ta("noLabel")}`
              : ta("noOverrideInherit")}
          </span>
        </div>
        <div className="text-secondary">
          {ta("effectiveTierLabel")}{" "}
          <span className="text-primary">
            {tierLabel} · {limits?.rpm_limit ?? detail.effective_tier?.rpm_limit ?? 0} RPM ·{" "}
            {limits?.max_concurrency ?? detail.effective_tier?.max_concurrency ?? 0} {ta("tierFieldConc")} ·{" "}
            {limits?.max_async_tasks ?? detail.effective_tier?.max_async_tasks ?? 0} {ta("tierFieldAsync")} · {ta("bypassLabel")}{" "}
            {limits?.bypass_rate_limits ? ta("yesLabel") : ta("noLabel")}
          </span>
        </div>
        <div className="break-words text-[12px] text-tertiary tabular-mono">
          {ta("allowedModelsColon")}{" "}
          {(limits?.allowed_models ?? detail.effective_tier?.allowed_models ?? []).join(", ") || "*"}
        </div>
      </div>
      <form onSubmit={handleSaveOverride} className="mt-3 grid grid-cols-2 gap-2 border-t border-hairline pt-3">
        <div className="col-span-2 flex flex-col gap-1.5">
          <label htmlFor="user-override-tier" className="text-[12px] font-medium text-secondary">
            {ta("overrideTierLabel")}
          </label>
          <select
            id="user-override-tier"
            value={tierId}
            onChange={(e) => setTierId(e.target.value)}
            className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
          >
            {tiers.length === 0 && detail.effective_tier ? (
              <option value={detail.effective_tier.id}>{detail.effective_tier.name}</option>
            ) : null}
            {tiers.map((t) => (
              <option key={t.id} value={t.id}>
                {t.name} ({t.slug})
              </option>
            ))}
          </select>
        </div>
        <Input label={ta("overrideRpm")} type="number" min="1" value={ovRpm} onChange={(e) => setOvRpm(e.target.value)} placeholder={ta("overridePlaceholder")} className="tabular-mono" />
        <Input label={ta("overrideConcurrency")} type="number" min="1" value={ovConc} onChange={(e) => setOvConc(e.target.value)} placeholder={ta("overridePlaceholder")} className="tabular-mono" />
        <Input label={ta("overrideAsync")} type="number" min="1" value={ovAsync} onChange={(e) => setOvAsync(e.target.value)} placeholder={ta("overridePlaceholder")} className="tabular-mono" />
        <label className="flex items-end gap-2 pb-1.5 text-[14px] text-secondary">
          <input type="checkbox" checked={ovBypass} onChange={(e) => setOvBypass(e.target.checked)} />
          <span>bypass_rate_limits</span>
        </label>
        <div className="col-span-2 flex justify-end">
          <Button type="submit" size="sm" variant="primary" disabled={busy}>
            {ta("applyTierOverrideBtn")}
          </Button>
        </div>
      </form>
    </Panel>
  );
}
