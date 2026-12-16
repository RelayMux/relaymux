import { Activity, GripVertical, Plus, Search } from "lucide-react";
import { useMemo, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Input,
  MetricStrip,
  SplitInspector,
  StatusDot,
  type ColumnDef,
} from "@/components/ui";
import { cn } from "@/lib/cn";
import { ADMIN_MODELS, type RouteEntry } from "./fixtures";
import type { AdminMessageKey } from "./i18n";

const ROUTE_COLUMNS: ColumnDef<RouteEntry>[] = [
  {
    key: "drag",
    header: "",
    cell: () => <GripVertical className="h-3.5 w-3.5 text-tertiary" />,
  },
  {
    key: "priority",
    header: "Priority",
    mono: true,
    cell: (r) => <span className="whitespace-nowrap">{r.priority}</span>,
  },
  {
    key: "weight",
    header: "Weight",
    mono: true,
    align: "right",
    cell: (r) => r.weight,
  },
  {
    key: "provider",
    header: "Provider",
    cell: (r) => (
      <div className="min-w-[140px]">
        <div className="font-medium text-primary">{r.providerName}</div>
        <div className="text-[11px] text-tertiary tabular-mono">{r.costModeLabel}</div>
      </div>
    ),
  },
  {
    key: "upstreamModel",
    header: "Upstream Model",
    mono: true,
    cell: (r) => <span className="text-[12px] text-secondary">{r.upstreamModel}</span>,
  },
  {
    key: "zone",
    header: "Zone",
    cell: (r) => <span className="text-secondary">{r.zone}</span>,
  },
  {
    key: "sticky",
    header: "Sticky",
    cell: (r) => <span className="text-secondary">{r.sticky}</span>,
  },
  {
    key: "estCost",
    header: "Est. Cost",
    mono: true,
    align: "right",
    cell: (r) => r.estCost,
  },
  {
    key: "grossMargin",
    header: "Gross Margin",
    mono: true,
    align: "right",
    cell: (r) =>
      r.blocked ? (
        <Badge tone="danger" className="tabular-mono">
          {r.grossMargin}
        </Badge>
      ) : (
        <span className="text-healthy tabular-mono">{r.grossMargin}</span>
      ),
  },
  {
    key: "health",
    header: "Health",
    align: "right",
    cell: (r) => <StatusDot tone={r.health} />,
  },
];

export function ModelsRoutesView({ ta }: { ta: (key: AdminMessageKey) => string }) {
  const [modelQuery, setModelQuery] = useState("");
  const [modality, setModality] = useState("All");
  const [selectedModelId, setSelectedModelId] = useState(ADMIN_MODELS[0].id);

  const filteredModels = useMemo(() => {
    const q = modelQuery.trim().toLowerCase();
    return ADMIN_MODELS.filter((m) => {
      const okMod = modality === "All" || m.modality === modality;
      const okQ = !q || m.id.toLowerCase().includes(q);
      return okMod && okQ;
    });
  }, [modelQuery, modality]);

  const activeModel =
    ADMIN_MODELS.find((m) => m.id === selectedModelId) ?? filteredModels[0] ?? ADMIN_MODELS[0];

  return (
    <SplitInspector
      listPane={
        <div className="flex h-full flex-col">
          <div className="space-y-2.5 border-b border-hairline p-3">
            <Input
              value={modelQuery}
              onChange={(e) => setModelQuery(e.target.value)}
              placeholder="Filter models..."
              leadingIcon={<Search className="h-3.5 w-3.5" />}
            />
            <div className="flex flex-wrap gap-1">
              {["All", "LLM", "Image", "Video", "Audio"].map((mod) => (
                <button
                  key={mod}
                  type="button"
                  onClick={() => setModality(mod)}
                  className={cn(
                    "h-6 rounded-control border px-2 text-[11px] font-medium transition-colors cursor-pointer",
                    modality === mod
                      ? "border-strong bg-elevated text-primary"
                      : "border-transparent text-secondary hover:bg-elevated hover:text-primary",
                  )}
                >
                  {mod}
                </button>
              ))}
            </div>
          </div>

          <div className="divide-y divide-hairline">
            {filteredModels.map((m) => {
              const selected = m.id === activeModel.id;
              return (
                <button
                  key={m.id}
                  type="button"
                  onClick={() => setSelectedModelId(m.id)}
                  className={cn(
                    "flex w-full items-center justify-between gap-2 px-3 py-2.5 text-left transition-colors cursor-pointer",
                    selected
                      ? "border-l-2 border-l-accent bg-elevated"
                      : "hover:bg-elevated",
                  )}
                >
                  <div className="flex min-w-0 items-center gap-2">
                    <StatusDot tone="healthy" />
                    <span className="truncate text-[12px] font-medium text-primary tabular-mono">
                      {m.id}
                    </span>
                  </div>
                  <div className="flex shrink-0 items-center gap-1.5">
                    <Badge>{m.modality}</Badge>
                    <span className="text-[11px] text-tertiary tabular-mono">
                      {m.routes.length}r
                    </span>
                  </div>
                </button>
              );
            })}
          </div>
        </div>
      }
      inspectorPane={
        <div className="space-y-5">
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <h1 className="text-[22px] font-semibold tracking-[-0.02em] text-primary tabular-mono">
                {activeModel.id}
              </h1>
              <Badge>{activeModel.modality}</Badge>
              <Badge tone="accent">{activeModel.retailBasis}</Badge>
            </div>
            <div className="mt-2 flex flex-wrap items-center gap-3 text-[13px] text-secondary tabular-mono">
              <span>{activeModel.retailSummary}</span>
              <Badge tone="healthy">
                <StatusDot tone="healthy" label={activeModel.protectedMargin} />
              </Badge>
            </div>
          </div>

          <MetricStrip
            compact
            items={[
              { label: "Routing Policy", value: activeModel.routingPolicy },
              { label: "Active Routes", value: activeModel.activeRoutes },
              { label: "Lowest Cost", value: activeModel.lowestCost },
              { label: "Prompt Cache Hit", value: activeModel.cacheHit },
            ]}
          />

          <DataTable
            columns={ROUTE_COLUMNS}
            rows={activeModel.routes}
            rowKey={(r) => r.id}
          />
        </div>
      }
      footerPane={
        <>
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="secondary" size="default">
              <Activity className="h-3.5 w-3.5" />
              <span>{ta("testRouteProbe")}</span>
            </Button>
            <Button variant="secondary" size="default">
              {ta("editRetailPricing")}
            </Button>
          </div>
          <Button variant="primary" size="default">
            <Plus className="h-3.5 w-3.5" />
            <span>{ta("attachRoute")}</span>
          </Button>
        </>
      }
    />
  );
}
