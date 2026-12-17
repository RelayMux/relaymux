import { RefreshCw } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Panel,
  PanelHeader,
  SkeletonBar,
  type ColumnDef,
} from "@/components/ui";
import { useI18n } from "@/i18n";
import { ApiError, apiRequest } from "@/lib/api";
import { PortalTaskDrawer } from "./PortalTaskDrawer";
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
      setErrorMsg(err instanceof ApiError ? err.message : "load_failed");
    } finally {
      setLoading(false);
    }
  }, [status]);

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
      setErrorMsg(err instanceof ApiError ? err.message : "cancel_failed");
    } finally {
      setCancellingId(null);
    }
  }

  const columns: ColumnDef<PortalTaskView>[] = [
    {
      key: "id",
      header: t("portal.taskId"),
      mono: true,
      cell: (r) => <span className="font-medium text-primary">{r.id.slice(0, 16)}</span>,
    },
    {
      key: "model",
      header: t("portal.taskModel"),
      mono: true,
      cell: (r) => <span className="text-secondary">{r.model}</span>,
    },
    {
      key: "modality",
      header: t("portal.taskModality"),
      cell: (r) => <Badge>{(r.modality || "--").toUpperCase()}</Badge>,
    },
    {
      key: "status",
      header: t("portal.taskStatus"),
      cell: (r) => <Badge tone={statusTone(r.status)}>{r.status}</Badge>,
    },
    {
      key: "media",
      header: t("portal.taskMedia"),
      mono: true,
      align: "right",
      cell: (r) => String(r.media?.length ?? 0),
    },
    {
      key: "created",
      header: t("portal.taskCreated"),
      mono: true,
      cell: (r) => (
        <span className="whitespace-nowrap text-[12px] text-secondary">
          {new Date(r.created_at).toLocaleString()}
        </span>
      ),
    },
    {
      key: "actions",
      header: "",
      align: "right",
      cell: (r) =>
        r.status === "queued" || r.status === "submitting" || r.status === "in_progress" ? (
          <Button
            size="sm"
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
    <div data-testid="portal-tasks-section" className="space-y-4">
      {errorMsg ? (
        <div role="alert" className="rounded-control border border-danger-border bg-danger-bg px-3 py-2 text-[12px] text-danger">
          {errorMsg === "load_failed"
            ? t("portal.tasksLoadFailed")
            : errorMsg === "cancel_failed"
              ? t("portal.tasksCancelFailed")
              : errorMsg}
        </div>
      ) : null}

      <Panel className="flex flex-wrap items-end justify-between gap-3 p-4">
        <div className="flex flex-col gap-1.5">
          <label htmlFor="portal-tasks-status" className="text-[12px] font-medium text-secondary">
            {t("portal.tasksStatus")}
          </label>
          <select
            id="portal-tasks-status"
            value={status}
            onChange={(e) => setStatus(e.target.value)}
            className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary"
          >
            {STATUS_FILTERS.map((value) => (
              <option key={value} value={value}>
                {value === "all" ? t("portal.tasksAll") : value}
              </option>
            ))}
          </select>
        </div>
        <Button size="sm" variant="secondary" onClick={() => void load()}>
          <RefreshCw className="h-3.5 w-3.5" />
          <span>{t("portal.refresh")}</span>
        </Button>
      </Panel>

      <Panel>
        <PanelHeader
          title={t("portal.tasks")}
          action={
            <span className="text-[12px] text-tertiary tabular-mono">
              {tasks.length.toLocaleString()} {t("portal.records")}
            </span>
          }
        />
        <div className="p-3">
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
              className="border-0"
            />
          )}
        </div>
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
