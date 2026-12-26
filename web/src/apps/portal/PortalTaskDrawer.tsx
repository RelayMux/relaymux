import { useEffect, useRef, useState } from "react";
import { Badge, Button, CodeBlock, Drawer, Panel, SkeletonBar } from "@/components/ui";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { ApiError, apiRequest } from "@/lib/api";
import { formatDurationMs, resolveTaskDurationMs } from "./portal-format";
import { statusLabel } from "./portal-labels";
import { PortalMediaResultPlayer } from "./PortalMediaResultPlayer";
import type { PortalTaskView } from "./types";

function statusTone(status: string): "healthy" | "danger" | "neutral" | "warning" | "accent" {
  if (status === "completed") return "healthy";
  if (status === "failed") return "danger";
  if (status === "cancelled") return "neutral";
  if (status === "queued") return "warning";
  return "accent";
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
    <div className="flex items-baseline justify-between gap-3 border-b border-border py-2 text-[14px] last:border-b-0">
      <span className="shrink-0 text-fg-2">{label}</span>
      <span
        className={
          mono
            ? "min-w-0 truncate text-right text-fg tabular-mono"
            : "min-w-0 break-words text-right text-fg"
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
        <div role="alert" className="rounded-md border border-negative/20 bg-negative-bg px-3.5 py-2.5 text-[14px] text-negative-fg">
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
            <h3 className="mb-2 text-[14px] font-semibold text-fg">{t("portal.taskResult")}</h3>
            {resultText ? (
              <CodeBlock code={resultText} copyLabel={t("common.copy")} copiedLabel={t("common.copied")} />
            ) : (
              <div className="rounded-md bg-hover px-3.5 py-3 text-[14px] text-fg-3">
                {t("portal.taskResultEmpty")}
              </div>
            )}
          </div>

          <div>
            <h3 className="mb-2 text-[14px] font-semibold text-fg">{t("portal.mediaGallery")}</h3>
            {media.length === 0 ? (
              <div className="rounded-md bg-hover px-3.5 py-3 text-[14px] text-fg-3">
                {t("portal.mediaEmpty")}
              </div>
            ) : (
              <div className="grid gap-3 [grid-template-columns:repeat(auto-fit,minmax(min(100%,13rem),1fr))]">
                {media.map((item) => (
                  <PortalMediaResultPlayer
                    key={item.id}
                    id={item.id}
                    url={item.url}
                    contentType={item.content_type}
                    sizeBytes={item.size_bytes}
                    expiresAt={item.expires_at}
                    expired={!item.url}
                    downloadLabel={t("portal.mediaDownload")}
                    expiresLabel={t("portal.mediaExpires")}
                    alt={item.id}
                  />
                ))}
              </div>
            )}
          </div>
        </div>
      ) : null}
    </Drawer>
  );
}
