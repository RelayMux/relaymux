import { Pencil, ShieldCheck, Trash2 } from "lucide-react";
import { Badge, Button, DataTable, StatusDot, Tooltip, type ColumnDef } from "@/components/ui";
import { lifecycleTone } from "./computeOwnership";
import { useAdminText } from "./i18n";
import type { ComputeConnection } from "./types-compute";

export function ComputeConnectionsTable({
  connections,
  busyId,
  enabled,
  onVerify,
  onEdit,
  onDelete,
}: {
  connections: ComputeConnection[];
  busyId: string;
  enabled: boolean;
  onVerify: (row: ComputeConnection) => void;
  onEdit: (row: ComputeConnection) => void;
  onDelete: (row: ComputeConnection) => void;
}) {
  const ta = useAdminText();
  const mono = (value?: string) => <span className="tabular-mono text-[12px] text-fg-2">{value || "—"}</span>;

  const columns: ColumnDef<ComputeConnection>[] = [
    {
      key: "name",
      header: ta("nameLabel"),
      cell: (row) => (
        <div>
          <div className="font-medium text-fg">{row.name}</div>
          <div className="tabular-mono text-[12px] text-fg-2">{row.id}</div>
        </div>
      ),
    },
    { key: "driver", header: ta("computeColDriver"), cell: (row) => <Badge>{row.driver}</Badge> },
    {
      key: "namespace",
      header: ta("m16Namespace"),
      cell: (row) => <span data-testid={`compute-conn-namespace-${row.id}`}>{mono(row.namespace_prefix)}</span>,
    },
    { key: "workspace", header: ta("modalWorkspaceID"), cell: (row) => mono(row.workspace_id) },
    { key: "environment", header: ta("modalEnvironment"), cell: (row) => mono(row.environment_name) },
    {
      key: "egress",
      header: ta("computeColEgress"),
      cell: (row) => (
        <div className="flex flex-col items-start gap-0.5">
          <span className="tabular-mono text-[12px]">{row.egress_mode}</span>
          {row.proxy_name ? (
            <span className="tabular-mono text-[12px] text-fg-2">
              {row.proxy_name}{row.proxy_protocol ? ` (${row.proxy_protocol})` : ""}
            </span>
          ) : null}
          {row.proxy_conflict_with?.length ? (
            <Badge tone="danger" title={row.proxy_conflict_with.map((a) => a.name).join(", ")}>
              {ta("m16ProxyUsedBy").replace("{name}", row.proxy_conflict_with.map((a) => a.name).join(", "))}
            </Badge>
          ) : null}
        </div>
      ),
    },
    {
      key: "egress_ip",
      header: ta("m16LastEgressIp"),
      cell: (row) => {
        const peers = row.ip_collision_accounts ?? [];
        if (!peers.length) return mono(row.last_egress_ip);
        return (
          <Tooltip content={ta("m16IpCollisionTip").replace("{accounts}", peers.map((a) => a.name).join(", "))}>
            <span data-testid={`compute-conn-ip-collision-${row.id}`}>
              <Badge tone="danger" className="tabular-mono">{row.last_egress_ip || "?"} ⚠ {peers.length}</Badge>
            </span>
          </Tooltip>
        );
      },
    },
    {
      key: "usage",
      header: ta("m16DeploymentsProviders"),
      align: "right",
      cell: (row) => <span className="tabular-mono text-[12px]">{row.deployment_count ?? 0} / {row.provider_count ?? 0}</span>,
    },
    { key: "status", header: ta("statusCol"), cell: (row) => <StatusDot tone={lifecycleTone(row.status)} label={row.status} /> },
    {
      key: "actions",
      header: ta("actionsCol"),
      cell: (row) => (
        <div className="flex items-center gap-1.5">
          <Button size="sm" variant="secondary" disabled={busyId === row.id || !enabled} onClick={() => onVerify(row)}>
            <ShieldCheck className="mr-1 h-3.5 w-3.5" />
            {busyId === row.id ? ta("computeVerifying") : ta("computeVerifyBtn")}
          </Button>
          <Button size="sm" variant="ghost" aria-label={ta("edit")} onClick={() => onEdit(row)}>
            <Pencil className="h-3.5 w-3.5" />
          </Button>
          <Button size="sm" variant="ghost" aria-label={ta("delete")} onClick={() => onDelete(row)}>
            <Trash2 className="h-3.5 w-3.5" />
          </Button>
        </div>
      ),
    },
  ];

  return <DataTable columns={columns} rows={connections} rowKey={(r) => r.id} />;
}
