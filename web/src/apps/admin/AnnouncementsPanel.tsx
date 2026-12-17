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
        setAnnMsg("Announcement updated.");
      } else {
        await apiRequest("/api/v1/admin/announcements", { method: "POST", body: payload });
        setAnnMsg("Announcement created.");
      }
      resetForm();
      await loadAnnouncements();
    } catch (err) {
      setAnnErr(err instanceof ApiError ? err.message : "Failed to save announcement");
    }
  }

  async function handleDelete(id: string) {
    setAnnErr("");
    setAnnMsg("");
    try {
      await apiRequest(`/api/v1/admin/announcements/${encodeURIComponent(id)}`, { method: "DELETE" });
      setAnnMsg("Announcement deleted.");
      if (editingId === id) resetForm();
      await loadAnnouncements();
    } catch (err) {
      setAnnErr(err instanceof ApiError ? err.message : "Failed to delete announcement");
    }
  }

  const cols: ColumnDef<AdminAnnouncement>[] = [
    {
      key: "title",
      header: "Announcement",
      cell: (r) => (
        <div className="min-w-0">
          <div className="font-medium text-primary">
            {r.pinned ? <Badge tone="accent" className="mr-1.5">Pinned</Badge> : null}
            {r.title}
          </div>
          <div className="max-w-[360px] truncate text-[11px] text-tertiary">{r.body}</div>
        </div>
      ),
    },
    { key: "level", header: "Level", cell: (r) => <Badge tone={levelTone(r.level)}>{r.level}</Badge> },
    {
      key: "state",
      header: "State",
      cell: (r) => <Badge tone={r.enabled ? "healthy" : "neutral"}>{r.enabled ? "Enabled" : "Disabled"}</Badge>,
    },
    {
      key: "window",
      header: "Window",
      mono: true,
      cell: (r) => (
        <span className="text-[11px] text-secondary">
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
          <Button size="sm" variant="ghost" aria-label={`Edit ${r.title}`} onClick={() => startEdit(r)}>
            <Pencil className="h-3.5 w-3.5 text-secondary" />
          </Button>
          <Button size="sm" variant="ghost" aria-label={`Delete ${r.title}`} onClick={() => void handleDelete(r.id)}>
            <Trash2 className="h-3.5 w-3.5 text-danger" />
          </Button>
        </div>
      ),
    },
  ];

  return (
    <div
      data-testid="announcements-panel"
      className="grid grid-cols-1 gap-5 xl:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]"
    >
      <div className="space-y-5">
        <Panel className="p-5">
          <div className="flex items-center gap-2">
            <Megaphone className="h-4 w-4 text-accent" />
            <h2 className="text-[14px] font-medium text-primary">
              {editingId ? "Edit Announcement" : "New Announcement"}
            </h2>
          </div>
          {annMsg ? <div className="mt-2 rounded-control border border-healthy-border bg-healthy-subtle px-3 py-1.5 text-[12px] text-healthy">{annMsg}</div> : null}
          {annErr ? <div role="alert" className="mt-2 rounded-control border border-danger-border bg-danger-subtle px-3 py-1.5 text-[12px] text-danger">{annErr}</div> : null}
          <form onSubmit={handleSave} className="mt-3 grid grid-cols-1 gap-3 md:grid-cols-3">
            <Input label="Title" value={title} onChange={(e) => setTitle(e.target.value)} required containerClassName="md:col-span-2" />
            <div className="flex flex-col gap-1.5">
              <label htmlFor="ann-level" className="text-[12px] font-medium text-secondary">Level</label>
              <select
                id="ann-level"
                value={level}
                onChange={(e) => setLevel(e.target.value as "info" | "warning" | "critical")}
                className="h-8 rounded-control border border-hairline bg-panel px-2 text-[13px] text-primary"
              >
                <option value="info">info</option>
                <option value="warning">warning</option>
                <option value="critical">critical</option>
              </select>
            </div>
            <div className="flex flex-col gap-1.5 md:col-span-3">
              <label htmlFor="ann-body" className="text-[12px] font-medium text-secondary">Body</label>
              <textarea
                id="ann-body"
                rows={3}
                value={body}
                onChange={(e) => setBody(e.target.value)}
                required
                className="rounded-control border border-hairline bg-panel p-2 text-[13px] text-primary"
              />
            </div>
            <Input label="Starts At (optional)" type="datetime-local" value={startsAt} onChange={(e) => setStartsAt(e.target.value)} className="tabular-mono" />
            <Input label="Ends At (optional)" type="datetime-local" value={endsAt} onChange={(e) => setEndsAt(e.target.value)} className="tabular-mono" />
            <div className="flex items-end gap-4 pb-1.5 text-[12px] text-secondary">
              <label className="flex items-center gap-2">
                <input type="checkbox" checked={pinned} onChange={(e) => setPinned(e.target.checked)} />
                <span>Pinned</span>
              </label>
              <label className="flex items-center gap-2">
                <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
                <span>Enabled</span>
              </label>
            </div>
            <div className="flex justify-end gap-2 md:col-span-3">
              {editingId ? <Button type="button" size="sm" variant="ghost" onClick={resetForm}>{ta("cancel")}</Button> : null}
              <Button type="submit" variant="primary" size="sm">
                <Plus className="h-3.5 w-3.5" />
                <span>{editingId ? "Update Announcement" : "Publish Announcement"}</span>
              </Button>
            </div>
          </form>
        </Panel>

        <Panel>
          <PanelHeader title="Announcements" action={<span className="text-[12px] text-tertiary tabular-mono">{items.length} records</span>} />
          <div className="overflow-x-auto p-3">
            <DataTable columns={cols} rows={items} rowKey={(r) => r.id} emptyMessage="No announcements published yet." className="border-0" />
          </div>
        </Panel>
      </div>

      <ConsoleModulesPanel />
    </div>
  );
}
