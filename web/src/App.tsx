import { lazy, Suspense, useCallback, useEffect, useLayoutEffect, useState } from "react";
import { SkeletonBar, ToastProvider } from "@/components/ui";
import { I18nProvider } from "@/i18n";
import { BRAND_UPDATED_EVENT, getRuntimeBrand, type BrandConfig } from "@/lib/brand";
import { resolveSurface } from "@/lib/router";
import { ThemeProvider } from "@/lib/theme";

const DocsApp = lazy(() => import("@/apps/docs/DocsApp"));
const PortalApp = lazy(() => import("@/apps/portal/PortalApp"));
const AdminApp = lazy(() => import("@/apps/admin/AdminApp"));
const SetupWizard = lazy(() => import("@/apps/setup/SetupWizard"));

function readLocation() {
  const pathname = typeof window === "undefined" ? "/docs" : window.location.pathname;
  const surface = resolveSurface(pathname);
  const setupToken = surface === "setup" ? new URLSearchParams(window.location.search).get("token") ?? "" : "";
  return { pathname, surface, setupToken };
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
  const { pathname, surface, setupToken } = location;

  useEffect(() => {
    const onBrandUpdated = () => setBrand(getRuntimeBrand());
    window.addEventListener(BRAND_UPDATED_EVENT, onBrandUpdated);
    return () => window.removeEventListener(BRAND_UPDATED_EVENT, onBrandUpdated);
  }, []);

  useLayoutEffect(() => {
    const onPopState = () => setLocation(readLocation());
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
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
    const target = new URL(nextPath, window.location.origin);
    if (!nextPath.includes("?")) {
      target.search = window.location.search;
    }
    const current = window.location.pathname + window.location.search;
    if (current !== target.pathname + target.search) {
      const next = `${target.pathname}${target.search}${target.hash}`;
      if (replace) window.history.replaceState({}, "", next);
      else window.history.pushState({}, "", next);
      setLocation(readLocation());
      window.scrollTo({ top: 0 });
    }
  }, []);

  return (
    <ThemeProvider>
      <I18nProvider>
        <ToastProvider>
          <Suspense fallback={<SurfaceLoader />}>
            {surface === "admin" ? (
              <AdminApp brand={brand} pathname={pathname} onNavigate={navigate} />
            ) : surface === "portal" ? (
              <PortalApp brand={brand} pathname={pathname} onNavigate={navigate} />
            ) : surface === "setup" ? (
              <SetupWizard brandName={brand.brandName} initialToken={setupToken} onNavigate={navigate} />
            ) : (
              <DocsApp brand={brand} pathname={pathname} onNavigate={navigate} />
            )}
          </Suspense>
        </ToastProvider>
      </I18nProvider>
    </ThemeProvider>
  );
}

export default App;
