import { type FormEvent, useState } from "react";
import { Button, Input } from "@/components/ui";
import { Checkbox, Select, SelectOption } from "@/components/ui/form-controls";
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
    <section className="space-y-3 border-t border-arco-border-2 pt-4">
      <h3 className="text-[14px] font-semibold text-arco-text-1">{ta("tierOverrideTitle")}</h3>
      {msg ? (
        <div
          role="status"
          aria-live="polite"
          className="rounded-arco-medium bg-arco-success-light-1 px-3 py-1.5 text-[12px] text-arco-success-6"
        >
          {msg}
        </div>
      ) : null}
      {errMsg ? (
        <div
          role="alert"
          className="rounded-arco-medium bg-arco-danger-light-1 px-3 py-1.5 text-[12px] text-arco-danger-6"
        >
          {errMsg}
        </div>
      ) : null}
      <div className="space-y-1.5 text-[12px]">
        <div className="text-arco-text-2">
          {ta("explicitOverrideLabel")}{" "}
          <span className="text-arco-text-1">
            {ov
              ? `${ovTierName} · RPM ${ov.rpm_limit_override ?? ta("tierDefaultWord")} · ${ta("tierFieldConc")} ${ov.max_concurrency_override ?? ta("tierDefaultWord")} · ${ta("tierFieldAsync")} ${ov.max_async_tasks_override ?? ta("tierDefaultWord")} · ${ta("bypassLabel")} ${ov.bypass_rate_limits ? ta("yesLabel") : ta("noLabel")}`
              : ta("noOverrideInherit")}
          </span>
        </div>
        <div className="text-arco-text-2">
          {ta("effectiveTierLabel")}{" "}
          <span className="text-arco-text-1">
            {tierLabel} · {limits?.rpm_limit ?? detail.effective_tier?.rpm_limit ?? 0} RPM ·{" "}
            {limits?.max_concurrency ?? detail.effective_tier?.max_concurrency ?? 0} {ta("tierFieldConc")} ·{" "}
            {limits?.max_async_tasks ?? detail.effective_tier?.max_async_tasks ?? 0} {ta("tierFieldAsync")} · {ta("bypassLabel")}{" "}
            {limits?.bypass_rate_limits ? ta("yesLabel") : ta("noLabel")}
          </span>
        </div>
        <div className="break-words text-[12px] text-arco-text-3 tabular-mono">
          {ta("allowedModelsColon")}{" "}
          {(limits?.allowed_models ?? detail.effective_tier?.allowed_models ?? []).join(", ") || "*"}
        </div>
      </div>
      <form onSubmit={handleSaveOverride} className="grid grid-cols-1 gap-3 border-t border-arco-border-2 pt-4 sm:grid-cols-2">
        <div className="sm:col-span-2">
          <Select
            id="user-override-tier"
            label={ta("overrideTierLabel")}
            value={tierId}
            onChange={setTierId}
          >
            {tiers.length === 0 && detail.effective_tier ? (
              <SelectOption value={detail.effective_tier.id}>{detail.effective_tier.name}</SelectOption>
            ) : null}
            {tiers.map((t) => (
              <SelectOption key={t.id} value={t.id}>
                {t.name} ({t.slug})
              </SelectOption>
            ))}
          </Select>
        </div>
        <Input
          id="user-override-rpm"
          label={ta("overrideRpm")}
          type="number"
          min="1"
          value={ovRpm}
          onChange={(e) => setOvRpm(e.target.value)}
          placeholder={ta("overridePlaceholder")}
          className="tabular-mono"
        />
        <Input
          id="user-override-concurrency"
          label={ta("overrideConcurrency")}
          type="number"
          min="1"
          value={ovConc}
          onChange={(e) => setOvConc(e.target.value)}
          placeholder={ta("overridePlaceholder")}
          className="tabular-mono"
        />
        <Input
          id="user-override-async"
          label={ta("overrideAsync")}
          type="number"
          min="1"
          value={ovAsync}
          onChange={(e) => setOvAsync(e.target.value)}
          placeholder={ta("overridePlaceholder")}
          className="tabular-mono"
        />
        <div className="flex items-end pb-1.5">
          <Checkbox checked={ovBypass} onChange={(e) => setOvBypass(e.target.checked)}>
            bypass_rate_limits
          </Checkbox>
        </div>
        <div className="flex justify-end sm:col-span-2">
          <Button type="submit" size="sm" variant="primary" disabled={busy}>
            {ta("applyTierOverrideBtn")}
          </Button>
        </div>
      </form>
    </section>
  );
}
