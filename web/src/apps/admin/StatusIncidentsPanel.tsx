import { CheckCircle2, RefreshCw } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Badge, Button, DataTable, Panel, PanelHeader, type BadgeProps, type ColumnDef } from "@/components/ui";
import { useI18n } from "@/i18n";
import { ApiError, apiRequest } from "@/lib/api";
import { useStableAdminText } from "./adminStableText";

export interface AdminStatusIncident {
  id: string;
  site: string;
  component: string;
  state: string;
  starts_at: number;
  ends_at: number;
}

const stateToneMap: Record<string, BadgeProps["tone"]> = {
  outage: "danger",
  degraded: "warning",
  maintenance: "accent",
  operational: "healthy",
  unknown: "neutral",
};

function formatDurationSeconds(seconds: number): string {
  const totalMin = Math.max(0, Math.floor(seconds / 60));
  const days = Math.floor(totalMin / 1440);
  const hours = Math.floor((totalMin % 1440) / 60);
  const mins = totalMin % 60;
  if (days > 0) return `${days}d ${hours}h`;
  if (hours > 0) return `${hours}h ${mins}m`;
  return `${mins}m`;
}

export function StatusIncidentsPanel() {
  const ta = useStableAdminText();
  const { locale } = useI18n();
  const seqRef = useRef(0);
  const [incidents, setIncidents] = useState<AdminStatusIncident[]>([]);
  const [loading, setLoading] = useState(true);
  const [resolvingId, setResolvingId] = useState<string | null>(null);
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [nowSec, setNowSec] = useState(() => Math.floor(Date.now() / 1000));

  const dateFmt = useMemo(
    () => new Intl.DateTimeFormat(locale, { dateStyle: "medium", timeStyle: "short" }),
    [locale],
  );

  const loadIncidents = useCallback(async () => {
    const reqId = ++seqRef.current;
    setLoading(true);
    try {
      const res = await apiRequest<{ incidents?: AdminStatusIncident[] }>("/api/v1/admin/status/incidents");
      if (reqId !== seqRef.current) return;
      setIncidents(res.incidents ?? []);
      setNowSec(Math.floor(Date.now() / 1000));
    } catch (err) {
      if (reqId !== seqRef.current) return;
      setErrMsg(err instanceof ApiError ? err.message : ta("statusIncidentLoadFailed"));
    } finally {
      if (reqId === seqRef.current) setLoading(false);
    }
  }, [ta]);

  useEffect(() => {
    void loadIncidents();
  }, [loadIncidents]);

  const handleResolve = useCallback(
    async (incident: AdminStatusIncident) => {
      setResolvingId(incident.id);
      setMsg("");
      setErrMsg("");
      try {
        await apiRequest<AdminStatusIncident>(
          `/api/v1/admin/status/incidents/${encodeURIComponent(incident.id)}/resolve`,
          { method: "POST" },
        );
        setMsg(
          ta("statusIncidentResolvedMsg")
            .replace("{id}", incident.id)
            .replace("{component}", incident.component),
        );
        await loadIncidents();
      } catch (err) {
        if (err instanceof ApiError && err.status === 409) {
          setMsg(ta("statusIncidentConflictMsg"));
          await loadIncidents();
        } else {
          setErrMsg(err instanceof ApiError ? err.message : ta("statusIncidentResolveFailed"));
        }
      } finally {
        setResolvingId(null);
      }
    },
    [loadIncidents, ta],
  );

  const stateLabel = useCallback(
    (state: string) => {
      switch (state) {
        case "outage":
          return ta("statusIncidentStateOutage");
        case "degraded":
          return ta("statusIncidentStateDegraded");
        case "maintenance":
          return ta("statusIncidentStateMaintenance");
        case "operational":
          return ta("statusIncidentStateOperational");
        default:
          return ta("statusIncidentStateUnknown");
      }
    },
    [ta],
  );

  const openIncidents = useMemo(
    () => incidents.filter((item) => !item.ends_at || item.ends_at <= 0),
    [incidents],
  );
  const resolvedIncidents = useMemo(
    () => incidents.filter((item) => item.ends_at > 0).slice(0, 50),
    [incidents],
  );

  const openCols: ColumnDef<AdminStatusIncident>[] = useMemo(
    () => [
      { key: "site", header: ta("statusIncidentSiteCol"), mono: true, cell: (r) => r.site },
      { key: "component", header: ta("statusIncidentComponentCol"), mono: true, cell: (r) => r.component },
      {
        key: "state",
        header: ta("statusIncidentStateCol"),
        cell: (r) => <Badge tone={stateToneMap[r.state] ?? "neutral"}>{stateLabel(r.state)}</Badge>,
      },
      {
        key: "starts_at",
        header: ta("statusIncidentStartedCol"),
        cell: (r) => <span className="tabular-nums">{dateFmt.format(r.starts_at * 1000)}</span>,
      },
      {
        key: "duration",
        header: ta("statusIncidentDurationCol"),
        mono: true,
        align: "right",
        cell: (r) => formatDurationSeconds(nowSec - r.starts_at),
      },
      {
        key: "actions",
        header: ta("statusIncidentActionsCol"),
        align: "right",
        cell: (r) => (
          <Button
            size="sm"
            variant="secondary"
            disabled={resolvingId !== null}
            data-testid={`resolve-incident-${r.id}`}
            onClick={() => void handleResolve(r)}
          >
            <CheckCircle2 className="h-3.5 w-3.5" aria-hidden="true" />
            <span>{resolvingId === r.id ? ta("statusIncidentResolving") : ta("statusIncidentResolveBtn")}</span>
          </Button>
        ),
      },
    ],
    [dateFmt, handleResolve, nowSec, resolvingId, stateLabel, ta],
  );

  const resolvedCols: ColumnDef<AdminStatusIncident>[] = useMemo(
    () => [
      { key: "site", header: ta("statusIncidentSiteCol"), mono: true, cell: (r) => r.site },
      { key: "component", header: ta("statusIncidentComponentCol"), mono: true, cell: (r) => r.component },
      {
        key: "state",
        header: ta("statusIncidentStateCol"),
        cell: (r) => <Badge tone={stateToneMap[r.state] ?? "neutral"}>{stateLabel(r.state)}</Badge>,
      },
      {
        key: "starts_at",
        header: ta("statusIncidentStartedCol"),
        cell: (r) => <span className="tabular-nums">{dateFmt.format(r.starts_at * 1000)}</span>,
      },
      {
        key: "ends_at",
        header: ta("statusIncidentEndedCol"),
        cell: (r) => <span className="tabular-nums">{dateFmt.format(r.ends_at * 1000)}</span>,
      },
      {
        key: "duration",
        header: ta("statusIncidentDurationCol"),
        mono: true,
        align: "right",
        cell: (r) => formatDurationSeconds(r.ends_at - r.starts_at),
      },
    ],
    [dateFmt, stateLabel, ta],
  );

  return (
    <div className="min-w-0 space-y-4">
      {msg ? (
        <div role="status" className="rounded-md bg-positive-bg px-3 py-2 text-[14px] text-positive-fg">
          <span className="break-words">{msg}</span>
        </div>
      ) : null}
      {errMsg ? (
        <div role="alert" className="rounded-md bg-negative-bg px-3 py-2 text-[14px] text-negative-fg">
          <span className="break-words">{errMsg}</span>
        </div>
      ) : null}

      <Panel aria-busy={loading} className="min-w-0">
        <PanelHeader
          title={ta("statusIncidentOpenTitle")}
          subtitle={ta("statusIncidentSubtitle")}
          action={
            <div className="flex items-center gap-2">
              <Badge tone={openIncidents.length > 0 ? "warning" : "healthy"}>
                {ta("statusIncidentOpenCount").replace("{count}", String(openIncidents.length))}
              </Badge>
              <Button
                size="sm"
                variant="secondary"
                disabled={loading}
                onClick={() => void loadIncidents()}
              >
                <RefreshCw className="h-3.5 w-3.5" aria-hidden="true" />
                <span>{ta("statusIncidentRefresh")}</span>
              </Button>
            </div>
          }
        />
        <div className="overflow-x-auto p-4 md:p-5">
          <DataTable
            columns={openCols}
            rows={openIncidents}
            rowKey={(r) => r.id}
            emptyMessage={loading ? ta("statusIncidentLoading") : ta("statusIncidentEmptyOpen")}
            framed={false}
          />
        </div>
      </Panel>

      <Panel aria-busy={loading} className="min-w-0">
        <PanelHeader title={ta("statusIncidentResolvedTitle")} />
        <div className="overflow-x-auto p-4 md:p-5">
          <DataTable
            columns={resolvedCols}
            rows={resolvedIncidents}
            rowKey={(r) => r.id}
            emptyMessage={loading ? ta("statusIncidentLoading") : ta("statusIncidentEmptyResolved")}
            framed={false}
          />
        </div>
      </Panel>
    </div>
  );
}
