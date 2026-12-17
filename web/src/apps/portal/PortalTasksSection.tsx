import { RefreshCw } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Input,
  Panel,
  SkeletonBar,
  type ColumnDef,
} from "@/components/ui";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { ApiError, apiRequest } from "@/lib/api";
import { PortalTaskDrawer } from "./PortalTaskDrawer";
import { formatDurationMs, resolveTaskDurationMs } from "./portal-format";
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
  const [taskId, setTaskId] = useState("");
  const [dateFrom, setDateFrom] = useState("");
  const [dateTo, setDateTo] = useState("");
  const [tasks, setTasks] = useState<PortalTaskView[]>([]);
  const [loading, setLoading] = useState(true);
  const [errorMsg, setErrorMsg] = useState("");
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [refreshKey, setRefreshKey] = useState(0);
  const [cancellingId, setCancellingId] = useState<string | null>(null);
  const requestSeq = useRef(0);

  const load = useCallback(async () => {
    if (dateFrom && dateTo && dateFrom > dateTo) {
      requestSeq.current += 1;
      setLoading(false);
      setErrorMsg(t("portal.usageInvalidDateRange"));
      return;
    }
    const seq = ++requestSeq.current;
    setLoading(true);
    setErrorMsg("");
    try {
      const query = new URLSearchParams({ limit: "50" });
      if (status !== "all") query.set("status", status);
      const trimmedId = taskId.trim();
      if (trimmedId) query.set("task_id", trimmedId);
      if (dateFrom) query.set("from", dateFrom);
      if (dateTo) query.set("to", dateTo);
      const res = await apiRequest<{ data?: PortalTaskView[] }>(
        `/api/v1/portal/tasks?${query.toString()}`,
      );
      if (seq !== requestSeq.current) return;
      setTasks(res.data ?? []);
    } catch (err) {
      if (seq !== requestSeq.current) return;
      setErrorMsg(err instanceof ApiError ? err.message : t("portal.tasksLoadFailed"));
    } finally {
      if (seq === requestSeq.current) setLoading(false);
    }
  }, [dateFrom, dateTo, status, taskId, t]);

  useEffect(() => {
    void load();
  }, [load, refreshKey]);

  async function cancelTask(id: string) {
    setCancellingId(id);
    setErrorMsg("");
    try {
      await apiRequest<PortalTaskView>(
        `/api/v1/portal/tasks/${encodeURIComponent(id)}/cancel`,
        { method: "POST", body: {} },
      );
      setRefreshKey((n) => n + 1);
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : t("portal.tasksCancelFailed"));
    } finally {
      setCancellingId(null);
    }
  }

  function resetFilters() {
    setStatus("all");
    setTaskId("");
    setDateFrom("");
    setDateTo("");
  }

  const hasActiveFilters =
    status !== "all" || taskId.trim() !== "" || dateFrom !== "" || dateTo !== "";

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
      key: "duration",
      header: tx("surface.taskDuration"),
      sortable: true,
      sortValue: (r) => resolveTaskDurationMs(r),
      align: "right",
      cell: (r) => {
        const ms = resolveTaskDurationMs(r);
        return (
          <span className="whitespace-nowrap text-secondary tabular-mono" title={`${ms} ms`}>
            {formatDurationMs(ms)}
          </span>
        );
      },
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

      <Panel className="p-5">
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
          <div className="flex min-w-0 flex-col gap-1.5">
            <label htmlFor="portal-tasks-status" className="text-[12px] font-medium text-secondary">
              {t("portal.tasksStatus")}
            </label>
            <select
              id="portal-tasks-status"
              value={status}
              onChange={(e) => setStatus(e.target.value)}
              className="h-9 w-full min-w-0 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
            >
              {STATUS_FILTERS.map((value) => (
                <option key={value} value={value}>
                  {value === "all" ? t("portal.tasksAll") : statusLabel(value, tx)}
                </option>
              ))}
            </select>
          </div>
          <Input
            id="portal-task-id"
            label={t("portal.taskId")}
            value={taskId}
            onChange={(e) => setTaskId(e.target.value)}
            placeholder={tx("surface.taskFilterIdPlaceholder")}
            className="tabular-mono"
            containerClassName="min-w-0"
            data-testid="portal-task-id"
          />
          <Input
            id="portal-task-from"
            type="date"
            label={tx("surface.taskFilterFrom")}
            value={dateFrom}
            onChange={(e) => setDateFrom(e.target.value)}
            className="tabular-mono"
            containerClassName="min-w-0"
            data-testid="portal-task-from"
          />
          <Input
            id="portal-task-to"
            type="date"
            label={tx("surface.taskFilterTo")}
            value={dateTo}
            onChange={(e) => setDateTo(e.target.value)}
            className="tabular-mono"
            containerClassName="min-w-0"
            data-testid="portal-task-to"
          />
        </div>
        <div className="mt-4 flex justify-end">
          <Button variant="secondary" onClick={() => void load()}>
            <RefreshCw className="h-3.5 w-3.5" />
            <span>{t("portal.refresh")}</span>
          </Button>
        </div>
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
            onResetFilters={resetFilters}
            hasActiveFilters={hasActiveFilters}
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
