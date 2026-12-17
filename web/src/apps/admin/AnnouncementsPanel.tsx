import { Pencil, Plus, Trash2 } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import {
  Badge,
  Button,
  DataTable,
  Panel,
  PanelHeader,
  type ColumnDef,
} from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { adminEnumLabel } from "./adminEnums";
import { AnnouncementFormDrawer } from "./AnnouncementFormDrawer";
import { ConsoleModulesPanel } from "./ConsoleModulesPanel";
import { useAdminText } from "./i18n";
import type { AdminAnnouncement } from "./types";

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
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [editingAnnouncement, setEditingAnnouncement] = useState<AdminAnnouncement | null>(null);

  const loadAnnouncements = useCallback(async () => {
    const res = await apiRequest<{ data: AdminAnnouncement[] }>("/api/v1/admin/announcements");
    setItems(res.data ?? []);
  }, []);

  useEffect(() => {
    void loadAnnouncements();
  }, [loadAnnouncements]);

  function openCreate() {
    setEditingAnnouncement(null);
    setDrawerOpen(true);
    setAnnErr("");
    setAnnMsg("");
  }

  function openEdit(a: AdminAnnouncement) {
    setEditingAnnouncement(a);
    setDrawerOpen(true);
    setAnnErr("");
    setAnnMsg("");
  }

  function closeDrawer() {
    setDrawerOpen(false);
    setEditingAnnouncement(null);
  }

  async function handleSaved(editing: boolean) {
    closeDrawer();
    setAnnMsg(ta(editing ? "annUpdatedMsg" : "annCreatedMsg"));
    await loadAnnouncements();
  }

  async function handleDelete(id: string) {
    setAnnErr("");
    setAnnMsg("");
    try {
      await apiRequest(`/api/v1/admin/announcements/${encodeURIComponent(id)}`, { method: "DELETE" });
      setAnnMsg(ta("annDeletedMsg"));
      if (editingAnnouncement?.id === id) closeDrawer();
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
          <div className="font-medium text-arco-text-1">
            {r.pinned ? <Badge tone="accent" className="mr-1.5">{ta("pinnedLabel")}</Badge> : null}
            {r.title}
          </div>
          <div className="max-w-[360px] truncate text-[12px] text-arco-text-3">{r.body}</div>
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
        <span className="text-[12px] text-arco-text-2">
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
          <Button size="sm" variant="ghost" aria-label={ta("ariaEditName").replace("{name}", r.title)} onClick={() => openEdit(r)}>
            <Pencil className="h-3.5 w-3.5 text-arco-text-2" />
          </Button>
          <Button size="sm" variant="ghost" aria-label={ta("ariaDeleteName").replace("{name}", r.title)} onClick={() => void handleDelete(r.id)}>
            <Trash2 className="h-3.5 w-3.5 text-arco-danger-6" />
          </Button>
        </div>
      ),
    },
  ];

  return (
    <>
      <div
        data-testid="announcements-panel"
        className="grid grid-cols-1 gap-6 xl:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]"
      >
        <div className="space-y-6">
          {annMsg ? <div className="rounded-arco-medium bg-arco-success-light-1 px-3 py-2 text-[14px] text-arco-success-6">{annMsg}</div> : null}
          {annErr ? <div role="alert" className="rounded-arco-medium bg-arco-danger-light-1 px-3 py-2 text-[14px] text-arco-danger-6">{annErr}</div> : null}
          <Panel>
            <PanelHeader
              title={ta("annListTitle")}
              action={
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-[12px] text-arco-text-3">{ta("recordsCount").replace("{count}", String(items.length))}</span>
                  <Button size="sm" variant="primary" data-testid="create-announcement" onClick={openCreate}>
                    <Plus className="h-3.5 w-3.5" />
                    <span>{ta("annNewTitle")}</span>
                  </Button>
                </div>
              }
            />
            <div className="p-4 md:p-5">
              <DataTable
                columns={cols}
                rows={items}
                rowKey={(r) => r.id}
                emptyMessage={ta("annEmpty")}
                framed={false}
                enableColumnToggle
              />
            </div>
          </Panel>
        </div>
        <ConsoleModulesPanel />
      </div>
      <AnnouncementFormDrawer
        open={drawerOpen}
        editing={editingAnnouncement}
        onClose={closeDrawer}
        onSaved={handleSaved}
      />
    </>
  );
}
