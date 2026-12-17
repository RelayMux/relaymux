import { Plus } from "lucide-react";
import { type FormEvent, useEffect, useRef, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { useAdminCatalogText } from "./catalogText";
import { useAdminText } from "./i18n";
import { adminEnumLabel } from "./adminEnums";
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

export function AnnouncementFormDrawer({
  open,
  editing,
  onClose,
  onSaved,
}: {
  open: boolean;
  editing: AdminAnnouncement | null;
  onClose: () => void;
  onSaved: (editing: boolean) => Promise<void> | void;
}) {
  const ta = useAdminText();
  const tc = useAdminCatalogText();
  const busyRef = useRef(false);
  const [title, setTitle] = useState("");
  const [body, setBody] = useState("");
  const [level, setLevel] = useState<"info" | "warning" | "critical">("info");
  const [pinned, setPinned] = useState(false);
  const [enabled, setEnabled] = useState(true);
  const [startsAt, setStartsAt] = useState("");
  const [endsAt, setEndsAt] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    setErrMsg("");
    if (!open) return;
    if (editing) {
      setTitle(editing.title);
      setBody(editing.body);
      setLevel(editing.level || "info");
      setPinned(Boolean(editing.pinned));
      setEnabled(Boolean(editing.enabled));
      setStartsAt(toLocalInput(editing.starts_at));
      setEndsAt(toLocalInput(editing.ends_at));
      return;
    }
    setTitle("");
    setBody("");
    setLevel("info");
    setPinned(false);
    setEnabled(true);
    setStartsAt("");
    setEndsAt("");
  }, [open, editing]);

  async function handleSave(e: FormEvent) {
    e.preventDefault();
    if (busyRef.current) return;
    setErrMsg("");
    busyRef.current = true;
    setBusy(true);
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
      if (editing) {
        await apiRequest(`/api/v1/admin/announcements/${encodeURIComponent(editing.id)}`, {
          method: "PUT",
          body: payload,
        });
      } else {
        await apiRequest("/api/v1/admin/announcements", { method: "POST", body: payload });
      }
      await onSaved(Boolean(editing));
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("annSaveFailed"));
    } finally {
      busyRef.current = false;
      setBusy(false);
    }
  }

  return (
    <Drawer
      open={open}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
      title={editing ? ta("annEditTitle") : ta("annNewTitle")}
      subtitle={tc("catalogAnnFormSubtitle")}
      footer={
        <>
          <Button type="button" variant="ghost" onClick={onClose} disabled={busy}>
            {ta("cancel")}
          </Button>
          <Button type="submit" form="announcement-form" variant="primary" loading={busy} disabled={busy}>
            {!editing ? <Plus className="h-3.5 w-3.5" /> : null}
            {editing ? ta("annUpdateBtn") : ta("annPublishBtn")}
          </Button>
        </>
      }
    >
      {errMsg ? (
        <div role="alert" className="mb-3 rounded-control border border-danger-border bg-danger-subtle px-3 py-1.5 text-[12px] text-danger">
          {errMsg}
        </div>
      ) : null}
      <form id="announcement-form" onSubmit={handleSave} className="grid grid-cols-1 gap-3">
        <Input
          id="announcement-title"
          label={ta("titleLabel")}
          value={title}
          onChange={(e) => setTitle(e.target.value)}
          required
        />
        <div className="flex flex-col gap-1.5">
          <label htmlFor="announcement-level" className="text-[12px] font-medium text-secondary">{ta("levelLabel")}</label>
          <select
            id="announcement-level"
            value={level}
            onChange={(e) => setLevel(e.target.value as "info" | "warning" | "critical")}
            className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
          >
            <option value="info">{adminEnumLabel(ta, "info")}</option>
            <option value="warning">{adminEnumLabel(ta, "warning")}</option>
            <option value="critical">{adminEnumLabel(ta, "critical")}</option>
          </select>
        </div>
        <div className="flex flex-col gap-1.5">
          <label htmlFor="announcement-body" className="text-[12px] font-medium text-secondary">{ta("bodyLabel")}</label>
          <textarea
            id="announcement-body"
            rows={4}
            value={body}
            onChange={(e) => setBody(e.target.value)}
            required
            className="rounded-control border border-hairline bg-panel p-2.5 text-[14px] text-primary"
          />
        </div>
        <Input
          id="announcement-starts-at"
          label={ta("startsAtLabel")}
          type="datetime-local"
          value={startsAt}
          onChange={(e) => setStartsAt(e.target.value)}
        />
        <Input
          id="announcement-ends-at"
          label={ta("endsAtLabel")}
          type="datetime-local"
          value={endsAt}
          onChange={(e) => setEndsAt(e.target.value)}
        />
        <div className="flex flex-wrap items-center gap-6 text-[14px] text-secondary">
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={pinned} onChange={(e) => setPinned(e.target.checked)} />
            <span>{ta("pinnedLabel")}</span>
          </label>
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
            <span>{ta("enabledLabel")}</span>
          </label>
        </div>
      </form>
    </Drawer>
  );
}
