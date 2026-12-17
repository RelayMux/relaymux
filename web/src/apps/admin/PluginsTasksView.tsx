import { Play, Plus, RefreshCw, Trash2, XCircle } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Input,
  Panel,
  PanelHeader,
  type ColumnDef,
} from "@/components/ui";
import { Select, SelectOption } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { AdminPageHeader } from "./AdminPageHeader";
import { adminModalityLabel } from "./adminEnums";
import { useAdminCatalogText } from "./catalogText";
import { useAdminText, type AdminMessageKey } from "./i18n";
import { PluginFormDrawer } from "./PluginFormDrawer";
import { TaskDetailDrawer, type AdminTaskWithDuration } from "./TaskDetailDrawer";
import type { AdminPluginBundle, PluginContractReport } from "./types";

function taskTone(status: string): "healthy" | "warning" | "danger" | "accent" | "neutral" {
  switch (status) {
    case "completed":
      return "healthy";
    case "failed":
      return "danger";
    case "cancelled":
      return "neutral";
    case "in_progress":
    case "submitting":
      return "accent";
    default:
      return "warning";
  }
}

const TASK_STATUS_KEY: Record<string, AdminMessageKey> = {
  queued: "taskStatusQueued",
  submitting: "taskStatusSubmitting",
  in_progress: "taskStatusInProgress",
  completed: "taskStatusCompleted",
  failed: "taskStatusFailed",
  cancelled: "taskStatusCancelled",
};

