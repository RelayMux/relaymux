import { type FormEvent, useCallback, useEffect, useState } from "react";
import { Badge, Button, Input, Panel } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import type { AdminBrandConfig } from "./types";

export function BrandSettingsPanel() {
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
      setMsg(`Brand "${host}" saved.`);
      await loadBrands(host);
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : "Failed to save brand");
    }
  }

  const previewAccent = defaultTheme === "light" ? accentLight.trim() : accentDark.trim();

  return (
    <div className="space-y-4">
      {msg ? (
        <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[12px] text-healthy">{msg}</div>
      ) : null}
      {errMsg ? (
        <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[12px] text-danger">{errMsg}</div>
      ) : null}

      <div className="grid grid-cols-1 gap-5 xl:grid-cols-[minmax(0,1.5fr)_minmax(0,1fr)]">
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
              <label htmlFor="brand-default-theme" className="text-[12px] font-medium text-secondary">Default Theme</label>
              <select
                id="brand-default-theme"
                value={defaultTheme}
                onChange={(e) => setDefaultTheme(e.target.value as "dark" | "light")}
                className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary"
              >
                <option value="dark">dark</option>
                <option value="light">light</option>
              </select>
            </div>
            <Input label="API Base URL" value={apiBaseUrl} onChange={(e) => setApiBaseUrl(e.target.value)} placeholder="https://api.brand.com/v1" className="tabular-mono" />
            <Input label="Favicon URL" value={faviconUrl} onChange={(e) => setFaviconUrl(e.target.value)} placeholder="https://brand.com/favicon.svg" className="tabular-mono" containerClassName="col-span-2" />
            <div className="col-span-2 flex flex-wrap items-center justify-between gap-2">
              <label className="flex items-center gap-2 text-[12px] text-secondary">
                <input type="checkbox" checked={commercialLicense} onChange={(e) => setCommercialLicense(e.target.checked)} />
                <span>Commercial license (hide AGPL attribution)</span>
              </label>
              <Button type="submit" variant="secondary">Save Brand</Button>
            </div>
          </form>
        </Panel>

        <Panel className="p-5" data-testid="brand-preview">
          <h2 className="text-[14px] font-medium text-primary">Live Brand Preview</h2>
          <p className="mt-0.5 text-[12px] text-secondary">Simulated surface using the current form values.</p>
          <div className="mt-4 rounded-panel border border-hairline bg-canvas p-4">
            <div className="flex items-center justify-between gap-2 border-b border-hairline pb-3">
              <div className="flex min-w-0 items-center gap-2">
                <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-control border border-accent-border bg-accent-subtle text-[12px] font-semibold text-accent tabular-mono">
                  {(brandName.trim() || "RM").slice(0, 2).toUpperCase()}
                </span>
                <div className="min-w-0">
                  <div className="truncate text-[13px] font-semibold tracking-[-0.01em] text-primary">
                    {brandName.trim() || "Brand Name"}
                  </div>
                  <div className="truncate text-[11px] text-tertiary">
                    {brandSubtitle.trim() || "Subtitle preview"}
                  </div>
                </div>
              </div>
              <Badge tone="accent">{defaultTheme}</Badge>
            </div>
            <p className="mt-3 text-[12px] text-secondary">
              {brandDesc.trim() || "Brand description preview for the console and documentation surfaces."}
            </p>
            <div className="mt-3 flex flex-wrap items-center gap-2">
              <span
                className="inline-flex h-7 items-center rounded-control border border-transparent bg-accent px-2.5 text-[12px] font-medium text-on-accent"
                style={{ backgroundColor: previewAccent || undefined }}
              >
                Primary Action
              </span>
              <span className="truncate text-[11px] text-tertiary tabular-mono">
                {apiBaseUrl.trim() || "https://api.example.com/v1"}
              </span>
            </div>
            <div className="mt-3 flex items-center gap-2 border-t border-hairline pt-3">
              <span
                className="h-4 w-4 rounded-control border border-hairline bg-accent"
                style={{ backgroundColor: accentDark.trim() || undefined }}
              />
              <span className="text-[11px] text-secondary">Dark Accent</span>
              <span
                className="ml-2 h-4 w-4 rounded-control border border-hairline bg-accent"
                style={{ backgroundColor: accentLight.trim() || undefined }}
              />
              <span className="text-[11px] text-secondary">Light Accent</span>
            </div>
          </div>
        </Panel>
      </div>
    </div>
  );
}
