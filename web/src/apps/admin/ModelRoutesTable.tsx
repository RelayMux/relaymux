import { GripVertical, Pencil, Trash2 } from "lucide-react";
import { Badge, Button, DataTable, StatusDot, type ColumnDef } from "@/components/ui";
import type { AdminMessageKey } from "./i18n";
import type { AdminRouteWithProvider, RouteMarginInfo } from "./types";

interface RouteRow {
  id: string;
  rawRoute: AdminRouteWithProvider["route"];
  priority: string;
  weight: string;
  providerName: string;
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
  onEditRoute,
  onDeleteRoute,
}: {
  ta: (key: AdminMessageKey) => string;
  routes: AdminRouteWithProvider[];
  margins: Record<string, RouteMarginInfo>;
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
      providerName: rp.provider.name,
      upstreamModel: rp.route.upstream_model,
      zone: rp.route.zone || ta("routeZoneGlobal"),
      marginStatus: mg?.status ?? "ok",
      override: rp.route.allow_lossy_failover,
      health: rp.provider.health_status === "healthy" ? "healthy" : rp.provider.health_status === "circuit_open" ? "danger" : "warning",
    };
  });

  const routeColumns: ColumnDef<RouteRow>[] = [
    { key: "drag", header: "", cell: () => <GripVertical className="h-3.5 w-3.5 text-arco-text-3" /> },
    {
      key: "priority",
      header: ta("colPriority"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.rawRoute.priority,
      cell: (r) => r.priority,
    },
    {
      key: "weight",
      header: ta("colWeight"),
      mono: true,
      align: "right",
      sortable: true,
      sortValue: (r) => r.rawRoute.weight,
      cell: (r) => r.weight,
    },
    {
      key: "provider",
      header: ta("providerLabel"),
      sortable: true,
      sortValue: (r) => r.providerName,
      cell: (r) => <span className="font-medium text-arco-text-1">{r.providerName}</span>,
    },
    {
      key: "upstreamModel",
      header: ta("colUpstreamModel"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.upstreamModel,
      cell: (r) => <span className="text-[12px] text-arco-text-2">{r.upstreamModel}</span>,
    },
    {
      key: "zone",
      header: ta("colZone"),
      sortable: true,
      sortValue: (r) => r.zone,
      cell: (r) => <span className="text-arco-text-2">{r.zone}</span>,
    },
    {
      key: "margin",
      header: ta("colMarginGuard"),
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
    { key: "health", header: ta("colHealth"), align: "right", cell: (r) => <StatusDot tone={r.health} /> },
    {
      key: "actions",
      header: "",
      align: "right",
      cell: (r) => (
        <div className="flex items-center justify-end gap-1">
          <Button
            size="sm"
            variant="ghost"
            aria-label={ta("ariaEditRoute").replace("{id}", r.id)}
            onClick={() => onEditRoute(r.rawRoute)}
          >
            <Pencil className="h-3.5 w-3.5 text-arco-text-2" />
          </Button>
          <Button
            size="sm"
            variant="ghost"
            aria-label={ta("ariaDeleteRoute").replace("{id}", r.id)}
            onClick={() => onDeleteRoute(r.id)}
          >
            <Trash2 className="h-3.5 w-3.5 text-arco-danger-6" />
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
    />
  );
}
