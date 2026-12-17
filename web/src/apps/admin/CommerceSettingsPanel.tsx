import { RefreshCw } from "lucide-react";
import { type FormEvent, useCallback, useEffect, useState } from "react";
import { Button, Input, Panel, PanelHeader } from "@/components/ui";
import { Checkbox, Select, SelectOption } from "@/components/ui/form-controls";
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
        <div
          role="status"
          aria-live="polite"
          className="rounded-arco-medium bg-arco-success-light-1 px-3 py-2 text-[14px] text-arco-success-6"
        >
          {msg}
        </div>
      ) : null}
      {errMsg ? (
        <div
          role="alert"
          className="rounded-arco-medium bg-arco-danger-light-1 px-3 py-2 text-[14px] text-arco-danger-6"
        >
          {errMsg}
        </div>
      ) : null}

      <Panel>
        <PanelHeader
          title={ta("commerceTitle")}
          action={
            <Button size="sm" variant="secondary" onClick={() => void handleSyncFx()}>
              <RefreshCw className="h-3.5 w-3.5" aria-hidden="true" />
              <span>
                {ta("syncFxBtn")} ({adminEnumLabel(ta, data?.fx_status ?? "missing")}
                {data?.usd_cny ? ` · ${(data.usd_cny.rate_ppm / 1_000_000).toFixed(4)}` : ""})
              </span>
            </Button>
          }
        />
        <div className="p-4 md:p-5">
          <form onSubmit={handleSave} className="grid grid-cols-1 gap-4 md:grid-cols-3">
            <Select
              id="commerce-currency"
              label={ta("baseCurrencyLabel")}
              value={currency}
              onChange={setCurrency}
            >
              <SelectOption value="CNY">CNY</SelectOption>
              <SelectOption value="USD">USD</SelectOption>
            </Select>
            <Input
              id="commerce-margin-floor"
              label={ta("marginFloorLabel")}
              type="number"
              min="0"
              max="10000"
              value={floorBps}
              onChange={(e) => setFloorBps(e.target.value)}
              className="tabular-mono"
            />
            <div className="flex items-end pb-1.5">
              <Checkbox checked={syncFx} onChange={(e) => setSyncFx(e.target.checked)}>
                {ta("syncFxCheckboxLabel")}
              </Checkbox>
            </div>
            <div className="flex items-end pb-1.5">
              <Checkbox checked={pmEnabled} onChange={(e) => setPmEnabled(e.target.checked)}>
                {ta("paymuxEnabledLabel")}
              </Checkbox>
            </div>
            <Input
              id="commerce-paymux-endpoint"
              label={ta("paymuxEndpointLabel")}
              value={pmEndpoint}
              onChange={(e) => setPmEndpoint(e.target.value)}
              placeholder="https://paymux.internal"
              className="tabular-mono"
              containerClassName="md:col-span-2"
            />
            <Input
              id="commerce-paymux-secret"
              label={
                data?.paymux?.has_secret
                  ? `${ta("webhookSecretLabel")} (${ta("savedWord")}; ${ta("blankKeepsHint")})`
                  : ta("webhookSecretLabel")
              }
              type="password"
              value={pmSecret}
              onChange={(e) => setPmSecret(e.target.value)}
              placeholder="whsec_..."
              containerClassName="md:col-span-3"
            />
            <div className="flex justify-end md:col-span-3">
              <Button type="submit" variant="primary">
                {ta("saveConfigBtn")}
              </Button>
            </div>
          </form>
          <div className="mt-4 border-t border-arco-border-2 pt-3 text-[14px] leading-5 text-arco-text-2">
            {ta("settingsGuardrailsMoved")}
          </div>
        </div>
      </Panel>
    </div>
  );
}
