import { useEffect, useState } from "react";
import { Badge, Button, Input, Panel, PanelHeader } from "@/components/ui";
import { Checkbox } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { useStableAdminText } from "./adminStableText";
import type { AdminMessageKey } from "./i18n";
import { UPDATE_API, type DeployMode, type UpdateJob, type UpdateStage, type UpdateStatus } from "./types-upgrade";

const modeLabel: Record<DeployMode, AdminMessageKey> = {
  binary_systemd: "upgradeSystemdMode",
  docker_updater: "upgradeDockerUpdaterMode",
  docker_manual: "upgradeDockerManualMode",
  dev: "upgradeDevMode",
};

const stageLabel: Record<UpdateStage, AdminMessageKey> = {
  backing_up: "upgradeBackingUp",
  downloading: "upgradeDownloading",
  verifying: "upgradeVerifying",
  preflight: "upgradePreflight",
  preparing_layout: "upgradePreparingLayout",
  starting_launcher: "upgradeStartingLauncher",
  checking_launcher: "upgradeCheckingLauncher",
  updating_updater: "upgradeUpdatingUpdater",
  finalizing: "upgradeFinalizing",
  rolling_back: "upgradeRollingBack",
  swapping: "upgradeSwapping",
  restarting: "upgradeRestarting",
  completed: "upgradeCompleted",
  failed: "upgradeOperationFailed",
};
const stages: UpdateStage[] = [
  "backing_up", "downloading", "verifying", "preflight", "preparing_layout", "swapping",
  "starting_launcher", "updating_updater", "restarting", "checking_launcher", "finalizing",
];
const rollbackLabel: Record<NonNullable<UpdateJob["rollback_status"]>, AdminMessageKey> = {
  not_needed: "upgradeRollbackNotNeeded",
  succeeded: "upgradeRollbackSucceeded",
  failed: "upgradeRollbackFailed",
};

async function pollJSON<T>(path: string, signal: AbortSignal): Promise<T | null> {
  const response = await fetch(path, {
    cache: "no-store",
    signal: AbortSignal.any([signal, AbortSignal.timeout(4000)]),
  });
  return response.ok ? await response.json() as T : null;
}

