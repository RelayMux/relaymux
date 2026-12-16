import { RefreshCw, Shield } from "lucide-react";
import { type FormEvent, useCallback, useEffect, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Input,
  Panel,
  PanelHeader,
  type ColumnDef,
} from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import type { AdminBrandConfig, AdminSettingsPayload, AuditLogEntry } from "./types";

export function SettingsBrandView({
  totpEnabled,
  onTotpChanged,
}: {
  totpEnabled: boolean;
  onTotpChanged: () => Promise<void>;
}) {
  const [data, setData] = useState<AdminSettingsPayload | null>(null);
  const [audits, setAudits] = useState<AuditLogEntry[]>([]);
  const [brands, setBrands] = useState<AdminBrandConfig[]>([]);

  const [currency, setCurrency] = useState("CNY");
  const [floorBps, setFloorBps] = useState("0");
  const [syncFx, setSyncFx] = useState(false);
  const [grMode, setGrMode] = useState("off");
  const [grPolicy, setGrPolicy] = useState("fail_open");
  const [pmEnabled, setPmEnabled] = useState(false);
  const [pmEndpoint, setPmEndpoint] = useState("");
  const [pmSecret, setPmSecret] = useState("");

  // TOTP state
  const [totpSecret, setTotpSecret] = useState("");
  const [totpUri, setTotpUri] = useState("");
  const [totpCode, setTotpCode] = useState("");

  // Multi-Host White-Label Brand editor state
  const [brandHost, setBrandHost] = useState("default");
  const [brandName, setBrandName] = useState("RelayMux");
  const [brandSubtitle, setBrandSubtitle] = useState("");
  const [brandDesc, setBrandDesc] = useState("");
  const [accentDark, setAccentDark] = useState("");
  const [accentLight, setAccentLight] = useState("");
  const [defaultTheme, setDefaultTheme] = useState<"dark" | "light">("dark");
  const [faviconUrl, setFaviconUrl] = useState("");
  const [apiBaseUrl, setApiBaseUrl] = useState("");
  const [commercialLicense, setCommercialLicense] = useState(false);

  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");

  const selectBrand = useCallback((b: AdminBrandConfig) => {
    setBrandHost(b.host);
    setBrandName(b.brandName);
    setBrandSubtitle(b.subtitle);
    setBrandDesc(b.description);
    setAccentDark(b.accentDark);
    setAccentLight(b.accentLight);
    setDefaultTheme(b.defaultTheme === "light" ? "light" : "dark");
    setFaviconUrl(b.faviconUrl || "");
    setApiBaseUrl(b.apiBaseUrl || "");
    setCommercialLicense(Boolean(b.commercialLicense));
  }, []);

  const load = useCallback(async () => {
    const [sRes, aRes, bRes] = await Promise.all([
      apiRequest<AdminSettingsPayload>("/api/v1/admin/settings"),
      apiRequest<{ data: AuditLogEntry[] }>("/api/v1/admin/audit-logs?limit=30"),
      apiRequest<{ data: AdminBrandConfig[] }>("/api/v1/admin/brands"),
    ]);
    setData(sRes);
    setCurrency(sRes.settings.base_currency || "CNY");
    setFloorBps(String(sRes.settings.margin_floor_bps));
    setSyncFx(sRes.settings.sync_fx);
    setGrMode(sRes.guardrails?.mode || "off");
    setGrPolicy(sRes.guardrails?.failure_policy || "fail_open");
    setPmEnabled(Boolean(sRes.paymux?.enabled));
    setPmEndpoint(sRes.paymux?.endpoint || "");
    setAudits(aRes.data ?? []);
    const list = bRes.data ?? [];
    setBrands(list);
    if (list.length > 0) {
      selectBrand(list[0]);
    }
  }, [selectBrand]);

  useEffect(() => {
    void load();
  }, [load]);

  async function handleSaveSettings(e: FormEvent) {
    e.preventDefault();
    if (!data) return;
    setErrMsg("");
    setMsg("");
    try {
      await apiRequest("/api/v1/admin/settings", {
        method: "PUT",
        body: {
          revision: data.settings.revision,
          base_currency: currency,
          margin_floor_bps: Number(floorBps || 0),
          sync_fx: syncFx,
          guardrails: { mode: grMode, failure_policy: grPolicy },
          paymux: {
            enabled: pmEnabled,
            endpoint: pmEndpoint.trim(),
            ...(pmSecret.trim() ? { secret: pmSecret.trim() } : {}),
          },
        },
      });
      setPmSecret("");
      setMsg("Commerce, guardrails, and payment settings saved.");
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to save settings");
    }
  }

  async function handleSyncFx() {
    setErrMsg("");
    setMsg("");
    try {
      await apiRequest("/api/v1/admin/fx/sync", { method: "POST" });
      setMsg("USD/CNY FX quote refreshed.");
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "FX sync failed");
    }
  }

  async function handleSetupTotp() {
    setErrMsg("");
    try {
      const res = await apiRequest<{ secret: string; otpauth_uri: string }>("/api/v1/admin/auth/totp/setup", {
        method: "POST",
      });
      setTotpSecret(res.secret);
      setTotpUri(res.otpauth_uri);
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "TOTP setup failed");
    }
  }

  async function handleToggleTotp(enable: boolean) {
    setErrMsg("");
    setMsg("");
    try {
      await apiRequest(`/api/v1/admin/auth/totp/${enable ? "enable" : "disable"}`, {
        method: "POST",
        body: { code: totpCode.trim() },
      });
      setTotpCode("");
      setTotpSecret("");
      setTotpUri("");
      setMsg(enable ? "Admin TOTP 2FA enabled." : "Admin TOTP 2FA disabled.");
      await onTotpChanged();
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "TOTP verification failed");
    }
  }

  async function handleSaveBrand(e: FormEvent) {
    e.preventDefault();
    setErrMsg("");
    setMsg("");
    try {
      await apiRequest("/api/v1/admin/brands", {
        method: "PUT",
        body: {
          host: brandHost.trim() || "default",
          brandName: brandName.trim(),
          subtitle: brandSubtitle.trim(),
          description: brandDesc.trim(),
          accentDark: accentDark.trim(),
          accentLight: accentLight.trim(),
          defaultTheme,
          faviconUrl: faviconUrl.trim(),
          apiBaseUrl: apiBaseUrl.trim(),
          commercialLicense,
        },
      });
      setMsg(`Brand "${brandHost}" saved.`);
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to save brand");
    }
  }

  const auditCols: ColumnDef<AuditLogEntry>[] = [
    { key: "action", header: "Action", mono: true, cell: (r) => <Badge tone="accent">{r.action}</Badge> },
    { key: "target", header: "Target", mono: true, cell: (r) => r.target },
    { key: "actor", header: "Actor", mono: true, cell: (r) => r.actor_user_id },
    { key: "time", header: "Time", mono: true, align: "right", cell: (r) => new Date(r.created_at).toLocaleString() },
  ];

  return (
    <div className="mx-auto max-w-[1320px] space-y-5 p-4 md:p-6">
      {msg ? <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[12px] text-healthy">{msg}</div> : null}
      {errMsg ? <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[12px] text-danger">{errMsg}</div> : null}

      <Panel className="p-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 className="text-[14px] font-medium text-primary">Commerce, FX, Guardrails & Paymux</h2>
          <Button size="sm" variant="secondary" onClick={() => void handleSyncFx()}>
            <RefreshCw className="h-3.5 w-3.5" />
            <span>
              Sync FX ({data?.fx_status ?? "missing"}
              {data?.usd_cny ? ` · ${(data.usd_cny.rate_ppm / 1_000_000).toFixed(4)}` : ""})
            </span>
          </Button>
        </div>

        <form onSubmit={handleSaveSettings} className="mt-4 grid grid-cols-1 gap-3 md:grid-cols-3">
          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-medium text-secondary">Base Currency</label>
            <select value={currency} onChange={(e) => setCurrency(e.target.value)} className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary">
              <option value="CNY">CNY</option>
              <option value="USD">USD</option>
            </select>
          </div>
          <Input label="Margin Floor (bps)" type="number" min="0" max="10000" value={floorBps} onChange={(e) => setFloorBps(e.target.value)} className="tabular-mono" />
          <label className="flex items-center gap-2 pt-5 text-[12px] text-secondary">
            <input type="checkbox" checked={syncFx} onChange={(e) => setSyncFx(e.target.checked)} />
            <span>Auto-poll bank FX every 6h</span>
          </label>

          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-medium text-secondary">Guardrails Mode</label>
            <select value={grMode} onChange={(e) => setGrMode(e.target.value)} className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary">
              <option value="off">off (default)</option>
              <option value="shadow">shadow</option>
              <option value="enforce">enforce</option>
            </select>
          </div>
          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-medium text-secondary">Guardrails Failure Policy</label>
            <select value={grPolicy} onChange={(e) => setGrPolicy(e.target.value)} className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary">
              <option value="fail_open">fail_open</option>
              <option value="fail_closed">fail_closed</option>
            </select>
          </div>
          <label className="flex items-center gap-2 pt-5 text-[12px] text-secondary">
            <input type="checkbox" checked={pmEnabled} onChange={(e) => setPmEnabled(e.target.checked)} />
            <span>Enable external paymux checkouts</span>
          </label>

          <Input label="Paymux Endpoint" value={pmEndpoint} onChange={(e) => setPmEndpoint(e.target.value)} placeholder="https://paymux.internal" className="tabular-mono" containerClassName="md:col-span-2" />
          <Input label={data?.paymux?.has_secret ? "Webhook Secret (saved; blank keeps)" : "Webhook Secret"} type="password" value={pmSecret} onChange={(e) => setPmSecret(e.target.value)} placeholder="whsec_..." />

          <div className="md:col-span-3 flex justify-end">
            <Button type="submit" variant="primary">Save Configuration</Button>
          </div>
        </form>
      </Panel>

      <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
        <Panel className="p-5">
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <Shield className="h-4 w-4 text-accent" />
              <h2 className="text-[14px] font-medium text-primary">Admin TOTP 2FA</h2>
            </div>
            <Badge tone={totpEnabled ? "healthy" : "neutral"}>{totpEnabled ? "Enabled" : "Disabled"}</Badge>
          </div>
          <div className="mt-3 space-y-3 text-[12px] text-secondary">
            {!totpEnabled && !totpSecret ? (
              <Button size="sm" variant="secondary" onClick={() => void handleSetupTotp()}>
                Generate Authenticator Secret
              </Button>
            ) : null}
            {totpSecret ? (
              <div className="space-y-2 rounded-control border border-hairline bg-canvas p-3 tabular-mono">
                <div className="text-primary">Secret: {totpSecret}</div>
                <div className="break-all text-[11px] text-tertiary">{totpUri}</div>
              </div>
            ) : null}
            {totpSecret || totpEnabled ? (
              <div className="flex items-end gap-2">
                <Input label="6-Digit Verification Code" value={totpCode} onChange={(e) => setTotpCode(e.target.value)} maxLength={6} placeholder="123456" className="tabular-mono" />
                <Button size="default" variant="primary" onClick={() => void handleToggleTotp(!totpEnabled)}>
                  {totpEnabled ? "Disable 2FA" : "Enable 2FA"}
                </Button>
              </div>
            ) : null}
          </div>
        </Panel>

        <Panel className="p-5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h2 className="text-[14px] font-medium text-primary">Multi-Host White-Label Brand (SSR)</h2>
            <div className="flex flex-wrap gap-1">
              {brands.map((b) => (
                <Button
                  key={b.host}
                  size="sm"
                  variant={b.host === brandHost ? "primary" : "secondary"}
                  onClick={() => selectBrand(b)}
                >
                  {b.host}
                </Button>
              ))}
            </div>
          </div>
          <form onSubmit={handleSaveBrand} className="mt-3 grid grid-cols-2 gap-3">
            <Input label="Host" value={brandHost} onChange={(e) => setBrandHost(e.target.value)} placeholder="default or api.brand.com" className="tabular-mono" />
            <Input label="Brand Name" value={brandName} onChange={(e) => setBrandName(e.target.value)} required />
            <Input label="Subtitle" value={brandSubtitle} onChange={(e) => setBrandSubtitle(e.target.value)} containerClassName="col-span-2" />
            <Input label="Description" value={brandDesc} onChange={(e) => setBrandDesc(e.target.value)} containerClassName="col-span-2" />
            <Input label="Accent Dark Token" value={accentDark} onChange={(e) => setAccentDark(e.target.value)} placeholder="Hex dark accent" className="tabular-mono" />
            <Input label="Accent Light Token" value={accentLight} onChange={(e) => setAccentLight(e.target.value)} placeholder="Hex light accent" className="tabular-mono" />
            <div className="flex flex-col gap-1.5">
              <label className="text-[12px] font-medium text-secondary">Default Theme</label>
              <select value={defaultTheme} onChange={(e) => setDefaultTheme(e.target.value as "dark" | "light")} className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary">
                <option value="dark">dark</option>
                <option value="light">light</option>
              </select>
            </div>
            <Input label="API Base URL" value={apiBaseUrl} onChange={(e) => setApiBaseUrl(e.target.value)} placeholder="https://api.brand.com/v1" className="tabular-mono" />
            <Input label="Favicon URL" value={faviconUrl} onChange={(e) => setFaviconUrl(e.target.value)} placeholder="https://brand.com/favicon.svg" className="tabular-mono" containerClassName="col-span-2" />
            <div className="col-span-2 flex items-center justify-between gap-2">
              <label className="flex items-center gap-2 text-[12px] text-secondary">
                <input type="checkbox" checked={commercialLicense} onChange={(e) => setCommercialLicense(e.target.checked)} />
                <span>Commercial license (hide AGPL attribution)</span>
              </label>
              <Button type="submit" variant="secondary">Save Brand</Button>
            </div>
          </form>
        </Panel>
      </div>

      <Panel>
        <PanelHeader title="Recent Admin Audit Logs" />
        <div className="p-3">
          <DataTable columns={auditCols} rows={audits} rowKey={(r) => r.id} emptyMessage="No audit entries yet." className="border-0" />
        </div>
      </Panel>
    </div>
  );
}
