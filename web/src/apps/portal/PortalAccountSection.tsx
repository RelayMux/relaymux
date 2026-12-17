import { KeyRound, ShieldCheck, UserRound } from "lucide-react";
import { type FormEvent, useState } from "react";
import { SessionDevices } from "@/components/shell/session-devices";
import { Badge, Button, Input, Panel, PanelHeader } from "@/components/ui";
import { PageHeader } from "@/components/ui/pro-layout";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { ApiError, apiRequest, type SessionState } from "@/lib/api";
import { roleLabel } from "./portal-labels";

function ProfileItem({ label, value }: { label: string; value: string }) {
  return (
    <div className="min-w-0 rounded-arco-medium bg-arco-fill-2 px-3.5 py-3">
      <div className="text-[12px] font-medium uppercase tracking-[0.06em] text-arco-text-3">{label}</div>
      <div className="mt-1 truncate text-[14px] text-arco-text-1">{value || "--"}</div>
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
  const tx = useSurfaceText();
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
  const [sessionsRefresh, setSessionsRefresh] = useState(0);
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
      const res = await apiRequest<{ ok: boolean; revoked_sessions: number }>("/api/v1/portal/auth/password",
        {
          method: "PUT",
          body: { current_password: currentPassword, new_password: newPassword },
        },
      );
      setCurrentPassword("");
      setNewPassword("");
      setConfirmPassword("");
      setPwMsg(`${t("portal.accountPasswordUpdated")} ${res.revoked_sessions ?? 0}`);
      setSessionsRefresh((count) => count + 1);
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
      const res = await apiRequest<{ secret: string; otpauth_uri: string }>("/api/v1/portal/auth/totp/setup",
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
      <PageHeader title={t("portal.account")} />

      <Panel className="min-w-0">
        <PanelHeader
          title={
            <div className="flex items-center gap-2">
              <UserRound className="h-4 w-4 text-arco-primary-6" />
              <span>{t("portal.accountProfileTitle")}</span>
            </div>
          }
          action={
            <Badge
              tone={totpEnabled ? "healthy" : "neutral"}
              data-testid="portal-account-totp-badge"
              className="text-[12px]"
            >
              {t("portal.accountTotp")}: {totpEnabled ? t("portal.accountEnabled") : t("portal.accountDisabled")}
            </Badge>
          }
        />
        <div className="grid grid-cols-1 gap-3 p-4 sm:grid-cols-3">
          <ProfileItem label={t("portal.accountEmail")} value={session.user.email} />
          <ProfileItem label={t("portal.accountRole")} value={roleLabel(session.user.role, tx)} />
          <ProfileItem
            label={t("portal.accountTotp")}
            value={totpEnabled ? t("portal.accountEnabled") : t("portal.accountDisabled")}
          />
        </div>
      </Panel>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <Panel className="min-w-0">
          <PanelHeader
            title={
              <div className="flex items-center gap-2">
                <KeyRound className="h-4 w-4 text-arco-primary-6" />
                <span>{t("portal.accountPasswordTitle")}</span>
              </div>
            }
            subtitle={t("portal.accountPasswordDesc")}
          />
          <div className="p-4">
            {pwMsg ? (
              <div className="mb-3 rounded-arco-medium border border-arco-success-light-2 bg-arco-success-light-1 px-3.5 py-2.5 text-[14px] text-arco-success-6">
                {pwMsg}
              </div>
            ) : null}
            {pwErr ? (
              <div role="alert" className="mb-3 rounded-arco-medium border border-arco-danger-light-2 bg-arco-danger-light-1 px-3.5 py-2.5 text-[14px] text-arco-danger-6">
                {pwErr}
              </div>
            ) : null}
            <form onSubmit={handleChangePassword} className="space-y-4">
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
          </div>
        </Panel>

        <Panel className="min-w-0">
          <PanelHeader
            title={
              <div className="flex items-center gap-2">
                <ShieldCheck className="h-4 w-4 text-arco-primary-6" />
                <span>{t("portal.accountTotpTitle")}</span>
              </div>
            }
            subtitle={t("portal.accountTotpDesc")}
            action={
              <Badge tone={totpEnabled ? "healthy" : "neutral"} className="text-[12px]">
                {totpEnabled ? t("portal.accountEnabled") : t("portal.accountDisabled")}
              </Badge>
            }
          />
          <div className="p-4">
            {totpMsg ? (
              <div className="mb-3 rounded-arco-medium border border-arco-success-light-2 bg-arco-success-light-1 px-3.5 py-2.5 text-[14px] text-arco-success-6">
                {totpMsg}
              </div>
            ) : null}
            {totpErr ? (
              <div role="alert" className="mb-3 rounded-arco-medium border border-arco-danger-light-2 bg-arco-danger-light-1 px-3.5 py-2.5 text-[14px] text-arco-danger-6">
                {totpErr}
              </div>
            ) : null}
            <div className="space-y-4">
              {!totpEnabled && !totpSecret ? (
                <Button
                  variant="secondary"
                  disabled={totpBusy}
                  onClick={() => void handleSetupTotp()}
                  data-testid="portal-totp-setup"
                >
                  {t("portal.accountTotpSetup")}
                </Button>
              ) : null}
              {totpSecret ? (
                <div className="space-y-1.5 rounded-arco-medium bg-arco-fill-2 p-4 text-[14px]">
                  <div className="break-all text-arco-text-1">
                    <span className="text-arco-text-2">{t("portal.accountTotpSecret")}: </span>
                    <span className="tabular-mono">{totpSecret}</span>
                  </div>
                  <div className="break-all text-[12px] text-arco-text-2">
                    <span>{t("portal.accountTotpUri")}: </span>
                    <span className="tabular-mono text-arco-text-3">{totpUri}</span>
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
          </div>
        </Panel>
      </div>

      <SessionDevices basePath="/api/v1/portal/sessions" refreshKey={sessionsRefresh} />
    </div>
  );
}
