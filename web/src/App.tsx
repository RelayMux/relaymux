import { lazy, Suspense, useCallback, useEffect, useLayoutEffect, useState } from "react";
import { SkeletonBar, ToastProvider } from "@/components/ui";
import { I18nProvider } from "@/i18n";
import { BRAND_UPDATED_EVENT, getRuntimeBrand, type BrandConfig } from "@/lib/brand";
import { navigateToAnchor, resolveSurface } from "@/lib/router";
import { ThemeProvider } from "@/lib/theme";
import { DisplayCurrencyProvider } from "@/lib/display-currency";

const DocsApp = lazy(() => import("@/apps/docs/DocsApp"));
const PortalApp = lazy(() => import("@/apps/portal/PortalApp"));
const AdminApp = lazy(() => import("@/apps/admin/AdminApp"));
const SetupWizard = lazy(() => import("@/apps/setup/SetupWizard"));

function readLocation() {
  const { pathname = "/", search = "", hash = "" } = typeof window === "undefined" ? {} : window.location;
  const surface = resolveSurface(pathname);
  const setupToken = surface === "setup" ? new URLSearchParams(search).get("token") ?? "" : "";
  return { pathname, search, hash, surface, setupToken };
}

function SurfaceLoader() {
  return (
    <div className="flex min-h-screen flex-col gap-3 p-6">
      <SkeletonBar className="h-8 w-48" />
      <SkeletonBar className="h-32 w-full" />
      <SkeletonBar className="h-64 w-full" />
    </div>
  );
}

export function App() {
  const [brand, setBrand] = useState<BrandConfig>(() => getRuntimeBrand());
  const [location, setLocation] = useState(readLocation);
  const { pathname, search, hash, surface, setupToken } = location;

  useEffect(() => {
    const onBrandUpdated = () => setBrand(getRuntimeBrand());
    window.addEventListener(BRAND_UPDATED_EVENT, onBrandUpdated);
    return () => window.removeEventListener(BRAND_UPDATED_EVENT, onBrandUpdated);
  }, []);

  useLayoutEffect(() => {
    const onPopState = () => setLocation(readLocation());
    window.addEventListener("popstate", onPopState);
    window.addEventListener("hashchange", onPopState);
    return () => {
      window.removeEventListener("popstate", onPopState);
      window.removeEventListener("hashchange", onPopState);
    };
  }, []);

  useLayoutEffect(() => {
    if (location.surface !== "setup") return;
    const url = new URL(window.location.href);
    if (url.searchParams.has("token")) {
      url.searchParams.delete("token");
      window.history.replaceState(window.history.state, "", url);
    }
  }, [location]);

  const navigate = useCallback((nextPath: string, replace = false) => {
    const current = new URL(window.location.href);
    const target = new URL(nextPath, current);
    if (target.origin !== current.origin) return;
    if (!nextPath.split("#", 1)[0].includes("?")) {
      const theme = current.searchParams.get("theme");
      if (theme === "light" || theme === "dark") target.searchParams.set("theme", theme);
    }
    if (!target.search) target.search = "";
    if (current.href !== target.href) {
      if (replace) window.history.replaceState({}, "", target);
      else window.history.pushState({}, "", target);
      setLocation(readLocation());
    }
    if (current.pathname !== target.pathname && !target.hash) window.scrollTo({ top: 0 });
    if (current.href === target.href && target.hash) navigateToAnchor(target.hash);
  }, []);

  return (
    <ThemeProvider>
      <I18nProvider>
        <DisplayCurrencyProvider surface={surface}>
        <ToastProvider>
          <Suspense fallback={<SurfaceLoader />}>
            {surface === "admin" ? (
              <AdminApp brand={brand} pathname={pathname} onNavigate={navigate} />
            ) : surface === "portal" ? (
              <PortalApp brand={brand} pathname={pathname} onNavigate={navigate} />
            ) : surface === "setup" ? (
              <SetupWizard brandName={brand.brandName} initialToken={setupToken} onNavigate={navigate} />
            ) : (
              <DocsApp brand={brand} pathname={pathname} search={search} hash={hash} onNavigate={navigate} />
            )}
          </Suspense>
        </ToastProvider>
        </DisplayCurrencyProvider>
      </I18nProvider>
    </ThemeProvider>
  );
}

export default App;
