export type Surface = "docs" | "portal" | "admin" | "setup";

export function resolveSurface(pathname: string): Surface {
  if (pathname.startsWith("/admin")) return "admin";
  if (pathname.startsWith("/portal")) return "portal";
  const path = normalizePath(pathname);
  if (path === "/setup" || path.startsWith("/setup/")) return "setup";
  return "docs";
}

function normalizePath(pathname: string): string {
  const path = (pathname || "/").split("?")[0].split("#")[0];
  return path.startsWith("/") ? path : `/${path}`;
}

export function resolveSubSection(
  pathname: string,
  surface: Surface,
  validIds: readonly string[],
  fallback: string,
): string {
  const path = normalizePath(pathname);
  const prefix = `/${surface}`;
  if (path !== prefix && !path.startsWith(`${prefix}/`)) {
    return fallback;
  }
  const rest = path.slice(prefix.length).replace(/^\/+/, "");
  const first = rest.split("/")[0] ?? "";
  return validIds.includes(first) ? first : fallback;
}

export function resolveNestedTab(
  pathname: string,
  basePath: string,
  validTabs: readonly string[],
  fallback: string,
): string {
  const path = normalizePath(pathname);
  const prefix = basePath.replace(/\/+$/, "");
  if (path !== prefix && !path.startsWith(`${prefix}/`)) {
    return fallback;
  }
  const rest = path.slice(prefix.length).replace(/^\/+/, "");
  const first = rest.split("/")[0] ?? "";
  return validTabs.includes(first) ? first : fallback;
}

export function buildSurfacePath(
  surface: Surface,
  section: string,
  defaultSection: string,
): string {
  const clean = section.trim().replace(/^\/+/, "");
  const base =
    clean === "" || clean === defaultSection ? `/${surface}` : `/${surface}/${clean}`;
  const search = typeof window !== "undefined" ? window.location.search : "";
  return `${base}${search}`;
}
