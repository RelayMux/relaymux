import { Megaphone, Pencil, Plus, Trash2 } from "lucide-react";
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
import { adminEnumLabel } from "./adminEnums";
import { ConsoleModulesPanel } from "./ConsoleModulesPanel";
import { useAdminText } from "./i18n";
import type { AdminAnnouncement } from "./types";

function toLocalInput(iso?: string | null): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function toIsoOrNull(local: string): string | null {
  if (!local.trim()) return null;
  const d = new Date(local);
  return Number.isNaN(d.getTime()) ? null : d.toISOString();
}

function levelTone(level: string): "accent" | "warning" | "danger" {
  if (level === "critical") return "danger";
  if (level === "warning") return "warning";
  return "accent";
}

export function AnnouncementsPanel() {
  const ta = useAdminText();
  const [items, setItems] = useState<AdminAnnouncement[]>([]);
  const [annMsg, setAnnMsg] = useState("");
  const [annErr, setAnnErr] = useState("");
  const [editingId, setEditingId] = useState<string | null>(null);
  const [title, setTitle] = useState("");
  const [body, setBody] = useState("");
  const [level, setLevel] = useState<"info" | "warning" | "critical">("info");
  const [pinned, setPinned] = useState(false);
  const [enabled, setEnabled] = useState(true);
  const [startsAt, setStartsAt] = useState("");
  const [endsAt, setEndsAt] = useState("");

  const loadAnnouncements = useCallback(async () => {
    const res = await apiRequest<{ data: AdminAnnouncement[] }>("/api/v1/admin/announcements");
    setItems(res.data ?? []);
  }, []);

  useEffect(() => {
    void loadAnnouncements();
  }, [loadAnnouncements]);

  function resetForm() {
    setEditingId(null);
    setTitle("");
    setBody("");
    setLevel("info");
    setPinned(false);
    setEnabled(true);
    setStartsAt("");
    setEndsAt("");
  }

  function startEdit(a: AdminAnnouncement) {
    setEditingId(a.id);
    setTitle(a.title);
    setBody(a.body);
    setLevel(a.level || "info");
    setPinned(Boolean(a.pinned));
    setEnabled(Boolean(a.enabled));
    setStartsAt(toLocalInput(a.starts_at));
    setEndsAt(toLocalInput(a.ends_at));
    setAnnErr("");
    setAnnMsg("");
  }

  async function handleSave(e: FormEvent) {
    e.preventDefault();
    setAnnErr("");
    setAnnMsg("");
    try {
      const payload = {
        title: title.trim(),
        body: body.trim(),
        level,
        pinned,
        enabled,
        starts_at: toIsoOrNull(startsAt),
        ends_at: toIsoOrNull(endsAt),
      };
      if (editingId) {
        await apiRequest(`/api/v1/admin/announcements/${encodeURIComponent(editingId)}`, {
          method: "PUT",
          body: payload,
        });
        setAnnMsg(ta("annUpdatedMsg"));
      } else {
        await apiRequest("/api/v1/admin/announcements", { method: "POST", body: payload });
        setAnnMsg(ta("annCreatedMsg"));
      }
      resetForm();
      await loadAnnouncements();
    } catch (err) {
      setAnnErr(err instanceof ApiError ? err.message : ta("annSaveFailed"));
    }
  }

  async function handleDelete(id: string) {
    setAnnErr("");
    setAnnMsg("");
    try {
      await apiRequest(`/api/v1/admin/announcements/${encodeURIComponent(id)}`, { method: "DELETE" });
      setAnnMsg(ta("annDeletedMsg"));
      if (editingId === id) resetForm();
      await loadAnnouncements();
    } catch (err) {
      setAnnErr(err instanceof ApiError ? err.message : ta("annDeleteFailed"));
    }
  }

  const cols: ColumnDef<AdminAnnouncement>[] = [
    {
      key: "title",
      header: ta("annCol"),
      cell: (r) => (
        <div className="min-w-0">
          <div className="font-medium text-primary">
            {r.pinned ? <Badge tone="accent" className="mr-1.5">{ta("pinnedLabel")}</Badge> : null}
            {r.title}
          </div>
          <div className="max-w-[360px] truncate text-[12px] text-tertiary">{r.body}</div>
        </div>
      ),
    },
    { key: "level", header: ta("levelLabel"), cell: (r) => <Badge tone={levelTone(r.level)}>{adminEnumLabel(ta, r.level)}</Badge> },
    {
      key: "state",
      header: ta("stateCol"),
      cell: (r) => <Badge tone={r.enabled ? "healthy" : "neutral"}>{r.enabled ? ta("enabledLabel") : ta("disabledLabel")}</Badge>,
    },
    {
      key: "window",
      header: ta("windowCol"),
      cell: (r) => (
        <span className="text-[12px] text-secondary">
          {r.starts_at ? new Date(r.starts_at).toLocaleString() : "--"} →{" "}
          {r.ends_at ? new Date(r.ends_at).toLocaleString() : "--"}
        </span>
      ),
    },
    {
      key: "actions",
      header: "",
      align: "right",
      cell: (r) => (
        <div className="flex justify-end gap-1">
          <Button size="sm" variant="ghost" aria-label={ta("ariaEditName").replace("{name}", r.title)} onClick={() => startEdit(r)}>
            <Pencil className="h-3.5 w-3.5 text-secondary" />
          </Button>
          <Button size="sm" variant="ghost" aria-label={ta("ariaDeleteName").replace("{name}", r.title)} onClick={() => void handleDelete(r.id)}>
            <Trash2 className="h-3.5 w-3.5 text-danger" />
          </Button>
        </div>
      ),
    },
  ];

  return (
    <div
      data-testid="announcements-panel"
      className="grid grid-cols-1 gap-6 xl:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]"
    >
      <div className="space-y-6">
        <Panel className="p-5">
          <div className="flex items-center gap-2">
            <Megaphone className="h-4 w-4 text-accent" />
            <h2 className="text-[16px] font-semibold text-primary">
              {editingId ? ta("annEditTitle") : ta("annNewTitle")}
            </h2>
          </div>
          {annMsg ? <div className="mt-2 rounded-control border border-healthy-border bg-healthy-subtle px-3 py-1.5 text-[14px] text-healthy">{annMsg}</div> : null}
          {annErr ? <div role="alert" className="mt-2 rounded-control border border-danger-border bg-danger-subtle px-3 py-1.5 text-[14px] text-danger">{annErr}</div> : null}
          <form onSubmit={handleSave} className="mt-4 grid grid-cols-1 gap-3 md:grid-cols-3">
            <Input label={ta("titleLabel")} value={title} onChange={(e) => setTitle(e.target.value)} required containerClassName="md:col-span-2" />
            <div className="flex flex-col gap-1.5">
              <label htmlFor="ann-level" className="text-[12px] font-medium text-secondary">{ta("levelLabel")}</label>
              <select
                id="ann-level"
                value={level}
                onChange={(e) => setLevel(e.target.value as "info" | "warning" | "critical")}
                className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
              >
                <option value="info">{adminEnumLabel(ta, "info")}</option>
                <option value="warning">{adminEnumLabel(ta, "warning")}</option>
                <option value="critical">{adminEnumLabel(ta, "critical")}</option>
              </select>
            </div>
            <div className="flex flex-col gap-1.5 md:col-span-3">
              <label htmlFor="ann-body" className="text-[12px] font-medium text-secondary">{ta("bodyLabel")}</label>
              <textarea
                id="ann-body"
                rows={3}
                value={body}
                onChange={(e) => setBody(e.target.value)}
                required
                className="rounded-control border border-hairline bg-panel p-2.5 text-[14px] text-primary"
              />
            </div>
            <Input label={ta("startsAtLabel")} type="datetime-local" value={startsAt} onChange={(e) => setStartsAt(e.target.value)} />
            <Input label={ta("endsAtLabel")} type="datetime-local" value={endsAt} onChange={(e) => setEndsAt(e.target.value)} />
            <div className="flex items-end gap-4 pb-1.5 text-[14px] text-secondary">
              <label className="flex items-center gap-2">
                <input type="checkbox" checked={pinned} onChange={(e) => setPinned(e.target.checked)} />
                <span>{ta("pinnedLabel")}</span>
              </label>
              <label className="flex items-center gap-2">
                <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
                <span>{ta("enabledLabel")}</span>
              </label>
            </div>
            <div className="flex justify-end gap-2 md:col-span-3">
              {editingId ? <Button type="button" size="sm" variant="ghost" onClick={resetForm}>{ta("cancel")}</Button> : null}
              <Button type="submit" variant="primary" size="sm">
                <Plus className="h-3.5 w-3.5" />
                <span>{editingId ? ta("annUpdateBtn") : ta("annPublishBtn")}</span>
              </Button>
            </div>
          </form>
        </Panel>

        <Panel>
          <PanelHeader title={ta("annListTitle")} action={<span className="text-[12px] text-tertiary">{ta("recordsCount").replace("{count}", String(items.length))}</span>} />
          <div className="overflow-x-auto p-4 md:p-5">
            <DataTable columns={cols} rows={items} rowKey={(r) => r.id} emptyMessage={ta("annEmpty")} framed={false} />
          </div>
        </Panel>
      </div>

      <ConsoleModulesPanel />
    </div>
  );
}
