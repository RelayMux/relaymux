import { lazy, Suspense, useCallback, useEffect, useMemo, useState } from "react";
import { SkeletonBar } from "@/components/ui";
import { I18nProvider } from "@/i18n";
import { getRuntimeBrand } from "@/lib/brand";
import { ThemeProvider } from "@/lib/theme";

const DocsApp = lazy(() => import("@/apps/docs/DocsApp"));
const PortalApp = lazy(() => import("@/apps/portal/PortalApp"));
const AdminApp = lazy(() => import("@/apps/admin/AdminApp"));

type Surface = "docs" | "portal" | "admin";

function resolveSurface(pathname: string): Surface {
  if (pathname.startsWith("/admin")) return "admin";
  if (pathname.startsWith("/portal")) return "portal";
  return "docs";
}

function SurfaceLoader() {
  return (
    <div className="flex min-h-screen flex-col gap-3 bg-canvas p-6">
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
    if (window.location.pathname !== nextPath) {
      window.history.pushState({}, "", nextPath);
      setPathname(nextPath);
      window.scrollTo({ top: 0 });
    }
  }, []);

  const surface = resolveSurface(pathname);

  return (
    <ThemeProvider>
      <I18nProvider>
        <Suspense fallback={<SurfaceLoader />}>
          {surface === "admin" ? (
            <AdminApp brand={brand} onNavigate={navigate} />
          ) : surface === "portal" ? (
            <PortalApp brand={brand} onNavigate={navigate} />
          ) : (
            <DocsApp brand={brand} onNavigate={navigate} />
          )}
        </Suspense>
      </I18nProvider>
    </ThemeProvider>
  );
}

export default App;
