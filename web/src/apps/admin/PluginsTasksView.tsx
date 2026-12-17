import { Play, Plus, RefreshCw, Trash2, XCircle } from "lucide-react";
import { type FormEvent, useCallback, useEffect, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Input,
  Panel,
  PanelHeader,
  type ColumnDef,
} from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { AdminPageHeader } from "./AdminPageHeader";
import { adminModalityLabel } from "./adminEnums";
import { useAdminText, type AdminMessageKey } from "./i18n";
import { TaskDetailDrawer } from "./TaskDetailDrawer";
import type { AdminAsyncTask, AdminPluginBundle, PluginContractReport } from "./types";

const PLUGIN_TEMPLATE = `function manifest() {
  return { id: "custom-adapter", version: "1.0.0", modality: "image", endpoints: ["/v1/images/generations"], async: false, poll_interval_ms: 2000, timeout_sec: 120 };
}
function submit(ctx) {
  return { status: "completed", result: { model: ctx.model, data: [] }, usage: { images: 1 } };
}
function poll() { return { status: "completed" }; }
function cancel() { return { cancelled: true }; }
function normalizeUsage() { return { images: 1 }; }
module.exports = { manifest: manifest, submit: submit, poll: poll, cancel: cancel, normalizeUsage: normalizeUsage };`;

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
  const fmtId = (key: AdminMessageKey, id: string) => ta(key).replace("{id}", id);
  const [plugins, setPlugins] = useState<AdminPluginBundle[]>([]);
  const [tasks, setTasks] = useState<AdminAsyncTask[]>([]);
  const [statusFilter, setStatusFilter] = useState("");
  const [showEditor, setShowEditor] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [selectedTask, setSelectedTask] = useState<AdminAsyncTask | null>(null);
  const [cancellingId, setCancellingId] = useState<string | null>(null);

  const [pluginId, setPluginId] = useState("custom-adapter");
  const [version, setVersion] = useState("1.0.0");
  const [modality, setModality] = useState("image");
  const [sourceJs, setSourceJs] = useState(PLUGIN_TEMPLATE);
  const [enabled, setEnabled] = useState(true);

  const [testReport, setTestReport] = useState<{ id: string; report: PluginContractReport } | null>(null);
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    const taskPath = statusFilter
      ? `/api/v1/admin/tasks?status=${encodeURIComponent(statusFilter)}&limit=50`
      : "/api/v1/admin/tasks?limit=50";
    const [pRes, tRes] = await Promise.all([
      apiRequest<{ data: AdminPluginBundle[] }>("/api/v1/admin/plugins"),
      apiRequest<{ data: AdminAsyncTask[] }>(taskPath),
    ]);
    setPlugins(pRes.data ?? []);
    setTasks(tRes.data ?? []);
  }, [statusFilter]);

  useEffect(() => {
    void load();
  }, [load]);

  function openCreate() {
    setEditingId(null);
    setPluginId("custom-adapter");
    setVersion("1.0.0");
    setModality("image");
    setSourceJs(PLUGIN_TEMPLATE);
    setEnabled(true);
    setShowEditor(true);
    setErrMsg("");
  }

  function openEdit(p: AdminPluginBundle) {
    setEditingId(p.id);
    setPluginId(p.id);
    setVersion(p.version);
    setModality(p.modality);
    setSourceJs(p.source_js);
    setEnabled(p.enabled);
    setShowEditor(true);
    setErrMsg("");
  }

  async function handleSavePlugin(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setErrMsg("");
    setMsg("");
    try {
      const target = editingId ? `/api/v1/admin/plugins/${encodeURIComponent(editingId)}` : "/api/v1/admin/plugins";
      await apiRequest(target, {
        method: editingId ? "PUT" : "POST",
        body: {
          id: pluginId.trim(),
          version: version.trim(),
          modality,
          source_js: sourceJs,
          enabled,
        },
      });
      setShowEditor(false);
      setMsg(fmtId("pluginSavedMsg", pluginId.trim()));
      await load();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("pluginSaveFailed"));
    } finally {
      setBusy(false);
    }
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
    { key: "id", header: ta("pluginIdLabel"), mono: true, cell: (r) => <span className="font-medium text-primary">{r.id}</span> },
    { key: "modality", header: ta("pluginModality"), cell: (r) => <Badge tone="accent">{adminModalityLabel(ta, r.modality)}</Badge> },
    { key: "version", header: ta("pluginColVersion"), mono: true, cell: (r) => r.version },
    { key: "sha256", header: ta("pluginColSha"), mono: true, cell: (r) => r.sha256.slice(0, 12) },
    { key: "enabled", header: ta("pluginColState"), cell: (r) => <Badge tone={r.enabled ? "healthy" : "neutral"}>{r.enabled ? ta("pluginEnabled") : ta("pluginDisabled")}</Badge> },
    {
      key: "actions",
      header: ta("pluginColActions"),
      align: "right",
      cell: (r) => (
        <div className="flex justify-end gap-1.5">
          <Button size="sm" variant="secondary" data-testid={`test-plugin-${r.id}`} onClick={() => void handleTestPlugin(r.id)}>
            <Play className="h-3 w-3" />
            <span>{ta("pluginTest")}</span>
          </Button>
          <Button size="sm" variant="ghost" onClick={() => openEdit(r)}>{ta("edit")}</Button>
          <Button size="sm" variant="ghost" onClick={() => void handleDeletePlugin(r.id)} aria-label={`${ta("pluginDelete")} ${r.id}`}>
            <Trash2 className="h-3.5 w-3.5 text-danger" />
          </Button>
        </div>
      ),
    },
  ];

  const taskCols: ColumnDef<AdminAsyncTask>[] = [
    { key: "id", header: ta("taskColId"), mono: true, cell: (r) => r.id },
    { key: "model", header: ta("taskColModel"), mono: true, cell: (r) => r.model_id },
    { key: "plugin", header: ta("taskColPlugin"), mono: true, cell: (r) => r.plugin_id },
    {
      key: "status",
      header: ta("taskColStatus"),
      cell: (r) => {
        const key = TASK_STATUS_KEY[r.status];
        return <Badge tone={taskTone(r.status)}>{key ? ta(key) : r.status}</Badge>;
      },
    },
    { key: "polls", header: ta("taskColPolls"), mono: true, align: "right", cell: (r) => String(r.poll_attempts) },
    { key: "created", header: ta("taskColCreated"), align: "right", cell: (r) => new Date(r.created_at).toLocaleString() },
    {
      key: "action",
      header: ta("taskColAction"),
      align: "right",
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
            <XCircle className="h-3.5 w-3.5 text-danger" />
            <span>{ta("cancel")}</span>
          </Button>
        ) : (
          <span className="text-[12px] text-tertiary tabular-mono">{r.error_code || "—"}</span>
        ),
    },
  ];

  return (
    <div className="mx-auto max-w-[1320px] space-y-6 p-4 md:p-6">
      <AdminPageHeader section="plugins" />
      {msg ? <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[14px] text-healthy">{msg}</div> : null}
      {errMsg ? <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[14px] text-danger">{errMsg}</div> : null}

      {testReport ? (
        <Panel className="p-5" data-testid="plugin-test-report">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <Badge tone={testReport.report.passed ? "healthy" : "danger"}>
                {testReport.report.passed ? ta("contractPass") : ta("contractFail")}
              </Badge>
              <span className="text-[14px] font-medium text-primary">
                <span className="tabular-mono">{testReport.id}</span> · {ta("pluginStaged")}=
                <span className="tabular-mono">{testReport.report.staged_assets}</span>
              </span>
            </div>
            <Button size="sm" variant="ghost" onClick={() => setTestReport(null)}>{ta("pluginDismiss")}</Button>
          </div>
          <div className="mt-2 text-[14px] text-secondary">
            {ta("pluginChecks")}: {testReport.report.checks.join(" · ")}
            {testReport.report.errors?.length ? ` | ${ta("pluginErrors")}: ${testReport.report.errors.join("; ")}` : ""}
          </div>
        </Panel>
      ) : null}

      <Panel>
        <PanelHeader
          title={ta("pluginsBundlesTitle")}
          action={
            <Button size="sm" variant="primary" onClick={openCreate}>
              <Plus className="h-3.5 w-3.5" />
              <span>{ta("pluginNew")}</span>
            </Button>
          }
        />
        {showEditor ? (
          <form onSubmit={handleSavePlugin} className="space-y-4 border-b border-hairline p-5">
            <div className="grid grid-cols-1 gap-3 md:grid-cols-4">
              <Input label={ta("pluginIdLabel")} value={pluginId} onChange={(e) => setPluginId(e.target.value)} disabled={Boolean(editingId)} required className="tabular-mono" />
              <Input label={ta("pluginVersionLabel")} value={version} onChange={(e) => setVersion(e.target.value)} required className="tabular-mono" />
              <div className="flex flex-col gap-1.5">
                <label className="text-[12px] font-medium text-secondary">{ta("pluginModality")}</label>
                <select value={modality} onChange={(e) => setModality(e.target.value)} className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary">
                  <option value="image">{ta("modalityImage")}</option>
                  <option value="video">{ta("modalityVideo")}</option>
                  <option value="audio">{ta("modalityAudio")}</option>
                </select>
              </div>
              <label className="flex items-center gap-2 pt-5 text-[14px] text-secondary">
                <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
                <span>{ta("pluginEnabled")}</span>
              </label>
            </div>
            <div className="flex flex-col gap-1.5">
              <label className="text-[12px] font-medium text-secondary">{ta("pluginSourceLabel")}</label>
              <textarea
                rows={8}
                value={sourceJs}
                onChange={(e) => setSourceJs(e.target.value)}
                className="rounded-control border border-hairline bg-canvas p-2.5 text-[14px] text-primary tabular-mono"
                required
              />
            </div>
            <div className="flex justify-end gap-2">
              <Button type="button" variant="ghost" onClick={() => setShowEditor(false)}>{ta("cancel")}</Button>
              <Button type="submit" variant="primary" disabled={busy}>{busy ? ta("pluginValidating") : ta("pluginSave")}</Button>
            </div>
          </form>
        ) : null}
        <div className="overflow-x-auto p-4 md:p-5">
          <DataTable columns={pluginCols} rows={plugins} rowKey={(r) => r.id} emptyMessage={ta("pluginsEmpty")} framed={false} />
        </div>
      </Panel>

      <Panel>
        <PanelHeader
          title={ta("tasksTitle")}
          action={
            <div className="flex items-center gap-2">
              <select
                value={statusFilter}
                onChange={(e) => setStatusFilter(e.target.value)}
                className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
              >
                <option value="">{ta("tasksAllStates")}</option>
                {Object.entries(TASK_STATUS_KEY).map(([value, key]) => (
                  <option key={value} value={value}>{ta(key)}</option>
                ))}
              </select>
              <Button size="sm" variant="secondary" onClick={() => void load()}>
                <RefreshCw className="h-3.5 w-3.5" />
                <span>{ta("refresh")}</span>
              </Button>
            </div>
          }
        />
        <div className="overflow-x-auto p-4 md:p-5">
          <DataTable
            columns={taskCols}
            rows={tasks}
            rowKey={(r) => r.id}
            selectedKey={selectedTask?.id}
            onRowSelect={(row) => setSelectedTask(row)}
            emptyMessage={ta("tasksEmpty")}
            framed={false}
          />
        </div>
      </Panel>

      <TaskDetailDrawer
        task={selectedTask}
        cancelling={Boolean(selectedTask && cancellingId === selectedTask.id)}
        onClose={() => setSelectedTask(null)}
        onCancel={handleCancelTask}
      />
    </div>
  );
}
