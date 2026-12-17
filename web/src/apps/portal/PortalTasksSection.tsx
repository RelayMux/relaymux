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
import { Select, SelectOption } from "@/components/ui/form-controls";
import { PageHeader } from "@/components/ui/pro-layout";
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

const STATUS_FILTERS = ["all", "queued", "submitting", "in_progress", "completed", "failed", "cancelled",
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
      cell: (r) => <span className="font-medium text-arco-text-1">{r.id.slice(0, 16)}</span>,
    },
    {
      key: "model",
      header: t("portal.taskModel"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.model,
      cell: (r) => <span className="text-arco-text-2">{r.model}</span>,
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
          <span className="whitespace-nowrap text-arco-text-2 tabular-mono" title={`${ms} ms`}>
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
        <span className="whitespace-nowrap text-arco-text-2">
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
          <span className="text-[12px] text-arco-text-3">--</span>
        ),
    },
  ];

  return (
    <div data-testid="portal-tasks-section" className="space-y-4">
      <PageHeader
        title={t("portal.tasks")}
        actions={
          <Button variant="secondary" loading={loading} onClick={() => void load()}>
            {loading ? null : <RefreshCw className="h-3.5 w-3.5" />}
            <span>{t("portal.refresh")}</span>
          </Button>
        }
      />

      {errorMsg ? (
        <div role="alert" className="rounded-arco-medium border border-arco-danger-light-2 bg-arco-danger-light-1 px-3.5 py-2.5 text-[14px] text-arco-danger-6">
          {errorMsg}
        </div>
      ) : null}

      <Panel className="min-w-0" bodyPadding="default">
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
          <Select
            id="portal-tasks-status"
            label={t("portal.tasksStatus")}
            value={status}
            onChange={(value) => setStatus(String(value))}
            className="w-full min-w-0"
          >
            {STATUS_FILTERS.map((value) => (
              <SelectOption key={value} value={value}>
                {value === "all" ? t("portal.tasksAll") : statusLabel(value, tx)}
              </SelectOption>
            ))}
          </Select>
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
      </Panel>

      <Panel bodyPadding="none" className="min-w-0 overflow-hidden">
        {loading && tasks.length === 0 ? (
          <div className="p-4">
            <SkeletonBar className="h-32 w-full" />
          </div>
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
              <span className="text-[12px] text-arco-text-3">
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
