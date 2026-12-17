import { type FormEvent, useCallback, useEffect, useState } from "react";
import { Badge, Button, Input, Panel, PanelHeader } from "@/components/ui";
import { Checkbox, Select, SelectOption } from "@/components/ui/form-controls";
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

  const normalizedHost = brandHost.trim() || "default";
  const customHost = normalizedHost !== "default";
  const previewAccent = customHost
    ? (defaultTheme === "light" ? accentLight.trim() : accentDark.trim())
    : "";
  const darkAccentOverride = customHost ? accentDark.trim() : "";
  const lightAccentOverride = customHost ? accentLight.trim() : "";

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

      <div className="grid grid-cols-1 gap-6 xl:grid-cols-[minmax(0,1.5fr)_minmax(0,1fr)]">
        <Panel>
          <PanelHeader title={ta("brandTitle")} />
          <form
            onSubmit={handleSaveBrand}
            className="grid grid-cols-1 gap-4 p-4 sm:grid-cols-2 md:p-5"
          >
            {brands.length > 0 ? (
              <div className="flex flex-wrap gap-1.5 sm:col-span-2">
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
            ) : null}
            <Input
              id="brand-host"
              label={ta("brandHostLabel")}
              value={brandHost}
              onChange={(e) => setBrandHost(e.target.value)}
              placeholder={ta("brandHostPlaceholder")}
              className="tabular-mono"
            />
            <Input
              id="brand-name"
              label={ta("brandNameLabel")}
              value={brandName}
              onChange={(e) => setBrandName(e.target.value)}
              required
            />
            <Input
              id="brand-subtitle"
              label={ta("brandSubtitleLabel")}
              value={brandSubtitle}
              onChange={(e) => setBrandSubtitle(e.target.value)}
              containerClassName="sm:col-span-2"
            />
            <Input
              id="brand-description"
              label={ta("brandDescLabel")}
              value={brandDesc}
              onChange={(e) => setBrandDesc(e.target.value)}
              containerClassName="sm:col-span-2"
            />
            <Input
              id="brand-accent-dark"
              label={ta("brandAccentDarkLabel")}
              value={accentDark}
              onChange={(e) => setAccentDark(e.target.value)}
              placeholder={ta("brandAccentDarkPlaceholder")}
              className="tabular-mono"
            />
            <Input
              id="brand-accent-light"
              label={ta("brandAccentLightLabel")}
              value={accentLight}
              onChange={(e) => setAccentLight(e.target.value)}
              placeholder={ta("brandAccentLightPlaceholder")}
              className="tabular-mono"
            />
            <Select
              id="brand-default-theme"
              label={ta("brandDefaultThemeLabel")}
              value={defaultTheme}
              onChange={(value) => setDefaultTheme(value as "dark" | "light")}
            >
              <SelectOption value="dark">{ta("brandThemeDark")}</SelectOption>
              <SelectOption value="light">{ta("brandThemeLight")}</SelectOption>
            </Select>
            <Input
              id="brand-api-base-url"
              label={ta("brandApiBaseUrlLabel")}
              value={apiBaseUrl}
              onChange={(e) => setApiBaseUrl(e.target.value)}
              placeholder="https://api.brand.com/v1"
              className="tabular-mono"
            />
            <Input
              id="brand-favicon-url"
              label={ta("brandFaviconUrlLabel")}
              value={faviconUrl}
              onChange={(e) => setFaviconUrl(e.target.value)}
              placeholder="https://brand.com/favicon.svg"
              className="tabular-mono"
              containerClassName="sm:col-span-2"
            />
            <div className="flex flex-wrap items-center justify-between gap-3 border-t border-arco-border-2 pt-4 sm:col-span-2">
              <Checkbox
                checked={commercialLicense}
                onChange={(e) => setCommercialLicense(e.target.checked)}
              >
                {ta("brandCommercialLabel")}
              </Checkbox>
              <Button type="submit" variant="primary">
                {ta("saveBrandBtn")}
              </Button>
            </div>
          </form>
        </Panel>

        <Panel data-testid="brand-preview">
          <PanelHeader title={ta("brandPreviewTitle")} subtitle={ta("brandPreviewSubtitle")} />
          <div className="p-4 md:p-5">
            <div className="rounded-arco-large bg-arco-fill-1 p-5">
              <div className="flex items-center justify-between gap-2 border-b border-arco-border-2 pb-3">
                <div className="flex min-w-0 items-center gap-2">
                  <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-arco-medium border border-arco-primary-light-3 bg-arco-primary-light-1 text-[12px] font-semibold text-arco-primary-6 tabular-mono">
                    {(brandName.trim() || "RM").slice(0, 2).toUpperCase()}
                  </span>
                  <div className="min-w-0">
                    <div className="truncate text-[14px] font-semibold text-arco-text-1">
                      {brandName.trim() || ta("brandNameLabel")}
                    </div>
                    <div className="truncate text-[12px] text-arco-text-3">
                      {brandSubtitle.trim() || ta("brandSubtitlePreview")}
                    </div>
                  </div>
                </div>
                <Badge tone="accent">
                  {defaultTheme === "dark" ? ta("brandThemeDark") : ta("brandThemeLight")}
                </Badge>
              </div>
              <p className="mt-3 text-[14px] leading-5 text-arco-text-2">
                {brandDesc.trim() || ta("brandDescPreview")}
              </p>
              <div className="mt-3 flex flex-wrap items-center gap-2">
                <span
                  className="inline-flex h-8 items-center rounded-arco-medium bg-arco-primary-6 px-2.5 text-[12px] font-medium text-arco-white"
                  style={{ backgroundColor: previewAccent || undefined }}
                >
                  {ta("brandPrimaryAction")}
                </span>
                <span className="truncate text-[12px] text-arco-text-3 tabular-mono">
                  {apiBaseUrl.trim() || "https://api.example.com/v1"}
                </span>
              </div>
              <div className="mt-3 flex items-center gap-2 border-t border-arco-border-2 pt-3">
                <span
                  className="h-4 w-4 rounded-arco-medium border border-arco-border-2 bg-arco-primary-6"
                  style={{ backgroundColor: darkAccentOverride || undefined }}
                />
                <span className="text-[12px] text-arco-text-2">{ta("brandDarkAccent")}</span>
                <span
                  className="ml-2 h-4 w-4 rounded-arco-medium border border-arco-border-2 bg-arco-primary-6"
                  style={{ backgroundColor: lightAccentOverride || undefined }}
                />
                <span className="text-[12px] text-arco-text-2">{ta("brandLightAccent")}</span>
              </div>
            </div>
          </div>
        </Panel>
      </div>
    </div>
  );
}