export function PluginsTasksView() {
  const ta = useAdminText();
  const tc = useAdminCatalogText();
  const fmtId = (key: AdminMessageKey, id: string) => ta(key).replace("{id}", id);
  const taskSeq = useRef(0);
  const [plugins, setPlugins] = useState<AdminPluginBundle[]>([]);
  const [tasks, setTasks] = useState<AdminTaskWithDuration[]>([]);
  const [statusFilter, setStatusFilter] = useState("");
  const [taskId, setTaskId] = useState("");
  const [dateFrom, setDateFrom] = useState("");
  const [dateTo, setDateTo] = useState("");
  const [pluginDrawerOpen, setPluginDrawerOpen] = useState(false);
  const [editingPlugin, setEditingPlugin] = useState<AdminPluginBundle | null>(null);
  const [selectedTask, setSelectedTask] = useState<AdminTaskWithDuration | null>(null);
  const [cancellingId, setCancellingId] = useState<string | null>(null);
  const [testReport, setTestReport] = useState<{ id: string; report: PluginContractReport } | null>(null);
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");

  const load = useCallback(async () => {
    const reqId = ++taskSeq.current;
    if (dateFrom && dateTo && dateFrom > dateTo) {
      setErrMsg(ta("logsInvalidDateRange"));
      return;
    }
    setErrMsg("");
    const params = new URLSearchParams({ limit: "50" });
    if (statusFilter) params.set("status", statusFilter);
    if (taskId.trim()) params.set("task_id", taskId.trim());
    if (dateFrom) params.set("from", dateFrom);
    if (dateTo) params.set("to", dateTo);
    try {
      const [pRes, tRes] = await Promise.all([
        apiRequest<{ data: AdminPluginBundle[] }>("/api/v1/admin/plugins"),
        apiRequest<{ data: AdminTaskWithDuration[] }>(`/api/v1/admin/tasks?${params.toString()}`),
      ]);
      if (reqId !== taskSeq.current) return;
      const taskList = tRes.data ?? [];
      setPlugins(pRes.data ?? []);
      setTasks(taskList);
      setSelectedTask((prev) => (prev ? taskList.find((t) => t.id === prev.id) ?? prev : prev));
    } catch (err) {
      if (reqId !== taskSeq.current) return;
      setErrMsg(err instanceof ApiError ? err.message : tc("catalogTasksLoadFailed"));
    }
  }, [statusFilter, taskId, dateFrom, dateTo, ta, tc]);

  useEffect(() => {
    void load();
  }, [load]);

  function resetTaskFilters() {
    setStatusFilter("");
    setTaskId("");
    setDateFrom("");
    setDateTo("");
  }

  const hasActiveFilters = statusFilter !== "" || taskId.trim() !== "" || dateFrom !== "" || dateTo !== "";

  function openCreatePlugin() {
    setEditingPlugin(null);
    setPluginDrawerOpen(true);
    setErrMsg("");
    setMsg("");
  }

  function openEditPlugin(p: AdminPluginBundle) {
    setEditingPlugin(p);
    setPluginDrawerOpen(true);
    setErrMsg("");
    setMsg("");
  }

  function closePluginDrawer() {
    setPluginDrawerOpen(false);
    setEditingPlugin(null);
  }

  async function handlePluginSaved({ id }: { editing: boolean; id: string }) {
    closePluginDrawer();
    setMsg(fmtId("pluginSavedMsg", id));
    await load();
  }

  async function handleTestPlugin(id: string) {
    setErrMsg("");
    setMsg("");
    try {
      const report = await apiRequest<PluginContractReport>(`/api/v1/admin/plugins/${encodeURIComponent(id)}/test`, {
        method: "POST",
        body: {},
      });
      setTestReport({ id, report });
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("pluginTestFailed"));
    }
  }

  async function handleDeletePlugin(id: string) {
    setErrMsg("");
    setMsg("");
    try {
      await apiRequest(`/api/v1/admin/plugins/${encodeURIComponent(id)}`, { method: "DELETE" });
      setMsg(fmtId("pluginRemovedMsg", id));
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("pluginDeleteFailed"));
    }
  }

  async function handleCancelTask(id: string) {
    setErrMsg("");
    setMsg("");
    setCancellingId(id);
    try {
      await apiRequest(`/api/v1/admin/tasks/${encodeURIComponent(id)}/cancel`, { method: "POST" });
      setMsg(fmtId("taskCancelledMsg", id));
      setSelectedTask(null);
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("taskCancelFailed"));
    } finally {
      setCancellingId(null);
    }
  }

  const pluginCols: ColumnDef<AdminPluginBundle>[] = [
    { key: "id", header: ta("pluginIdLabel"), mono: true, cell: (r) => <span className="font-medium text-arco-text-1">{r.id}</span> },
    { key: "modality", header: ta("pluginModality"), cell: (r) => <Badge tone="accent">{adminModalityLabel(ta, r.modality)}</Badge> },
    { key: "version", header: ta("pluginColVersion"), mono: true, cell: (r) => r.version },
    { key: "sha256", header: ta("pluginColSha"), mono: true, cell: (r) => r.sha256.slice(0, 12) },
    { key: "enabled", header: ta("pluginColState"), cell: (r) => <Badge tone={r.enabled ? "healthy" : "neutral"}>{r.enabled ? ta("pluginEnabled") : ta("pluginDisabled")}</Badge> },
    {
      key: "actions",
      header: ta("pluginColActions"),
      align: "right",
      hideable: false,
      cell: (r) => (
        <div className="flex flex-wrap justify-end gap-1.5">
          <Button size="sm" variant="secondary" data-testid={`test-plugin-${r.id}`} onClick={() => void handleTestPlugin(r.id)}>
            <Play className="h-3 w-3" />
            <span>{ta("pluginTest")}</span>
          </Button>
          <Button size="sm" variant="ghost" onClick={() => openEditPlugin(r)}>{ta("edit")}</Button>
          <Button size="sm" variant="ghost" onClick={() => void handleDeletePlugin(r.id)} aria-label={`${ta("pluginDelete")} ${r.id}`}>
            <Trash2 className="h-3.5 w-3.5 text-arco-danger-6" />
          </Button>
        </div>
      ),
    },
  ];

  const taskCols: ColumnDef<AdminTaskWithDuration>[] = [
    { key: "id", header: ta("taskColId"), mono: true, sortable: true, sortValue: (r) => r.id, cell: (r) => r.id },
    { key: "model", header: ta("taskColModel"), mono: true, cell: (r) => r.model_id },
    { key: "plugin", header: ta("taskColPlugin"), mono: true, cell: (r) => r.plugin_id },
    {
      key: "status",
      header: ta("taskColStatus"),
      sortable: true,
      sortValue: (r) => r.status,
      cell: (r) => {
        const key = TASK_STATUS_KEY[r.status];
        return <Badge tone={taskTone(r.status)}>{key ? ta(key) : r.status}</Badge>;
      },
    },
    { key: "polls", header: ta("taskColPolls"), mono: true, align: "right", cell: (r) => String(r.poll_attempts) },
    {
      key: "duration",
      header: tc("catalogTaskDuration"),
      mono: true,
      align: "right",
      sortable: true,
      sortValue: (r) => r.duration_ms ?? 0,
      cell: (r) => `${r.duration_ms ?? 0}ms`,
    },
    {
      key: "created",
      header: ta("taskColCreated"),
      align: "right",
      sortable: true,
      sortValue: (r) => new Date(r.created_at).getTime(),
      cell: (r) => new Date(r.created_at).toLocaleString(),
    },
    {
      key: "action",
      header: ta("taskColAction"),
      align: "right",
      hideable: false,
      cell: (r) =>
        r.status === "queued" || r.status === "submitting" || r.status === "in_progress" ? (
          <Button
            size="sm"
            variant="ghost"
            onClick={(e) => {
              e.stopPropagation();
              void handleCancelTask(r.id);
            }}
          >
            <XCircle className="h-3.5 w-3.5 text-arco-danger-6" />
            <span>{ta("cancel")}</span>
          </Button>
        ) : (
          <span className="text-[12px] text-arco-text-3 tabular-mono">{r.error_code || "—"}</span>
        ),
    },
  ];

  return (
    <div className="mx-auto w-full max-w-[1320px] space-y-6 p-4 md:p-6">
      <AdminPageHeader
        section="plugins"
        actions={
          <Button variant="primary" data-testid="create-plugin" onClick={openCreatePlugin}>
            <Plus className="h-3.5 w-3.5" />
            <span>{ta("pluginNew")}</span>
          </Button>
        }
      />
      {msg ? <div className="rounded-arco-medium bg-arco-success-light-1 px-3 py-2 text-[14px] text-arco-success-6">{msg}</div> : null}
      {errMsg ? <div role="alert" className="rounded-arco-medium bg-arco-danger-light-1 px-3 py-2 text-[14px] text-arco-danger-6">{errMsg}</div> : null}

      {testReport ? (
        <Panel data-testid="plugin-test-report">
          <PanelHeader
            title={
              <span className="flex flex-wrap items-center gap-2">
                <Badge tone={testReport.report.passed ? "healthy" : "danger"}>
                  {testReport.report.passed ? ta("contractPass") : ta("contractFail")}
                </Badge>
                <span className="text-[14px] font-medium text-arco-text-1">
                  <span className="tabular-mono">{testReport.id}</span> · {ta("pluginStaged")}=
                  <span className="tabular-mono">{testReport.report.staged_assets}</span>
                </span>
              </span>
            }
            action={
              <Button size="sm" variant="ghost" onClick={() => setTestReport(null)}>
                {ta("pluginDismiss")}
              </Button>
            }
          />
          <div className="p-4 text-[14px] text-arco-text-2 md:p-5">
            {ta("pluginChecks")}: {testReport.report.checks.join(" · ")}
            {testReport.report.errors?.length ? ` | ${ta("pluginErrors")}: ${testReport.report.errors.join("; ")}` : ""}
          </div>
        </Panel>
      ) : null}

      <Panel>
        <PanelHeader
          title={ta("pluginsBundlesTitle")}
          action={<Badge>{ta("recordsCount").replace("{count}", String(plugins.length))}</Badge>}
        />
        <div className="p-4 md:p-5">
          <DataTable
            columns={pluginCols}
            rows={plugins}
            rowKey={(r) => r.id}
            emptyMessage={ta("pluginsEmpty")}
            framed={false}
            enableColumnToggle
          />
        </div>
      </Panel>

      <Panel>
        <PanelHeader
          title={ta("tasksTitle")}
          action={
            <Button size="sm" variant="secondary" onClick={() => void load()}>
              <RefreshCw className="h-3.5 w-3.5" />
              <span>{ta("refresh")}</span>
            </Button>
          }
        />
        <div className="space-y-4 p-4 md:p-5">
          <div className="grid grid-cols-1 gap-3 border-b border-arco-border-2 pb-4 sm:grid-cols-2 lg:grid-cols-4">
            <Select
              id="admin-task-status"
              label={ta("logsStatus")}
              value={statusFilter}
              onChange={setStatusFilter}
            >
              <SelectOption value="">{ta("tasksAllStates")}</SelectOption>
              {Object.entries(TASK_STATUS_KEY).map(([value, key]) => (
                <SelectOption key={value} value={value}>
                  {ta(key)}
                </SelectOption>
              ))}
            </Select>
            <Input
              id="admin-task-id"
              label={tc("catalogTaskId")}
              data-testid="admin-task-id"
              value={taskId}
              onChange={(e) => setTaskId(e.target.value)}
              placeholder={tc("catalogTaskIdPlaceholder")}
              className="tabular-mono"
            />
            <Input
              id="admin-task-from"
              type="date"
              label={ta("logsDateFrom")}
              data-testid="admin-task-from"
              value={dateFrom}
              onChange={(e) => setDateFrom(e.target.value)}
            />
            <Input
              id="admin-task-to"
              type="date"
              label={ta("logsDateTo")}
              data-testid="admin-task-to"
              value={dateTo}
              onChange={(e) => setDateTo(e.target.value)}
            />
          </div>
          <DataTable
            columns={taskCols}
            rows={tasks}
            rowKey={(r) => r.id}
            selectedKey={selectedTask?.id}
            onRowSelect={(row) => setSelectedTask(row)}
            emptyMessage={ta("tasksEmpty")}
            enableColumnToggle
            pageSize={50}
            pageSizeOptions={[20, 50, 100]}
            onResetFilters={resetTaskFilters}
            hasActiveFilters={hasActiveFilters}
            toolbarRight={<span className="text-[12px] text-arco-text-3">{ta("tableSortScopeHint")}</span>}
            framed={false}
          />
        </div>
      </Panel>

      <PluginFormDrawer
        open={pluginDrawerOpen}
        editing={editingPlugin}
        onClose={closePluginDrawer}
        onSaved={handlePluginSaved}
      />
      <TaskDetailDrawer
        task={selectedTask}
        cancelling={Boolean(selectedTask && cancellingId === selectedTask.id)}
        onClose={() => setSelectedTask(null)}
        onCancel={handleCancelTask}
      />
    </div>
  );
}
