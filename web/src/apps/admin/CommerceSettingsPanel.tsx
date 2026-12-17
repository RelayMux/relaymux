import { RefreshCw } from "lucide-react";
import { type FormEvent, useCallback, useEffect, useState } from "react";
import { Button, Input, Panel } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { adminEnumLabel } from "./adminEnums";
import { useAdminText } from "./i18n";
import type { AdminSettingsPayload } from "./types";

export function CommerceSettingsPanel() {
  const ta = useAdminText();
  const [data, setData] = useState<AdminSettingsPayload | null>(null);
  const [currency, setCurrency] = useState("CNY");
  const [floorBps, setFloorBps] = useState("0");
  const [syncFx, setSyncFx] = useState(false);
  const [pmEnabled, setPmEnabled] = useState(false);
  const [pmEndpoint, setPmEndpoint] = useState("");
  const [pmSecret, setPmSecret] = useState("");
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");

  const load = useCallback(async () => {
    const sRes = await apiRequest<AdminSettingsPayload>("/api/v1/admin/settings");
    setData(sRes);
    setCurrency(sRes.settings?.base_currency || "CNY");
    setFloorBps(String(sRes.settings?.margin_floor_bps ?? 0));
    setSyncFx(Boolean(sRes.settings?.sync_fx));
    setPmEnabled(Boolean(sRes.paymux?.enabled));
    setPmEndpoint(sRes.paymux?.endpoint || "");
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  async function handleSave(e: FormEvent) {
    e.preventDefault();
    if (!data) return;
    setErrMsg("");
    setMsg("");
    try {
      await apiRequest("/api/v1/admin/settings", {
        method: "PUT",
        body: {
          commerce: {
            revision: data.settings.revision,
            base_currency: currency,
            margin_floor_bps: Number(floorBps ?? 0),
            sync_fx: syncFx,
          },
          paymux: {
            enabled: pmEnabled,
            endpoint: pmEndpoint.trim(),
            ...(pmSecret.trim() ? { secret: pmSecret.trim() } : {}),
          },
        },
      });
      setPmSecret("");
      setMsg(ta("commerceSavedMsg"));
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("commerceSaveFailed"));
    }
  }

  async function handleSyncFx() {
    setErrMsg("");
    setMsg("");
    try {
      await apiRequest("/api/v1/admin/fx/sync", { method: "POST" });
      setMsg(ta("fxRefreshedMsg"));
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("fxSyncFailed"));
    }
  }

  return (
    <div className="space-y-4">
      {msg ? (
        <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[14px] text-healthy">{msg}</div>
      ) : null}
      {errMsg ? (
        <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[14px] text-danger">{errMsg}</div>
      ) : null}

      <Panel className="p-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 className="text-[16px] font-semibold text-primary">{ta("commerceTitle")}</h2>
          <Button size="sm" variant="secondary" onClick={() => void handleSyncFx()}>
            <RefreshCw className="h-3.5 w-3.5" />
            <span>
              {ta("syncFxBtn")} ({adminEnumLabel(ta, data?.fx_status ?? "missing")}
              {data?.usd_cny ? ` · ${(data.usd_cny.rate_ppm / 1_000_000).toFixed(4)}` : ""})
            </span>
          </Button>
        </div>

        <form onSubmit={handleSave} className="mt-4 grid grid-cols-1 gap-3 md:grid-cols-3">
          <div className="flex flex-col gap-1.5">
            <label htmlFor="commerce-currency" className="text-[12px] font-medium text-secondary">{ta("baseCurrencyLabel")}</label>
            <select
              id="commerce-currency"
              value={currency}
              onChange={(e) => setCurrency(e.target.value)}
              className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
            >
              <option value="CNY">CNY</option>
              <option value="USD">USD</option>
            </select>
          </div>
          <Input label={ta("marginFloorLabel")} type="number" min="0" max="10000" value={floorBps} onChange={(e) => setFloorBps(e.target.value)} className="tabular-mono" />
          <label className="flex items-center gap-2 pt-5 text-[14px] text-secondary">
            <input type="checkbox" checked={syncFx} onChange={(e) => setSyncFx(e.target.checked)} />
            <span>{ta("syncFxCheckboxLabel")}</span>
          </label>
          <label className="flex items-center gap-2 text-[14px] text-secondary">
            <input type="checkbox" checked={pmEnabled} onChange={(e) => setPmEnabled(e.target.checked)} />
            <span>{ta("paymuxEnabledLabel")}</span>
          </label>
          <Input label={ta("paymuxEndpointLabel")} value={pmEndpoint} onChange={(e) => setPmEndpoint(e.target.value)} placeholder="https://paymux.internal" className="tabular-mono" containerClassName="md:col-span-2" />
          <Input label={data?.paymux?.has_secret ? `${ta("webhookSecretLabel")} (${ta("savedWord")}; ${ta("blankKeepsHint")})` : ta("webhookSecretLabel")} type="password" value={pmSecret} onChange={(e) => setPmSecret(e.target.value)} placeholder="whsec_..." containerClassName="md:col-span-3" />
          <div className="flex justify-end md:col-span-3">
            <Button type="submit" variant="primary">{ta("saveConfigBtn")}</Button>
          </div>
        </form>
        <div className="mt-4 border-t border-hairline pt-3 text-[14px] leading-5 text-secondary">
          {ta("settingsGuardrailsMoved")}
        </div>
      </Panel>
    </div>
  );
}
