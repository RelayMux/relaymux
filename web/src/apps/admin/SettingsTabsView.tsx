import { KeyRound, Shield } from "lucide-react";
import { type FormEvent, useState } from "react";
import { SessionDevices } from "@/components/shell/session-devices";
import { Badge, Button, Input, Panel, Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { AdminPageHeader } from "./AdminPageHeader";
import { AnnouncementsPanel } from "./AnnouncementsPanel";
import { BrandSettingsPanel } from "./BrandSettingsPanel";
import { CommerceSettingsPanel } from "./CommerceSettingsPanel";
import { useAdminText } from "./i18n";

export function SettingsTabsView({
  tab,
  onTabChange,
  totpEnabled,
  onTotpChanged,
}: {
  tab: string;
  onTabChange: (tab: string) => void;
  totpEnabled: boolean;
  onTotpChanged: () => Promise<void>;
}) {
  const ta = useAdminText();
  const [totpSecret, setTotpSecret] = useState("");
  const [totpUri, setTotpUri] = useState("");
  const [totpCode, setTotpCode] = useState("");
  const [currentPassword, setCurrentPassword] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [secMsg, setSecMsg] = useState("");
  const [secErr, setSecErr] = useState("");
  const [busy, setBusy] = useState(false);
  const [sessionsRefresh, setSessionsRefresh] = useState(0);

  async function handleSetupTotp() {
    setSecErr("");
    try {
      const res = await apiRequest<{ secret: string; otpauth_uri: string }>(
        "/api/v1/admin/auth/totp/setup",
        { method: "POST" },
      );
      setTotpSecret(res.secret);
      setTotpUri(res.otpauth_uri);
    } catch (err) {
      setSecErr(err instanceof ApiError ? err.message : ta("totpSetupFailed"));
    }
  }

  async function handleToggleTotp(enable: boolean) {
    setSecErr("");
    setSecMsg("");
    setBusy(true);
    try {
      await apiRequest(`/api/v1/admin/auth/totp/${enable ? "enable" : "disable"}`, {
        method: "POST",
        body: { code: totpCode.trim() },
      });
      setTotpCode("");
      setTotpSecret("");
      setTotpUri("");
      setSecMsg(enable ? ta("totpEnabledMsg") : ta("totpDisabledMsg"));
      await onTotpChanged();
    } catch (err) {
      setSecErr(err instanceof ApiError ? err.message : ta("totpVerifyFailed"));
    } finally {
      setBusy(false);
    }
  }

  async function handleChangePassword(e: FormEvent) {
    e.preventDefault();
    setSecErr("");
    setSecMsg("");
    if (newPassword.length < 8) {
      setSecErr(ta("adminPasswordTooShort"));
      return;
    }
    setBusy(true);
    try {
      const res = await apiRequest<{ ok: boolean; revoked_sessions: number }>(
        "/api/v1/admin/auth/password",
        {
          method: "PUT",
          body: { current_password: currentPassword, new_password: newPassword },
        },
      );
      setCurrentPassword("");
      setNewPassword("");
      setSecMsg(`${ta("adminPasswordChanged")} (${ta("revokedSessionsLabel")}: ${res.revoked_sessions ?? 0})`);
      setSessionsRefresh((count) => count + 1);
    } catch (err) {
      setSecErr(err instanceof ApiError ? err.message : ta("adminPasswordChangeFailed"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="mx-auto max-w-[1320px] space-y-6 p-4 md:p-6">
      <AdminPageHeader section="settings" />
      <Tabs value={tab} onValueChange={onTabChange}>
        <TabsList>
          <TabsTrigger value="brand">{ta("tabBrand")}</TabsTrigger>
          <TabsTrigger value="announcements">{ta("tabAnnouncements")}</TabsTrigger>
          <TabsTrigger value="commerce">{ta("tabCommerce")}</TabsTrigger>
          <TabsTrigger value="security">{ta("tabSecurity")}</TabsTrigger>
        </TabsList>

        <TabsContent value="brand">
          <BrandSettingsPanel />
        </TabsContent>
        <TabsContent value="announcements">
          <AnnouncementsPanel />
        </TabsContent>
        <TabsContent value="commerce">
          <CommerceSettingsPanel />
        </TabsContent>
        <TabsContent value="security">
          <div className="space-y-4">
            {secMsg ? (
              <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[14px] text-healthy">
                {secMsg}
              </div>
            ) : null}
            {secErr ? (
              <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[14px] text-danger">
                {secErr}
              </div>
            ) : null}
            <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
              <Panel className="p-5">
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <Shield className="h-4 w-4 text-accent" />
                    <h2 className="text-[16px] font-semibold text-primary">{ta("totpTitle")}</h2>
                  </div>
                  <Badge tone={totpEnabled ? "healthy" : "neutral"}>
                    {totpEnabled ? ta("enabledLabel") : ta("disabledLabel")}
                  </Badge>
                </div>
                <div className="mt-3 space-y-3 text-[14px] text-secondary">
                  {!totpEnabled && !totpSecret ? (
                    <Button size="sm" variant="secondary" onClick={() => void handleSetupTotp()}>
                      {ta("totpGenerateBtn")}
                    </Button>
                  ) : null}
                  {totpSecret ? (
                    <div className="space-y-2 rounded-control border border-hairline bg-canvas p-3 tabular-mono">
                      <div className="break-all text-primary">{ta("totpSecretPrefix")} {totpSecret}</div>
                      <div className="break-all text-[12px] text-tertiary">{totpUri}</div>
                    </div>
                  ) : null}
                  {totpSecret || totpEnabled ? (
                    <div className="flex flex-wrap items-end gap-2">
                      <Input
                        label={ta("totpCodeLabel")}
                        value={totpCode}
                        onChange={(e) => setTotpCode(e.target.value)}
                        maxLength={6}
                        placeholder="123456"
                        className="tabular-mono"
                      />
                      <Button
                        size="default"
                        variant="primary"
                        disabled={busy}
                        onClick={() => void handleToggleTotp(!totpEnabled)}
                      >
                        {totpEnabled ? ta("totpDisableBtn") : ta("totpEnableBtn")}
                      </Button>
                    </div>
                  ) : null}
                </div>
              </Panel>

              <Panel className="p-5">
                <div className="flex items-center gap-2">
                  <KeyRound className="h-4 w-4 text-accent" />
                  <h2 className="text-[16px] font-semibold text-primary">{ta("adminPasswordTitle")}</h2>
                </div>
                <p className="mt-1 text-[14px] leading-5 text-secondary">
                  {ta("adminPasswordDesc")}
                </p>
                <form onSubmit={handleChangePassword} className="mt-3 space-y-3">
                  <Input
                    label={ta("currentPasswordLabel")}
                    type="password"
                    value={currentPassword}
                    onChange={(e) => setCurrentPassword(e.target.value)}
                    required
                  />
                  <Input
                    label={ta("newPasswordLabel")}
                    type="password"
                    value={newPassword}
                    onChange={(e) => setNewPassword(e.target.value)}
                    minLength={8}
                    required
                  />
                  <div className="flex justify-end">
                    <Button type="submit" variant="primary" disabled={busy}>
                      {ta("updateAdminPasswordBtn")}
                    </Button>
                  </div>
                </form>
              </Panel>
            </div>

            <SessionDevices basePath="/api/v1/admin/auth/sessions" refreshKey={sessionsRefresh} />
          </div>
        </TabsContent>
      </Tabs>
    </div>
  );
}