export function SystemUpgradePanel({
  status,
  checkState,
  onCheckForUpdate,
  totpEnabled,
}: {
  status: UpdateStatus | null;
  checkState: "loading" | "ready" | "failed";
  onCheckForUpdate: () => Promise<void>;
  totpEnabled: boolean;
}) {
  const ta = useStableAdminText();
  const [backup, setBackup] = useState(true);
  const [totpCode, setTotpCode] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [submittedJob, setSubmittedJob] = useState<UpdateJob | null>(null);
  const [job, setJob] = useState<UpdateJob | null>(null);
  const [pollExpired, setPollExpired] = useState(false);
  const [restartFinished, setRestartFinished] = useState(false);
  const [actionError, setActionError] = useState("");
  const [copyResult, setCopyResult] = useState<"copied" | "failed" | null>(null);
  const trackedJob = submittedJob ?? status?.active_job ?? status?.last_job;
  const mode = status?.deploy_mode;
  const manual = mode === "docker_manual";
  const grouped = mode === "docker_updater";

  useEffect(() => {
    if (!trackedJob) return;
    const controller = new AbortController();
    const { signal } = controller;
    const deadline = Date.now() + (grouped ? 32 : 13) * 60_000;
    let latest = trackedJob;
    let timer: number;

    setJob(latest);
    setPollExpired(false);
    setRestartFinished(false);

    async function poll() {
      if (Date.now() >= deadline) {
        setPollExpired(true);
        return;
      }
      try {
        const next = await pollJSON<UpdateJob>(`${UPDATE_API}/job`, signal);
        if (signal.aborted) return;
        if (next?.id === latest.id) {
          latest = next;
          setJob(next);
        }
        if (latest.stage === "failed" || (manual && latest.stage === "completed")) return;
      } catch {
        if (signal.aborted) return;
      }
      if (!manual && (latest.stage === "completed" || (!grouped && latest.stage === "restarting"))) {
        try {
          const health = await pollJSON<{ status: string; version: string }>("/health", signal);
          if (signal.aborted) return;
          if (health?.status === "ok" && health.version.replace(/^v/, "") === latest.target_version.replace(/^v/, "")) {
            setRestartFinished(true);
            window.location.reload();
            return;
          }
        } catch {
          if (signal.aborted) return;
        }
      }
      timer = window.setTimeout(() => void poll(), 1000);
    }

    void poll();
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [trackedJob, manual, grouped]);

  const busy = submitting || restartFinished || (
    !pollExpired && job !== null &&
    job.stage !== "failed" && (job.stage !== "completed" || !manual)
  );
  const actionDisabled = busy || (totpEnabled && totpCode.length !== 6);
  const failedJob = (job ?? trackedJob)?.stage === "failed" ? (job ?? trackedJob) : null;
  const canApply = status?.has_update && failedJob?.rollback_status !== "failed" &&
    (status.can_one_click_upgrade || (manual && status.manual_command));
  const command = manual && status?.has_update ? status.manual_command : undefined;

  async function startOperation(action: "apply" | "rollback") {
    if (!status) return;
    setSubmitting(true);
    setActionError("");
    try {
      const next = await apiRequest<UpdateJob>(`${UPDATE_API}/${action}`, {
        method: "POST",
        body: action === "rollback" ? { totp_code: totpCode } : {
          target_version: status.latest_version,
          skip_backup: !manual && !backup,
          totp_code: totpCode,
        },
      });
      setJob(next);
      setSubmittedJob(next);
    } catch (error) {
      if (error instanceof ApiError && ["totp_required", "invalid_totp"].includes(error.code)) {
        setActionError(ta("upgradeInvalidTOTP"));
      } else {
        setActionError(error instanceof ApiError ? error.message : ta("upgradeStartFailed"));
      }
    } finally {
      setTotpCode("");
      setSubmitting(false);
    }
  }

  async function copyCommand(text: string) {
    try {
      await navigator.clipboard.writeText(text);
      setCopyResult("copied");
    } catch {
      setCopyResult("failed");
    }
  }

  return (
    <div className="min-w-0 space-y-6">
      <Panel className="min-w-0">
        <PanelHeader title={ta("upgradeVersionInfo")} divider />
        <div className="space-y-4 p-4">
          {status ? (
            <>
              <div className="flex flex-wrap gap-2">
                <Badge>{ta(modeLabel[status.deploy_mode])}</Badge>
                {status.has_update ? (
                  <Badge tone="warning">{ta("upgradeAvailable")}</Badge>
                ) : status.latest_version && !status.check_error ? (
                  <Badge tone="healthy">{ta("upgradeUpToDate")}</Badge>
                ) : null}
              </div>
              <dl className="grid gap-3 sm:grid-cols-3">
                {([
                  ["upgradeCurrentVersion", status.current_version],
                  ["upgradeCurrentCommit", status.current_commit],
                  ["upgradeLatestVersion", status.latest_version],
                ] as const).map(([key, value]) => (
                  <div key={key} className="min-w-0">
                    <dt className="text-[12px] text-fg-2">{ta(key)}</dt>
                    <dd className="break-all text-sm font-mono tabular-nums text-fg">{value || "—"}</dd>
                  </div>
                ))}
              </dl>
            </>
          ) : null}
          <Button
            variant="secondary"
            disabled={checkState === "loading" || busy}
            onClick={() => {
              if (pollExpired) setSubmittedJob(null);
              setCopyResult(null);
              void onCheckForUpdate();
            }}
          >
            {ta(checkState === "loading" ? "upgradeChecking" : "upgradeCheck")}
          </Button>
          {checkState === "failed" || status?.check_error ? (
            <p role="status" className="text-sm text-warning-fg">{ta("upgradeCheckFailed")}</p>
          ) : null}
        </div>
      </Panel>

      {status?.release_notes ? (
        <Panel className="min-w-0">
          <PanelHeader title={ta("upgradeReleaseNotes")} divider />
          <p className="whitespace-pre-wrap [overflow-wrap:anywhere] p-4 text-sm text-fg">{status.release_notes}</p>
        </Panel>
      ) : null}

      {canApply || status?.can_rollback || job ? (
        <Panel className="min-w-0">
          <PanelHeader title={ta("upgradeActions")} divider />
          <div className="space-y-4 p-4">
            {canApply && status?.has_new_migrations ? (
              <p className="text-sm text-warning-fg">{ta("upgradeMigrationNotice")}</p>
            ) : null}
            {canApply && !manual ? (
              <Checkbox checked={backup} disabled={busy} onChange={(event) => setBackup(event.target.checked)}>
                {ta("upgradeBackUpFirst")}
              </Checkbox>
            ) : null}
            {totpEnabled && (canApply || status?.can_rollback) ? (
              <div className="max-w-64 space-y-1">
                <label htmlFor="upgrade-totp" className="text-sm text-fg-2">{ta("upgradeTOTPCode")}</label>
                <Input
                  id="upgrade-totp"
                  autoComplete="one-time-code"
                  inputMode="numeric"
                  maxLength={6}
                  value={totpCode}
                  disabled={busy}
                  onChange={(event) => setTotpCode(event.target.value.replace(/[^0-9]/g, "").slice(0, 6))}
                />
              </div>
            ) : null}
            <div className="flex flex-wrap gap-2">
              {canApply ? (
                <Button disabled={actionDisabled} onClick={() => void startOperation("apply")}>
                  {ta(manual ? "upgradeManualBackup" : failedJob ? "upgradeRetry" : "upgradeApply")}
                </Button>
              ) : null}
              {status?.can_rollback ? (
                <Button variant="danger" disabled={actionDisabled} onClick={() => void startOperation("rollback")}>
                  {ta("upgradeRollback")}
                </Button>
              ) : null}
            </div>
            {command ? (
              <div className="min-w-0 space-y-2">
                <p className="text-sm text-fg-2">{ta("upgradeManualCommand")}</p>
                <code className="block whitespace-pre-wrap [overflow-wrap:anywhere] rounded-md bg-hover p-3 text-xs">{command}</code>
                <Button variant="secondary" onClick={() => void copyCommand(command)}>{ta("upgradeCopy")}</Button>
                {copyResult ? <p role="status" className="text-sm">{ta(copyResult === "copied" ? "upgradeCopied" : "upgradeCopyFailed")}</p> : null}
              </div>
            ) : null}
            {actionError ? <p role="alert" className="break-words text-sm text-negative-fg">{actionError}</p> : null}
            {job ? (
              <div className="min-w-0 space-y-1.5" role="status">
                {job.stage !== "failed" && job.stage !== "rolling_back" && !pollExpired ? (
                  <progress
                    aria-label={ta("upgradeProgress")}
                    className="block h-2 w-full accent-primary"
                    max={manual ? 1 : stages.length}
                    value={job.stage === "completed" ? (manual ? 1 : stages.length) : stages.indexOf(job.stage) + 1}
                  />
                ) : null}
                <p className="break-words text-sm">
                  {ta(pollExpired ? "upgradeJobUnavailable"
                    : manual && job.stage === "completed" ? "upgradeBackupCompleted"
                      : !manual && !grouped && job.stage === "completed" ? "upgradeRestarting"
                        : stageLabel[job.stage] ?? "upgradeOperationFailed")}
                </p>
                {job.failed_stage && stageLabel[job.failed_stage] ? (
                  <p className="break-words text-sm">{ta("upgradeFailedStage")} · {ta(stageLabel[job.failed_stage])}</p>
                ) : null}
                {job.rollback_status && rollbackLabel[job.rollback_status] ? (
                  <p className="break-words text-sm">{ta(rollbackLabel[job.rollback_status])}</p>
                ) : null}
                {job.error ? <p className="break-words text-sm text-negative-fg">{job.error}</p> : null}
              </div>
            ) : null}
          </div>
        </Panel>
      ) : null}
    </div>
  );
}
