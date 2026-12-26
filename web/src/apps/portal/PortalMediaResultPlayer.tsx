import { AlertTriangle, Download } from "lucide-react";
import { useEffect, useState } from "react";
import { Button } from "@/components/ui";
import { usePlaygroundText } from "@/i18n/playground";

function formatMediaSize(bytes?: number): string {
  if (bytes === undefined || !Number.isFinite(bytes) || bytes <= 0) return "--";
  if (bytes >= 1_048_576) return `${(bytes / 1_048_576).toFixed(1)} MB`;
  if (bytes >= 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${Math.round(bytes)} B`;
}

export interface PortalMediaResultPlayerProps {
  id: string;
  url?: string;
  contentType: string;
  sizeBytes?: number;
  expiresAt?: string;
  expired?: boolean;
  downloadName?: string;
  downloadLabel?: string;
  expiresLabel?: string;
  alt?: string;
  testId?: string;
}

export function PortalMediaResultPlayer({
  id,
  url,
  contentType,
  sizeBytes,
  expiresAt,
  expired = false,
  downloadName,
  downloadLabel,
  expiresLabel,
  alt,
  testId,
}: PortalMediaResultPlayerProps) {
  const tx = usePlaygroundText();
  const [loadError, setLoadError] = useState(false);

  useEffect(() => {
    setLoadError(false);
  }, [url, expired]);

  const normalizedType = contentType.trim().toLowerCase();
  const isImage = normalizedType.startsWith("image/");
  const isVideo = normalizedType.startsWith("video/");
  const isAudio = normalizedType.startsWith("audio/");
  const isBlob = Boolean(url?.startsWith("blob:"));
  const isUnavailable = expired || !url;

  return (
    <figure
      data-testid={testId ?? `media-result-${id}`}
      className="m-0 min-w-0 space-y-2 rounded-xl border border-border bg-card p-3"
    >
      {isUnavailable ? (
        <div
          role="alert"
          data-testid="media-expired-notice"
          className="flex items-start gap-2 rounded-md border border-warning/30 bg-warning-bg px-3 py-2.5 text-[13px] text-warning-fg"
        >
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
          <div className="min-w-0 space-y-0.5">
            <p className="m-0 font-semibold">{tx("playground.mediaExpiredTitle")}</p>
            <p className="m-0 text-[12px] opacity-90">{tx("playground.mediaExpiredDesc")}</p>
          </div>
        </div>
      ) : loadError ? (
        <div
          role="alert"
          data-testid="media-load-error"
          className="flex items-start gap-2 rounded-md border border-negative/20 bg-negative-bg px-3 py-2.5 text-[13px] text-negative-fg"
        >
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
          <p className="m-0 min-w-0">{tx("playground.mediaLoadFailed")}</p>
        </div>
      ) : isImage ? (
        <img
          src={url}
          alt={alt ?? id}
          loading="lazy"
          onError={() => setLoadError(true)}
          className="max-h-72 w-full rounded-md bg-surface object-contain"
        />
      ) : isVideo ? (
        <video
          controls
          src={url}
          preload="metadata"
          onError={() => setLoadError(true)}
          className="max-h-96 w-full rounded-md bg-surface"
        />
      ) : isAudio ? (
        <audio
          controls
          src={url}
          preload="metadata"
          onError={() => setLoadError(true)}
          className="w-full"
        />
      ) : (
        <div className="rounded-md bg-surface px-3 py-2.5 text-[12px] text-fg-2">
          {tx("playground.mediaNoPreview")}
        </div>
      )}

      <figcaption className="flex flex-wrap items-center justify-between gap-2 text-xs text-fg-2">
        <span className="min-w-0 truncate">
          <span className="tabular-mono">{contentType || "application/octet-stream"}</span>
          {sizeBytes !== undefined ? (
            <>
              {" · "}
              <span className="tabular-mono">{formatMediaSize(sizeBytes)}</span>
            </>
          ) : null}
        </span>
        {!isUnavailable ? (
          <Button
            variant="secondary"
            size="sm"
            href={url}
            target={isBlob ? undefined : "_blank"}
            rel={isBlob ? undefined : "noreferrer"}
            download={downloadName ?? true}
            data-testid="media-download-button"
          >
            <Download className="h-3.5 w-3.5" />
            <span>{downloadLabel ?? tx("playground.mediaDownload")}</span>
          </Button>
        ) : null}
      </figcaption>

      {expiresAt ? (
        <div className="text-xs text-fg-2">
          {expiresLabel ?? tx("playground.mediaExpiresAt")}:{" "}
          <span className="tabular-mono">{new Date(expiresAt).toLocaleString()}</span>
        </div>
      ) : null}
    </figure>
  );
}
