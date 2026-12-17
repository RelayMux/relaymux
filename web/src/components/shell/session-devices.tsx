import { Monitor, RefreshCw, Trash2 } from "lucide-react";
import { useCallback, useEffect, useId, useRef, useState } from "react";
import { Badge, Button, Panel } from "@/components/ui";
import { useDevicesText } from "@/i18n/devices";
import { ApiError, apiRequest } from "@/lib/api";

interface SessionView {
  id: string;
  ip_addr: string;
  user_agent: string;
  created_at: string;
  expires_at: string;
  is_current: boolean;
}

function formatTimestamp(value: string | undefined, fallback: string): string {
  if (!value) return fallback;
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString();
}

export function SessionDevices({
  basePath,
  refreshKey = 0,
}: {
  basePath: string;
  refreshKey?: number;
}) {
  const td = useDevicesText();
  const titleId = useId();
  const requestSeq = useRef(0);
  const [sessions, setSessions] = useState<SessionView[]>([]);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState<string | null>(null);
  const [msg, setMsg] = useState("");
  const [err, setErr] = useState("");

  const load = useCallback(async () => {
    const seq = requestSeq.current + 1;
    requestSeq.current = seq;
    setLoading(true);
    try {
      const res = await apiRequest<{ data: SessionView[] }>(basePath);
      if (seq !== requestSeq.current) return;
      setSessions(Array.isArray(res.data) ? res.data : []);
      setErr("");
    } catch (error) {
      if (seq !== requestSeq.current) return;
      setErr(error instanceof ApiError ? error.message : td("devices.loadFailed"));
    } finally {
      if (seq === requestSeq.current) setLoading(false);
    }
  }, [basePath, td]);

  useEffect(() => {
    void load();
  }, [load, refreshKey]);

  async function handleRevoke(session: SessionView) {
    if (busy !== null || session.is_current) return;
    setBusy(session.id);
    setMsg("");
    setErr("");
    try {
      await apiRequest<{ ok: boolean }>(`${basePath}/${encodeURIComponent(session.id)}`, {
        method: "DELETE",
      });
      setMsg(td("devices.revokedMsg"));
      await load();
    } catch (error) {
      setErr(error instanceof ApiError ? error.message : td("devices.revokeFailed"));
    } finally {
      setBusy(null);
    }
  }

  async function handleRevokeOthers() {
    if (busy !== null) return;
    setBusy("revoke-others");
    setMsg("");
    setErr("");
    try {
      const res = await apiRequest<{ revoked: number }>(`${basePath}/revoke-others`, {
        method: "POST",
      });
      setMsg(
        td("devices.revokedOthersMsg").replace("{count}", String(res.revoked ?? 0)),
      );
      await load();
    } catch (error) {
      setErr(error instanceof ApiError ? error.message : td("devices.revokeOthersFailed"));
    } finally {
      setBusy(null);
    }
  }

  const revokeOthersBusy = busy === "revoke-others";

  return (
    <Panel role="region" aria-labelledby={titleId} data-testid="session-devices" className="p-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            <Monitor className="h-4 w-4 text-arco-primary-6" aria-hidden="true" />
            <h2 id={titleId} className="text-[16px] font-semibold text-arco-text-1">
              {td("devices.title")}
            </h2>
          </div>
          <p className="mt-1 text-[14px] leading-5 text-arco-text-2">{td("devices.description")}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button
            size="sm"
            variant="secondary"
            onClick={() => void load()}
            disabled={loading || busy !== null}
            aria-label={td("devices.refreshAria")}
          >
            <RefreshCw
              className={loading ? "rm-spin h-3.5 w-3.5" : "h-3.5 w-3.5"}
              aria-hidden="true"
            />
            <span>{td("devices.refresh")}</span>
          </Button>
          <Button
            size="sm"
            variant="danger"
            onClick={() => void handleRevokeOthers()}
            loading={revokeOthersBusy}
            disabled={busy !== null || loading}
            data-testid="session-revoke-others"
            aria-label={td("devices.revokeOthersAria")}
          >
            {td("devices.revokeOthers")}
          </Button>
        </div>
      </div>

      {msg ? (
        <div
          role="status"
          className="mt-3 rounded-arco-medium border border-arco-success-6 bg-arco-success-light-1 px-3 py-1.5 text-[14px] text-arco-success-6"
        >
          {msg}
        </div>
      ) : null}
      {err ? (
        <div
          role="alert"
          className="mt-3 rounded-arco-medium border border-arco-danger-6 bg-arco-danger-light-1 px-3 py-1.5 text-[14px] text-arco-danger-6"
        >
          {err}
        </div>
      ) : null}

      {loading && sessions.length === 0 ? (
        <div role="status" className="mt-4 text-[14px] text-arco-text-2">
          {td("devices.loading")}
        </div>
      ) : sessions.length === 0 ? (
        <p className="mt-4 text-[14px] text-arco-text-2">{td("devices.empty")}</p>
      ) : (
        <ul
          aria-label={td("devices.listAria")}
          className="mt-4 divide-y divide-arco-border-2 border-t border-arco-border-2"
        >
          {sessions.map((session) => {
            const device = session.user_agent?.trim() || td("devices.unknownDevice");
            const isCurrent = session.is_current;
            return (
              <li
                key={session.id}
                data-testid={isCurrent ? "session-current" : undefined}
                className="flex flex-wrap items-start justify-between gap-3 py-3"
              >
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="break-words text-[14px] font-medium text-arco-text-1">{device}</span>
                    {isCurrent ? <Badge tone="healthy">{td("devices.current")}</Badge> : null}
                  </div>
                  <div className="mt-1 flex flex-wrap gap-x-4 gap-y-1 text-[13px] text-arco-text-2">
                    <span>
                      {td("devices.ipLabel")}: {session.ip_addr?.trim() || td("devices.unknownIp")}
                    </span>
                    <span>
                      {td("devices.signedInLabel")}: {formatTimestamp(session.created_at, "--")}
                    </span>
                    <span>
                      {td("devices.expiresLabel")}: {formatTimestamp(session.expires_at, "--")}
                    </span>
                  </div>
                </div>
                {!isCurrent ? (
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => void handleRevoke(session)}
                    loading={busy === session.id}
                    disabled={busy !== null || loading}
                    data-testid="session-revoke"
                    aria-label={td("devices.revokeAria").replace("{device}", device)}
                  >
                    <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                    <span>{td("devices.revoke")}</span>
                  </Button>
                ) : null}
              </li>
            );
          })}
        </ul>
      )}
    </Panel>
  );
}
