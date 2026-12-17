import { Download } from "lucide-react";
import { useEffect, useState } from "react";
import { Badge, Button, CodeBlock, Drawer, Panel, SkeletonBar } from "@/components/ui";
import { useI18n } from "@/i18n";
import { ApiError, apiRequest } from "@/lib/api";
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

function MetaRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex items-baseline justify-between gap-3 border-b border-hairline py-1.5 text-[12px] last:border-b-0">
      <span className="shrink-0 text-secondary">{label}</span>
      <span className="min-w-0 truncate text-right text-primary tabular-mono">{value || "--"}</span>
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
  const [detail, setDetail] = useState<PortalTaskView | null>(null);
  const [loading, setLoading] = useState(false);
  const [errorMsg, setErrorMsg] = useState("");

  useEffect(() => {
    let active = true;
    if (!taskId) {
      setDetail(null);
      setLoading(false);
      setErrorMsg("");
      return;
    }
    setLoading(true);
    setErrorMsg("");
    apiRequest<PortalTaskView>(`/api/v1/portal/tasks/${encodeURIComponent(taskId)}`)
      .then((res) => {
        if (active) setDetail(res);
      })
      .catch((err) => {
        if (active) setErrorMsg(err instanceof ApiError ? err.message : "error");
      })
      .finally(() => {
        if (active) setLoading(false);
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
        <div role="alert" className="rounded-control border border-danger-border bg-danger-bg px-3 py-2 text-[12px] text-danger">
          {errorMsg === "error" ? t("portal.loadingFailed") : errorMsg}
        </div>
      ) : null}
      {detail ? (
        <div className="space-y-4">
          <Panel className="p-3">
            <div className="mb-1 flex items-center justify-between gap-2">
              <span className="text-[12px] font-medium text-primary">{t("portal.taskDetailTitle")}</span>
              <Badge tone={statusTone(detail.status)}>{detail.status}</Badge>
            </div>
            <MetaRow label={t("portal.taskId")} value={detail.id} />
            <MetaRow label={t("portal.taskModel")} value={detail.model} />
            <MetaRow label={t("portal.taskModality")} value={detail.modality} />
            <MetaRow label={t("portal.taskCreated")} value={new Date(detail.created_at).toLocaleString()} />
            <MetaRow label={t("portal.taskUpdated")} value={new Date(detail.updated_at).toLocaleString()} />
            <MetaRow label={t("portal.taskCompleted")} value={detail.completed_at ? new Date(detail.completed_at).toLocaleString() : "--"} />
            <MetaRow label={t("portal.taskError")} value={detail.error_code || "--"} />
            <MetaRow label={t("portal.taskErrorMessage")} value={detail.error_message || "--"} />
          </Panel>

          <div>
            <h3 className="mb-1.5 text-[12px] font-medium text-primary">{t("portal.taskResult")}</h3>
            {resultText ? (
              <CodeBlock code={resultText} copyLabel={t("common.copy")} copiedLabel={t("common.copied")} />
            ) : (
              <div className="rounded-control border border-hairline bg-canvas px-3 py-2.5 text-[12px] text-tertiary">
                {t("portal.taskResultEmpty")}
              </div>
            )}
          </div>

          <div>
            <h3 className="mb-2 text-[12px] font-medium text-primary">{t("portal.mediaGallery")}</h3>
            {media.length === 0 ? (
              <div className="rounded-control border border-hairline bg-canvas px-3 py-2.5 text-[12px] text-tertiary">
                {t("portal.mediaEmpty")}
              </div>
            ) : (
              <div className="space-y-3">
                {media.map((item) => {
                  const contentType = item.content_type.toLowerCase();
                  return (
                    <div key={item.id} className="space-y-2 rounded-control border border-hairline bg-canvas p-3">
                      {contentType.startsWith("image/") ? (
                        <img
                          src={item.url}
                          alt={item.id}
                          loading="lazy"
                          className="max-h-72 w-full rounded-control border border-hairline bg-canvas object-contain"
                        />
                      ) : contentType.startsWith("video/") ? (
                        <video controls src={item.url} className="w-full rounded-control border border-hairline bg-canvas" />
                      ) : contentType.startsWith("audio/") ? (
                        <audio controls src={item.url} className="w-full" />
                      ) : null}
                      <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-secondary">
                        <span className="truncate tabular-mono">
                          {item.content_type} · {formatSize(item.size_bytes)}
                        </span>
                        <Button size="sm" variant="secondary" asChild>
                          <a href={item.url} target="_blank" rel="noreferrer" download>
                            <Download className="h-3 w-3" />
                            <span>{t("portal.mediaDownload")}</span>
                          </a>
                        </Button>
                      </div>
                      <div className="text-[11px] text-tertiary tabular-mono">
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
