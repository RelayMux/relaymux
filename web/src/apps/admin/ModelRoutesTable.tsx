import { Pencil, Trash2 } from "lucide-react";
import { Badge, Button, DataTable, ModelVendorIcon, StatusDot, Switch, type ColumnDef } from "@/components/ui";
import type { AdminMessageKey } from "./i18n";
import { routeOwnership } from "./computeOwnership";
import { ProviderOwnershipBadge } from "./ProviderOwnershipBadge";
import type { AdminRouteWithProvider, ProviderOwnership, RouteMarginInfo } from "./types";

interface RouteRow {
  id: string;
  rawRoute: AdminRouteWithProvider["route"];
  priority: string;
  weight: string;
  providerName: string;
  owner: ProviderOwnership;
  upstreamModel: string;
  zone: string;
  marginStatus: string;
  override: boolean;
  health: "healthy" | "warning" | "danger";
}

export function ModelRoutesTable({
  ta,
  routes,
  margins,
  pendingRouteIds,
  onToggleRoute,
  onEditRoute,
  onDeleteRoute,
}: {
  ta: (key: AdminMessageKey) => string;
  routes: AdminRouteWithProvider[];
  margins: Record<string, RouteMarginInfo>;
  pendingRouteIds: ReadonlySet<string>;
  onToggleRoute: (route: AdminRouteWithProvider["route"], enabled: boolean) => void;
  onEditRoute: (route: AdminRouteWithProvider["route"]) => void;
  onDeleteRoute: (routeId: string) => void;
}) {
  const routeRows: RouteRow[] = routes.map((rp) => {
    const mg = margins[rp.route.id];
    return {
      id: rp.route.id,
      rawRoute: rp.route,
      priority: `P${rp.route.priority}`,
      weight: `${rp.route.weight}`,
      providerName: rp.provider_name || rp.provider.name,
      owner: routeOwnership(rp),
      upstreamModel: rp.route.upstream_model,
      zone: rp.route.zone || ta("routeZoneGlobal"),
      marginStatus: mg?.status ?? "ok",
      override: rp.route.allow_lossy_failover,
      health:
        rp.provider.health_status === "healthy"
          ? "healthy"
          : rp.provider.health_status === "circuit_open"
            ? "danger"
            : "warning",
    };
  });

  const routeColumns: ColumnDef<RouteRow>[] = [
    {
      key: "priority",
      header: ta("colPriority"),
      mono: true,
      width: 78,
      sortable: true,
      sortValue: (r) => r.rawRoute.priority,
      cell: (r) => <span className="font-medium text-fg">{r.priority}</span>,
    },
    {
      key: "weight",
      header: ta("colWeight"),
      mono: true,
      width: 78,
      align: "right",
      sortable: true,
      sortValue: (r) => r.rawRoute.weight,
      cell: (r) => r.weight,
    },
    {
      key: "providerUpstream",
      header: ta("catalogProviderUpstream"),
      cell: (r) => (
        <div className="min-w-0">
          <div className="truncate font-medium text-fg">{r.providerName}</div>
          <div className="flex min-w-0 items-center gap-1.5">
            <ModelVendorIcon modelId={r.upstreamModel} size="sm" />
            <div className="truncate text-[12px] text-fg-2 tabular-mono">{r.upstreamModel}</div>
          </div>
          <div className="mt-1.5 flex items-center gap-2 text-[12px] text-fg-2">
            <Switch
              checked={r.rawRoute.enabled}
              aria-label={`${ta("routeToggleLabel")} · ${r.providerName} · ${r.upstreamModel}`}
              aria-disabled={pendingRouteIds.has(r.id)}
              className="shrink-0 aria-disabled:cursor-wait aria-disabled:opacity-50"
              onCheckedChange={(enabled) => onToggleRoute(r.rawRoute, enabled)}
            />
            <span>{ta(r.rawRoute.enabled ? "enabledLabel" : "routeDisabledLabel")}</span>
          </div>
        </div>
      ),
    },
    {
      key: "ownership",
      header: ta("m16AccountProxy"),
      cell: (r) => <ProviderOwnershipBadge owner={r.owner} testId={`route-ownership-${r.id}`} />,
    },
    {
      key: "zone",
      header: ta("colZone"),
      width: 84,
      cell: (r) => <span className="text-fg-2">{r.zone}</span>,
    },
    {
      key: "margin",
      header: ta("colMarginGuard"),
      width: 132,
      align: "right",
      cell: (r) =>
        r.marginStatus === "margin_inversion" ? (
          <Badge tone={r.override ? "warning" : "danger"}>
            {r.override ? ta("lossyOverride") : ta("marginBlockedInversion")}
          </Badge>
        ) : r.marginStatus === "cost_unknown" ? (
          <Badge tone="warning">{ta("marginCostUnknown")}</Badge>
        ) : (
          <Badge tone="healthy">{ta("marginProtected")}</Badge>
        ),
    },
    { key: "health", header: ta("colHealth"), width: 72, align: "right", cell: (r) => <StatusDot tone={r.health} /> },
    {
      key: "actions",
      header: "",
      width: 88,
      align: "right",
      hideable: false,
      cell: (r) => (
        <div className="flex items-center justify-end gap-1">
          <Button
            size="icon"
            variant="ghost"
            aria-label={ta("ariaEditRoute").replace("{id}", r.id)}
            disabled={pendingRouteIds.has(r.id)}
            onClick={(event) => {
              event.currentTarget.focus({ preventScroll: true });
              onEditRoute(r.rawRoute);
            }}
          >
            <Pencil className="h-3.5 w-3.5 text-fg-2" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            aria-label={ta("ariaDeleteRoute").replace("{id}", r.id)}
            onClick={() => onDeleteRoute(r.id)}
          >
            <Trash2 className="h-3.5 w-3.5 text-negative-fg" />
          </Button>
        </div>
      ),
    },
  ];

  return (
    <DataTable
      columns={routeColumns}
      rows={routeRows}
      rowKey={(r) => r.id}
      emptyMessage={ta("routesEmpty")}
      framed={false}
    />
  );
}
