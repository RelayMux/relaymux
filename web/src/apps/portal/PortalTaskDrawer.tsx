import { Download } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Badge, Button, CodeBlock, Drawer, Panel, SkeletonBar } from "@/components/ui";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { ApiError, apiRequest } from "@/lib/api";
import { formatDurationMs, resolveTaskDurationMs } from "./portal-format";
import { statusLabel } from "./portal-labels";
import type { PortalTaskView } from "./types";

function statusTone(status: string): "healthy" | "danger" | "neutral" | "warning" | "accent" {
  if (status === "completed") return "healthy";
  if (status === "failed") return "danger";
  if (status === "cancelled") return "neutral";
  if (status === "queued") return "warning";
  return "accent";
}

function formatSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
  if (bytes >= 1_048_576) return `${(bytes / 1_048_576).toFixed(1)} MB`;
  if (bytes >= 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${bytes} B`;
}

function prettyResult(raw: unknown): string {
  if (raw === undefined || raw === null || raw === "") return "";
  if (typeof raw === "string") {
    try {
      return JSON.stringify(JSON.parse(raw), null, 2);
    } catch {
      return raw;
    }
  }
  try {
    return JSON.stringify(raw, null, 2);
  } catch {
    return String(raw);
  }
}

function MetaRow({ label, value, mono = false }: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="flex items-baseline justify-between gap-3 border-b border-arco-border-2 py-2 text-[14px] last:border-b-0">
      <span className="shrink-0 text-arco-text-2">{label}</span>
      <span
        className={
          mono
            ? "min-w-0 truncate text-right text-arco-text-1 tabular-mono"
            : "min-w-0 break-words text-right text-arco-text-1"
        }
      >
        {value || "--"}
      </span>
    </div>
  );
}

export function PortalTaskDrawer({
  taskId,
  refreshKey,
  cancelling,
  onClose,
  onCancelTask,
}: {
  taskId: string | null;
  refreshKey: number;
  cancelling: boolean;
  onClose: () => void;
  onCancelTask: (id: string) => void;
}) {
  const { t } = useI18n();
  const tx = useSurfaceText();
  const [detail, setDetail] = useState<PortalTaskView | null>(null);
  const [loading, setLoading] = useState(false);
  const [errorMsg, setErrorMsg] = useState("");
  const detailSeq = useRef(0);

  useEffect(() => {
    let active = true;
    const seq = ++detailSeq.current;
    if (!taskId) {
      setDetail(null);
      setLoading(false);
      setErrorMsg("");
      return;
    }
    setDetail((prev) => (prev && prev.id === taskId ? prev : null));
    setLoading(true);
    setErrorMsg("");
    apiRequest<PortalTaskView>(`/api/v1/portal/tasks/${encodeURIComponent(taskId)}`)
      .then((res) => {
        if (active && seq === detailSeq.current) setDetail(res);
      })
      .catch((err) => {
        if (active && seq === detailSeq.current) {
          setErrorMsg(err instanceof ApiError ? err.message : "error");
        }
      })
      .finally(() => {
        if (active && seq === detailSeq.current) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [taskId, refreshKey]);

  const cancellable =
    detail !== null &&
    (detail.status === "queued" || detail.status === "submitting" || detail.status === "in_progress");
  const resultText = detail ? prettyResult(detail.result) : "";
  const media = detail?.media ?? [];

  return (
    <Drawer
      open={Boolean(taskId)}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t("portal.taskDetailTitle")}
      subtitle={taskId ?? undefined}
      footer={
        cancellable ? (
          <Button variant="danger" disabled={cancelling} onClick={() => onCancelTask(detail.id)}>
            {cancelling ? t("portal.taskCancelling") : t("portal.taskCancel")}
          </Button>
        ) : undefined
      }
    >
      {loading && !detail ? (
        <div className="space-y-3">
          <SkeletonBar className="h-5 w-1/2" />
          <SkeletonBar className="h-24 w-full" />
          <SkeletonBar className="h-32 w-full" />
        </div>
      ) : null}
      {errorMsg ? (
        <div role="alert" className="rounded-arco-medium border border-arco-danger-light-2 bg-arco-danger-light-1 px-3.5 py-2.5 text-[14px] text-arco-danger-6">
          {errorMsg === "error" ? t("portal.loadingFailed") : errorMsg}
        </div>
      ) : null}
      {detail ? (
        <div className="space-y-5">
          <Panel bodyPadding="default">
            <div className="mb-2 flex justify-end">
              <Badge tone={statusTone(detail.status)} className="text-[12px]">
                {statusLabel(detail.status, tx)}
              </Badge>
            </div>
            <MetaRow label={t("portal.taskId")} value={detail.id} mono />
            <MetaRow label={t("portal.taskModel")} value={detail.model} mono />
            <MetaRow label={t("portal.taskModality")} value={detail.modality} mono />
            <MetaRow label={t("portal.taskCreated")} value={new Date(detail.created_at).toLocaleString()} />
            <MetaRow label={t("portal.taskUpdated")} value={new Date(detail.updated_at).toLocaleString()} />
            <MetaRow label={t("portal.taskCompleted")} value={detail.completed_at ? new Date(detail.completed_at).toLocaleString() : "--"} />
            <MetaRow label={tx("surface.taskDuration")} value={formatDurationMs(resolveTaskDurationMs(detail))} mono />
            <MetaRow label={t("portal.taskError")} value={detail.error_code || "--"} mono />
            <MetaRow label={t("portal.taskErrorMessage")} value={detail.error_message || "--"} />
          </Panel>

          <div>
            <h3 className="mb-2 text-[14px] font-semibold text-arco-text-1">{t("portal.taskResult")}</h3>
            {resultText ? (
              <CodeBlock code={resultText} copyLabel={t("common.copy")} copiedLabel={t("common.copied")} />
            ) : (
              <div className="rounded-arco-medium bg-arco-fill-2 px-3.5 py-3 text-[14px] text-arco-text-3">
                {t("portal.taskResultEmpty")}
              </div>
            )}
          </div>

          <div>
            <h3 className="mb-2 text-[14px] font-semibold text-arco-text-1">{t("portal.mediaGallery")}</h3>
            {media.length === 0 ? (
              <div className="rounded-arco-medium bg-arco-fill-2 px-3.5 py-3 text-[14px] text-arco-text-3">
                {t("portal.mediaEmpty")}
              </div>
            ) : (
              <div className="space-y-3">
                {media.map((item) => {
                  const contentType = item.content_type.toLowerCase();
                  return (
                    <div key={item.id} className="space-y-2 rounded-arco-medium bg-arco-fill-2 p-4">
                      {contentType.startsWith("image/") ? (
                        <img
                          src={item.url}
                          alt={item.id}
                          loading="lazy"
                          className="max-h-72 w-full rounded-arco-medium bg-arco-fill-1 object-contain"
                        />
                      ) : contentType.startsWith("video/") ? (
                        <video controls src={item.url} className="w-full rounded-arco-medium bg-arco-fill-1" />
                      ) : contentType.startsWith("audio/") ? (
                        <audio controls src={item.url} className="w-full" />
                      ) : null}
                      <div className="flex flex-wrap items-center justify-between gap-2 text-[12px] text-arco-text-2">
                        <span className="truncate">
                          <span className="tabular-mono">{item.content_type}</span> ·{" "}
                          <span className="tabular-mono">{formatSize(item.size_bytes)}</span>
                        </span>
                        <Button
                          variant="secondary"
                          href={item.url}
                          target="_blank"
                          rel="noreferrer"
                          download
                        >
                          <Download className="h-3.5 w-3.5" />
                          <span>{t("portal.mediaDownload")}</span>
                        </Button>
                      </div>
                      <div className="text-[12px] text-arco-text-3">
                        {t("portal.mediaExpires")}: {item.expires_at ? new Date(item.expires_at).toLocaleString() : "--"}
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
          </div>
        </div>
      ) : null}
    </Drawer>
  );
}
