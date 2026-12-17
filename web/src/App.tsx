import { lazy, Suspense, useCallback, useEffect, useMemo, useState } from "react";
import { SkeletonBar, ToastProvider } from "@/components/ui";
import { ArcoProvider } from "@/components/ui/arco-provider";
import { I18nProvider } from "@/i18n";
import { getRuntimeBrand } from "@/lib/brand";
import { resolveSurface } from "@/lib/router";
import { ThemeProvider } from "@/lib/theme";

const DocsApp = lazy(() => import("@/apps/docs/DocsApp"));
const PortalApp = lazy(() => import("@/apps/portal/PortalApp"));
const AdminApp = lazy(() => import("@/apps/admin/AdminApp"));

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
  const brand = useMemo(() => getRuntimeBrand(), []);
  const [pathname, setPathname] = useState<string>(() =>
    typeof window !== "undefined" ? window.location.pathname : "/docs",
  );

  useEffect(() => {
    const onPopState = () => setPathname(window.location.pathname);
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, []);

  const navigate = useCallback((nextPath: string) => {
    const target = new URL(nextPath, window.location.origin);
    if (!nextPath.includes("?")) {
      target.search = window.location.search;
    }
    const current = window.location.pathname + window.location.search;
    if (current !== target.pathname + target.search) {
      window.history.pushState({}, "", `${target.pathname}${target.search}${target.hash}`);
      setPathname(target.pathname);
      window.scrollTo({ top: 0 });
    }
  }, []);

  const surface = resolveSurface(pathname);

  return (
    <ThemeProvider>
      <I18nProvider>
        <ArcoProvider>
          <ToastProvider>
            <Suspense fallback={<SurfaceLoader />}>
              {surface === "admin" ? (
                <AdminApp brand={brand} pathname={pathname} onNavigate={navigate} />
              ) : surface === "portal" ? (
                <PortalApp brand={brand} pathname={pathname} onNavigate={navigate} />
              ) : (
                <DocsApp brand={brand} pathname={pathname} onNavigate={navigate} />
              )}
            </Suspense>
          </ToastProvider>
        </ArcoProvider>
      </I18nProvider>
    </ThemeProvider>
  );
}

export default App;
