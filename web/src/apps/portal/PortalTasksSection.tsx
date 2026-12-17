import { RefreshCw } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Panel,
  SkeletonBar,
  type ColumnDef,
} from "@/components/ui";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { ApiError, apiRequest } from "@/lib/api";
import { PortalTaskDrawer } from "./PortalTaskDrawer";
import { statusLabel, TABLE_PAGE_SIZE_OPTIONS } from "./portal-labels";
import type { PortalTaskView } from "./types";

function statusTone(status: string): "healthy" | "danger" | "neutral" | "warning" | "accent" {
  if (status === "completed") return "healthy";
  if (status === "failed") return "danger";
  if (status === "cancelled") return "neutral";
  if (status === "queued" || status === "submitting") return "warning";
  return "accent";
}

const STATUS_FILTERS = [
  "all",
  "queued",
  "submitting",
  "in_progress",
  "completed",
  "failed",
  "cancelled",
];

export function PortalTasksSection() {
  const { t } = useI18n();
  const tx = useSurfaceText();
  const [status, setStatus] = useState("all");
  const [tasks, setTasks] = useState<PortalTaskView[]>([]);
  const [loading, setLoading] = useState(true);
  const [errorMsg, setErrorMsg] = useState("");
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [refreshKey, setRefreshKey] = useState(0);
  const [cancellingId, setCancellingId] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setErrorMsg("");
    try {
      const query = new URLSearchParams({ limit: "50" });
      if (status !== "all") query.set("status", status);
      const res = await apiRequest<{ data?: PortalTaskView[] }>(
        `/api/v1/portal/tasks?${query.toString()}`,
      );
      setTasks(res.data ?? []);
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : t("portal.tasksLoadFailed"));
    } finally {
      setLoading(false);
    }
  }, [status, t]);

  useEffect(() => {
    void load();
  }, [load]);

  async function cancelTask(id: string) {
    setCancellingId(id);
    setErrorMsg("");
    try {
      await apiRequest<PortalTaskView>(
        `/api/v1/portal/tasks/${encodeURIComponent(id)}/cancel`,
        { method: "POST", body: {} },
      );
      setRefreshKey((n) => n + 1);
      await load();
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : t("portal.tasksCancelFailed"));
    } finally {
      setCancellingId(null);
    }
  }

  const columns: ColumnDef<PortalTaskView>[] = [
    {
      key: "id",
      header: t("portal.taskId"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.id.slice(0, 16),
      cell: (r) => <span className="font-medium text-primary">{r.id.slice(0, 16)}</span>,
    },
    {
      key: "model",
      header: t("portal.taskModel"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.model,
      cell: (r) => <span className="text-secondary">{r.model}</span>,
    },
    {
      key: "modality",
      header: t("portal.taskModality"),
      sortable: true,
      sortValue: (r) => (r.modality || "").toUpperCase(),
      cell: (r) => <Badge className="text-[12px]">{(r.modality || "--").toUpperCase()}</Badge>,
    },
    {
      key: "status",
      header: t("portal.taskStatus"),
      sortable: true,
      sortValue: (r) => statusLabel(r.status, tx),
      cell: (r) => (
        <Badge tone={statusTone(r.status)} className="text-[12px]">
          {statusLabel(r.status, tx)}
        </Badge>
      ),
    },
    {
      key: "media",
      header: t("portal.taskMedia"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.media?.length ?? 0,
      align: "right",
      cell: (r) => String(r.media?.length ?? 0),
    },
    {
      key: "created",
      header: t("portal.taskCreated"),
      sortable: true,
      sortValue: (r) => new Date(r.created_at).getTime(),
      cell: (r) => (
        <span className="whitespace-nowrap text-secondary">
          {new Date(r.created_at).toLocaleString()}
        </span>
      ),
    },
    {
      key: "actions",
      header: tx("surface.colActions"),
      align: "right",
      hideable: false,
      cell: (r) =>
        r.status === "queued" || r.status === "submitting" || r.status === "in_progress" ? (
          <Button
            variant="danger"
            disabled={cancellingId === r.id}
            onClick={(e) => {
              e.stopPropagation();
              void cancelTask(r.id);
            }}
          >
            {cancellingId === r.id ? t("portal.taskCancelling") : t("portal.taskCancel")}
          </Button>
        ) : (
          <span className="text-[12px] text-tertiary">--</span>
        ),
    },
  ];

  return (
    <div data-testid="portal-tasks-section" className="space-y-6">
      <header className="min-w-0">
        <h1 className="text-[24px] font-semibold tracking-[-0.02em] text-primary">{t("portal.tasks")}</h1>
      </header>

      {errorMsg ? (
        <div role="alert" className="rounded-control border border-danger-border bg-danger-bg px-3.5 py-2.5 text-[14px] text-danger">
          {errorMsg}
        </div>
      ) : null}

      <Panel className="flex flex-wrap items-end justify-between gap-3 p-5">
        <div className="flex flex-col gap-1.5">
          <label htmlFor="portal-tasks-status" className="text-[12px] font-medium text-secondary">
            {t("portal.tasksStatus")}
          </label>
          <select
            id="portal-tasks-status"
            value={status}
            onChange={(e) => setStatus(e.target.value)}
            className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
          >
            {STATUS_FILTERS.map((value) => (
              <option key={value} value={value}>
                {value === "all" ? t("portal.tasksAll") : statusLabel(value, tx)}
              </option>
            ))}
          </select>
        </div>
        <Button variant="secondary" onClick={() => void load()}>
          <RefreshCw className="h-3.5 w-3.5" />
          <span>{t("portal.refresh")}</span>
        </Button>
      </Panel>

      <Panel className="p-5">
        {loading && tasks.length === 0 ? (
          <SkeletonBar className="h-32 w-full" />
        ) : (
          <DataTable
            columns={columns}
            rows={tasks}
            rowKey={(r) => r.id}
            selectedKey={selectedId ?? undefined}
            onRowSelect={(row) => setSelectedId(row.id)}
            emptyMessage={t("portal.tasksEmpty")}
            framed={false}
            enableColumnToggle
            pageSizeOptions={TABLE_PAGE_SIZE_OPTIONS}
            onResetFilters={() => setStatus("all")}
            hasActiveFilters={status !== "all"}
            toolbarRight={
              <span className="text-[12px] text-tertiary">
                <span className="tabular-mono">{tasks.length.toLocaleString()}</span> {t("portal.records")}
              </span>
            }
          />
        )}
      </Panel>

      <PortalTaskDrawer
        taskId={selectedId}
        refreshKey={refreshKey}
        cancelling={selectedId !== null && cancellingId === selectedId}
        onClose={() => setSelectedId(null)}
        onCancelTask={(id) => void cancelTask(id)}
      />
    </div>
  );
}
