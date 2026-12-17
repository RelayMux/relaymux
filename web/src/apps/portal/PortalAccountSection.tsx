import { KeyRound, ShieldCheck, UserRound } from "lucide-react";
import { type FormEvent, useState } from "react";
import { Badge, Button, Input, Panel } from "@/components/ui";
import { useI18n } from "@/i18n";
import { ApiError, apiRequest, type SessionState } from "@/lib/api";

function ProfileItem({ label, value }: { label: string; value: string }) {
  return (
    <div className="min-w-0 rounded-control border border-hairline bg-canvas px-3 py-2">
      <div className="text-[11px] font-medium uppercase tracking-[0.06em] text-tertiary">{label}</div>
      <div className="mt-0.5 truncate text-[13px] text-primary tabular-mono">{value || "--"}</div>
    </div>
  );
}

export function PortalAccountSection({
  session,
  onSessionRefresh,
}: {
  session: SessionState;
  onSessionRefresh: () => Promise<void>;
}) {
  const { t } = useI18n();
  const totpEnabled = session.user.totp_enabled;
  const [currentPassword, setCurrentPassword] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [confirmPassword, setConfirmPassword] = useState("");
  const [pwBusy, setPwBusy] = useState(false);
  const [pwMsg, setPwMsg] = useState("");
  const [pwErr, setPwErr] = useState("");
  const [totpSecret, setTotpSecret] = useState("");
  const [totpUri, setTotpUri] = useState("");
  const [totpCode, setTotpCode] = useState("");
  const [totpBusy, setTotpBusy] = useState(false);
  const [totpMsg, setTotpMsg] = useState("");
  const [totpErr, setTotpErr] = useState("");
  async function handleChangePassword(e: FormEvent) {
    e.preventDefault();
    setPwMsg("");
    setPwErr("");
    if (newPassword.length < 8) {
      setPwErr(t("auth.passwordTooShort"));
      return;
    }
    if (newPassword !== confirmPassword) {
      setPwErr(t("auth.passwordMismatch"));
      return;
    }
    setPwBusy(true);
    try {
      const res = await apiRequest<{ ok: boolean; revoked_sessions: number }>(
        "/api/v1/portal/auth/password",
        {
          method: "PUT",
          body: { current_password: currentPassword, new_password: newPassword },
        },
      );
      setCurrentPassword("");
      setNewPassword("");
      setConfirmPassword("");
      setPwMsg(`${t("portal.accountPasswordUpdated")} ${res.revoked_sessions ?? 0}`);
    } catch (err) {
      setPwErr(err instanceof ApiError ? err.message : t("portal.accountPasswordFailed"));
    } finally {
      setPwBusy(false);
    }
  }

  async function handleSetupTotp() {
    setTotpMsg("");
    setTotpErr("");
    setTotpBusy(true);
    try {
      const res = await apiRequest<{ secret: string; otpauth_uri: string }>(
        "/api/v1/portal/auth/totp/setup",
        { method: "POST" },
      );
      setTotpSecret(res.secret);
      setTotpUri(res.otpauth_uri);
    } catch (err) {
      setTotpErr(err instanceof ApiError ? err.message : t("portal.accountTotpSetupFailed"));
    } finally {
      setTotpBusy(false);
    }
  }

  async function handleToggleTotp(enable: boolean) {
    setTotpMsg("");
    setTotpErr("");
    setTotpBusy(true);
    try {
      await apiRequest(`/api/v1/portal/auth/totp/${enable ? "enable" : "disable"}`, {
        method: "POST",
        body: { code: totpCode.trim() },
      });
      setTotpCode("");
      setTotpSecret("");
      setTotpUri("");
      setTotpMsg(enable ? t("portal.accountTotpEnabledMsg") : t("portal.accountTotpDisabledMsg"));
      await onSessionRefresh();
    } catch (err) {
      setTotpErr(err instanceof ApiError ? err.message : t("portal.accountTotpFailed"));
    } finally {
      setTotpBusy(false);
    }
  }

  return (
    <div data-testid="portal-account-section" className="space-y-4">
      <Panel className="p-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <UserRound className="h-4 w-4 text-accent" />
            <h2 className="text-[14px] font-medium text-primary">{t("portal.accountProfileTitle")}</h2>
          </div>
          <Badge tone={totpEnabled ? "healthy" : "neutral"} data-testid="portal-account-totp-badge">
            {t("portal.accountTotp")}: {totpEnabled ? t("portal.accountEnabled") : t("portal.accountDisabled")}
          </Badge>
        </div>
        <div className="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-3">
          <ProfileItem label={t("portal.accountEmail")} value={session.user.email} />
          <ProfileItem label={t("portal.accountRole")} value={session.user.role} />
          <ProfileItem
            label={t("portal.accountTotp")}
            value={totpEnabled ? t("portal.accountEnabled") : t("portal.accountDisabled")}
          />
        </div>
      </Panel>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <Panel className="p-5">
          <div className="flex items-center gap-2">
            <KeyRound className="h-4 w-4 text-accent" />
            <h2 className="text-[14px] font-medium text-primary">{t("portal.accountPasswordTitle")}</h2>
          </div>
          <p className="mt-1 text-[12px] text-secondary">{t("portal.accountPasswordDesc")}</p>
          {pwMsg ? (
            <div className="mt-3 rounded-control border border-healthy-border bg-healthy-bg px-3 py-2 text-[12px] text-healthy">
              {pwMsg}
            </div>
          ) : null}
          {pwErr ? (
            <div role="alert" className="mt-3 rounded-control border border-danger-border bg-danger-bg px-3 py-2 text-[12px] text-danger">
              {pwErr}
            </div>
          ) : null}
          <form onSubmit={handleChangePassword} className="mt-3 space-y-3">
            <Input
              id="portal-account-current-password"
              label={t("portal.accountCurrentPassword")}
              type="password"
              autoComplete="current-password"
              required
              value={currentPassword}
              onChange={(e) => setCurrentPassword(e.target.value)}
            />
            <Input
              id="portal-account-new-password"
              label={t("portal.accountNewPassword")}
              type="password"
              autoComplete="new-password"
              required
              minLength={8}
              value={newPassword}
              onChange={(e) => setNewPassword(e.target.value)}
            />
            <Input
              id="portal-account-confirm-password"
              label={t("portal.accountConfirmPassword")}
              type="password"
              autoComplete="new-password"
              required
              minLength={8}
              value={confirmPassword}
              onChange={(e) => setConfirmPassword(e.target.value)}
            />
            <div className="flex justify-end">
              <Button type="submit" variant="primary" disabled={pwBusy} data-testid="portal-password-submit">
                {pwBusy ? t("common.loading") : t("portal.accountPasswordSubmit")}
              </Button>
            </div>
          </form>
        </Panel>

        <Panel className="p-5">
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <ShieldCheck className="h-4 w-4 text-accent" />
              <h2 className="text-[14px] font-medium text-primary">{t("portal.accountTotpTitle")}</h2>
            </div>
            <Badge tone={totpEnabled ? "healthy" : "neutral"}>
              {totpEnabled ? t("portal.accountEnabled") : t("portal.accountDisabled")}
            </Badge>
          </div>
          <p className="mt-1 text-[12px] text-secondary">{t("portal.accountTotpDesc")}</p>
          {totpMsg ? (
            <div className="mt-3 rounded-control border border-healthy-border bg-healthy-bg px-3 py-2 text-[12px] text-healthy">
              {totpMsg}
            </div>
          ) : null}
          {totpErr ? (
            <div role="alert" className="mt-3 rounded-control border border-danger-border bg-danger-bg px-3 py-2 text-[12px] text-danger">
              {totpErr}
            </div>
          ) : null}
          <div className="mt-3 space-y-3">
            {!totpEnabled && !totpSecret ? (
              <Button
                size="sm"
                variant="secondary"
                disabled={totpBusy}
                onClick={() => void handleSetupTotp()}
                data-testid="portal-totp-setup"
              >
                {t("portal.accountTotpSetup")}
              </Button>
            ) : null}
            {totpSecret ? (
              <div className="space-y-1.5 rounded-control border border-hairline bg-canvas p-3 text-[12px] tabular-mono">
                <div className="break-all text-primary">
                  {t("portal.accountTotpSecret")}: {totpSecret}
                </div>
                <div className="break-all text-[11px] text-tertiary">
                  {t("portal.accountTotpUri")}: {totpUri}
                </div>
              </div>
            ) : null}
            {totpSecret || totpEnabled ? (
              <div className="flex flex-wrap items-end gap-2">
                <Input
                  id="portal-account-totp-code"
                  label={t("portal.accountTotpCode")}
                  value={totpCode}
                  onChange={(e) => setTotpCode(e.target.value)}
                  maxLength={6}
                  inputMode="numeric"
                  placeholder="123456"
                  className="tabular-mono"
                  containerClassName="w-full sm:w-48"
                />
                <Button
                  variant={totpEnabled ? "danger" : "primary"}
                  disabled={totpBusy || !totpCode.trim()}
                  onClick={() => void handleToggleTotp(!totpEnabled)}
                  data-testid="portal-totp-toggle"
                >
                  {totpBusy
                    ? t("common.loading")
                    : totpEnabled
                      ? t("portal.accountTotpDisable")
                      : t("portal.accountTotpEnable")}
                </Button>
              </div>
            ) : null}
          </div>
        </Panel>
      </div>
    </div>
  );
}
