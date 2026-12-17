import { type FormEvent, useEffect, useRef, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { useAdminCatalogText } from "./catalogText";
import { useAdminText } from "./i18n";
import type { AdminPluginBundle } from "./types";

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

export function PluginFormDrawer({
  open,
  editing,
  onClose,
  onSaved,
}: {
  open: boolean;
  editing: AdminPluginBundle | null;
  onClose: () => void;
  onSaved: (result: { editing: boolean; id: string }) => Promise<void> | void;
}) {
  const ta = useAdminText();
  const tc = useAdminCatalogText();
  const busyRef = useRef(false);
  const [pluginId, setPluginId] = useState("custom-adapter");
  const [version, setVersion] = useState("1.0.0");
  const [modality, setModality] = useState("image");
  const [sourceJs, setSourceJs] = useState(PLUGIN_TEMPLATE);
  const [enabled, setEnabled] = useState(true);
  const [errMsg, setErrMsg] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    setErrMsg("");
    if (!open) return;
    if (editing) {
      setPluginId(editing.id);
      setVersion(editing.version);
      setModality(editing.modality);
      setSourceJs(editing.source_js);
      setEnabled(editing.enabled);
      return;
    }
    setPluginId("custom-adapter");
    setVersion("1.0.0");
    setModality("image");
    setSourceJs(PLUGIN_TEMPLATE);
    setEnabled(true);
  }, [open, editing]);

  async function handleSavePlugin(e: FormEvent) {
    e.preventDefault();
    if (busyRef.current) return;
    setErrMsg("");
    busyRef.current = true;
    setBusy(true);
    const id = pluginId.trim();
    try {
      const target = editing ? `/api/v1/admin/plugins/${encodeURIComponent(editing.id)}` : "/api/v1/admin/plugins";
      await apiRequest(target, {
        method: editing ? "PUT" : "POST",
        body: {
          id,
          version: version.trim(),
          modality,
          source_js: sourceJs,
          enabled,
        },
      });
      await onSaved({ editing: Boolean(editing), id });
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("pluginSaveFailed"));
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
      title={editing ? tc("catalogPluginEditTitle").replace("{id}", editing.id) : tc("catalogPluginNewTitle")}
      subtitle={tc("catalogPluginFormSubtitle")}
      className="max-w-[680px]"
      footer={
        <>
          <Button type="button" variant="ghost" onClick={onClose} disabled={busy}>
            {ta("cancel")}
          </Button>
          <Button type="submit" form="plugin-form" variant="primary" loading={busy} disabled={busy}>
            {busy ? ta("pluginValidating") : ta("pluginSave")}
          </Button>
        </>
      }
    >
      {errMsg ? (
        <div role="alert" className="mb-3 rounded-control border border-danger-border bg-danger-subtle px-3 py-1.5 text-[12px] text-danger">
          {errMsg}
        </div>
      ) : null}
      <form id="plugin-form" onSubmit={handleSavePlugin} className="space-y-4">
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Input
            id="plugin-id"
            label={ta("pluginIdLabel")}
            value={pluginId}
            onChange={(e) => setPluginId(e.target.value)}
            disabled={Boolean(editing)}
            required
            className="tabular-mono"
          />
          <Input
            id="plugin-version"
            label={ta("pluginVersionLabel")}
            value={version}
            onChange={(e) => setVersion(e.target.value)}
            required
            className="tabular-mono"
          />
          <div className="flex flex-col gap-1.5">
            <label htmlFor="plugin-modality" className="text-[12px] font-medium text-secondary">{ta("pluginModality")}</label>
            <select
              id="plugin-modality"
              value={modality}
              onChange={(e) => setModality(e.target.value)}
              className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
            >
              <option value="image">{ta("modalityImage")}</option>
              <option value="video">{ta("modalityVideo")}</option>
              <option value="audio">{ta("modalityAudio")}</option>
            </select>
          </div>
          <label className="flex items-center gap-2 self-end pb-2 text-[14px] text-secondary">
            <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
            <span>{ta("pluginEnabled")}</span>
          </label>
        </div>
        <div className="flex flex-col gap-1.5">
          <label htmlFor="plugin-source" className="text-[12px] font-medium text-secondary">{ta("pluginSourceLabel")}</label>
          <textarea
            id="plugin-source"
            rows={12}
            value={sourceJs}
            onChange={(e) => setSourceJs(e.target.value)}
            className="rounded-control border border-hairline bg-canvas p-2.5 text-[14px] text-primary tabular-mono"
            required
          />
        </div>
      </form>
    </Drawer>
  );
}
