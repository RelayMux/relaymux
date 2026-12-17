import { type FormEvent, useCallback, useEffect, useState } from "react";
import { Badge, Button, Input, Panel } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { useAdminText } from "./i18n";
import type { AdminBrandConfig } from "./types";

export function BrandSettingsPanel() {
  const ta = useAdminText();
  const [brands, setBrands] = useState<AdminBrandConfig[]>([]);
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
    setBrandSubtitle(b.subtitle || "");
    setBrandDesc(b.description || "");
    setAccentDark(b.accentDark || "");
    setAccentLight(b.accentLight || "");
    setDefaultTheme(b.defaultTheme === "light" ? "light" : "dark");
    setFaviconUrl(b.faviconUrl || "");
    setApiBaseUrl(b.apiBaseUrl || "");
    setCommercialLicense(Boolean(b.commercialLicense));
  }, []);

  const loadBrands = useCallback(
    async (selectHost?: string) => {
      const bRes = await apiRequest<{ data: AdminBrandConfig[] }>("/api/v1/admin/brands");
      const list = bRes.data ?? [];
      setBrands(list);
      const target = (selectHost ? list.find((b) => b.host === selectHost) : undefined) ?? list[0];
      if (target) selectBrand(target);
    },
    [selectBrand],
  );

  useEffect(() => {
    void loadBrands();
  }, [loadBrands]);

  async function handleSaveBrand(e: FormEvent) {
    e.preventDefault();
    setErrMsg("");
    setMsg("");
    try {
      const host = brandHost.trim() || "default";
      await apiRequest("/api/v1/admin/brands", {
        method: "PUT",
        body: {
          host,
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
      setMsg(ta("brandSavedMsg").replace("{host}", host));
      await loadBrands(host);
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("brandSaveFailed"));
    }
  }

  const previewAccent = defaultTheme === "light" ? accentLight.trim() : accentDark.trim();

  return (
    <div className="space-y-4">
      {msg ? (
        <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[14px] text-healthy">{msg}</div>
      ) : null}
      {errMsg ? (
        <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[14px] text-danger">{errMsg}</div>
      ) : null}

      <div className="grid grid-cols-1 gap-6 xl:grid-cols-[minmax(0,1.5fr)_minmax(0,1fr)]">
        <Panel className="p-5 md:p-6">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h2 className="text-[16px] font-semibold text-primary">{ta("brandTitle")}</h2>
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
          <form onSubmit={handleSaveBrand} className="mt-4 grid grid-cols-2 gap-3">
            <Input label={ta("brandHostLabel")} value={brandHost} onChange={(e) => setBrandHost(e.target.value)} placeholder={ta("brandHostPlaceholder")} className="tabular-mono" />
            <Input label={ta("brandNameLabel")} value={brandName} onChange={(e) => setBrandName(e.target.value)} required />
            <Input label={ta("brandSubtitleLabel")} value={brandSubtitle} onChange={(e) => setBrandSubtitle(e.target.value)} containerClassName="col-span-2" />
            <Input label={ta("brandDescLabel")} value={brandDesc} onChange={(e) => setBrandDesc(e.target.value)} containerClassName="col-span-2" />
            <Input label={ta("brandAccentDarkLabel")} value={accentDark} onChange={(e) => setAccentDark(e.target.value)} placeholder={ta("brandAccentDarkPlaceholder")} className="tabular-mono" />
            <Input label={ta("brandAccentLightLabel")} value={accentLight} onChange={(e) => setAccentLight(e.target.value)} placeholder={ta("brandAccentLightPlaceholder")} className="tabular-mono" />
            <div className="flex flex-col gap-1.5">
              <label htmlFor="brand-default-theme" className="text-[12px] font-medium text-secondary">{ta("brandDefaultThemeLabel")}</label>
              <select
                id="brand-default-theme"
                value={defaultTheme}
                onChange={(e) => setDefaultTheme(e.target.value as "dark" | "light")}
                className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
              >
                <option value="dark">{ta("brandThemeDark")}</option>
                <option value="light">{ta("brandThemeLight")}</option>
              </select>
            </div>
            <Input label={ta("brandApiBaseUrlLabel")} value={apiBaseUrl} onChange={(e) => setApiBaseUrl(e.target.value)} placeholder="https://api.brand.com/v1" className="tabular-mono" />
            <Input label={ta("brandFaviconUrlLabel")} value={faviconUrl} onChange={(e) => setFaviconUrl(e.target.value)} placeholder="https://brand.com/favicon.svg" className="tabular-mono" containerClassName="col-span-2" />
            <div className="col-span-2 flex flex-wrap items-center justify-between gap-2">
              <label className="flex items-center gap-2 text-[14px] text-secondary">
                <input type="checkbox" checked={commercialLicense} onChange={(e) => setCommercialLicense(e.target.checked)} />
                <span>{ta("brandCommercialLabel")}</span>
              </label>
              <Button type="submit" variant="secondary">{ta("saveBrandBtn")}</Button>
            </div>
          </form>
        </Panel>

        <Panel className="p-5 md:p-6" data-testid="brand-preview">
          <h2 className="text-[16px] font-semibold text-primary">{ta("brandPreviewTitle")}</h2>
          <p className="mt-1 text-[14px] leading-5 text-secondary">{ta("brandPreviewSubtitle")}</p>
          <div className="mt-4 rounded-panel border border-hairline bg-canvas p-5">
            <div className="flex items-center justify-between gap-2 border-b border-hairline pb-3">
              <div className="flex min-w-0 items-center gap-2">
                <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-control border border-accent-border bg-accent-subtle text-[12px] font-semibold text-accent tabular-mono">
                  {(brandName.trim() || "RM").slice(0, 2).toUpperCase()}
                </span>
                <div className="min-w-0">
                  <div className="truncate text-[14px] font-semibold text-primary">
                    {brandName.trim() || ta("brandNameLabel")}
                  </div>
                  <div className="truncate text-[12px] text-tertiary">
                    {brandSubtitle.trim() || ta("brandSubtitlePreview")}
                  </div>
                </div>
              </div>
              <Badge tone="accent">{defaultTheme === "dark" ? ta("brandThemeDark") : ta("brandThemeLight")}</Badge>
            </div>
            <p className="mt-3 text-[14px] leading-5 text-secondary">
              {brandDesc.trim() || ta("brandDescPreview")}
            </p>
            <div className="mt-3 flex flex-wrap items-center gap-2">
              <span
                className="inline-flex h-8 items-center rounded-control border border-transparent bg-accent px-2.5 text-[12px] font-medium text-on-accent"
                style={{ backgroundColor: previewAccent || undefined }}
              >
                {ta("brandPrimaryAction")}
              </span>
              <span className="truncate text-[12px] text-tertiary tabular-mono">
                {apiBaseUrl.trim() || "https://api.example.com/v1"}
              </span>
            </div>
            <div className="mt-3 flex items-center gap-2 border-t border-hairline pt-3">
              <span
                className="h-4 w-4 rounded-control border border-hairline bg-accent"
                style={{ backgroundColor: accentDark.trim() || undefined }}
              />
              <span className="text-[12px] text-secondary">{ta("brandDarkAccent")}</span>
              <span
                className="ml-2 h-4 w-4 rounded-control border border-hairline bg-accent"
                style={{ backgroundColor: accentLight.trim() || undefined }}
              />
              <span className="text-[12px] text-secondary">{ta("brandLightAccent")}</span>
            </div>
          </div>
        </Panel>
      </div>
    </div>
  );
}
