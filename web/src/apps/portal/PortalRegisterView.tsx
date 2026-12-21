import { Lock } from "lucide-react";
import { type FormEvent, useState } from "react";
import { Button, Input, Panel } from "@/components/ui";
import { PageHeader } from "@/components/ui/pro-layout";
import { useI18n } from "@/i18n";
import { ApiError, registerSession, type SessionState } from "@/lib/api";
import type { BrandConfig } from "@/lib/brand";
import { AppearanceControls, BrandMark, Topbar } from "@/components/shell/topbar";

export function PortalRegisterView({
  brand,
  registrationEnabled,
  onAuthenticated,
  onBackToSignIn,
  onNavigate,
}: {
  brand: BrandConfig;
  registrationEnabled: boolean;
  onAuthenticated: (session: SessionState) => void;
  onBackToSignIn: () => void;
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [confirmPassword, setConfirmPassword] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [errorMsg, setErrorMsg] = useState("");

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setErrorMsg("");
    if (password.length < 8) { setErrorMsg(t("auth.passwordTooShort")); return; }
    if (password !== confirmPassword) { setErrorMsg(t("auth.passwordMismatch")); return; }
    setSubmitting(true);
    try {
      onAuthenticated(await registerSession(email, password));
    } catch (err) {
      setErrorMsg(err instanceof ApiError ? err.message : t("auth.registerFailed"));
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <div data-testid="portal-register-view" className="flex min-h-dvh w-full flex-col bg-bg text-fg">
      <Topbar>
        <div className="mx-auto flex h-[55px] max-w-[1280px] items-center justify-between gap-2 px-4 md:px-6">
          <Button variant="ghost" onClick={() => onNavigate("/docs")} className="min-w-0 px-0"><BrandMark name={brand.brandName} /></Button>
          <div className="flex shrink-0 items-center gap-1"><AppearanceControls /></div>
        </div>
      </Topbar>

      <main className="flex flex-1 items-center justify-center p-4 md:p-6">
        <Panel bodyPadding="none" className="w-full max-w-[920px] overflow-hidden">
          <div className="grid grid-cols-1 md:grid-cols-[minmax(0,1fr)_420px]">
            <section className="hidden min-w-0 flex-col justify-between gap-8 border-r border-border p-8 md:flex">
              <div className="space-y-5">
                <div className="flex items-center gap-2.5">
                  <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-md border border-border bg-hover text-primary">
                    <Lock className="h-4 w-4" />
                  </span>
                  <div className="min-w-0">
                    <div className="truncate text-[16px] font-semibold text-fg">{brand.brandName}</div>
                    <div className="truncate text-[12px] text-fg-2">{brand.subtitle}</div>
                  </div>
                </div>
                <p className="max-w-sm text-[14px] leading-6 text-fg-2">{brand.description}</p>
              </div>
              <div className="rounded-md border border-border bg-surface px-3.5 py-2.5">
                <div className="text-[12px] font-medium uppercase tracking-[0.06em] text-fg-3">
                  {t("portal.breadcrumbRoot")}
                </div>
                <div className="mt-0.5 break-all text-[12px] text-fg-2 tabular-mono">
                  {brand.apiBaseUrl}
                </div>
              </div>
            </section>

            <section className="min-w-0 p-5 md:p-8">
              <PageHeader title={t("auth.registerTitle")} subtitle={t("auth.registerSubtitle")} />

              {!registrationEnabled ? (
                <div className="mt-5 space-y-4">
                  <div role="alert" data-testid="portal-register-disabled" className="rounded-md border border-warning/20 bg-warning-bg px-3.5 py-2.5 text-[14px] text-warning-fg">
                    {t("auth.registrationDisabled")}
                  </div>
                  <Button type="button" variant="primary" className="w-full" onClick={onBackToSignIn} data-testid="portal-register-back">
                    {t("auth.backToSignIn")}
                  </Button>
                </div>
              ) : (
                <form onSubmit={handleSubmit} className="mt-5 space-y-4">
                  <Input id="register-email" label={t("auth.email")} type="email" required autoComplete="username" value={email} onChange={(e) => setEmail(e.target.value)} placeholder="name@company.com" />
                  <Input id="register-password" label={t("auth.password")} type="password" required minLength={8} autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} placeholder={t("auth.passwordHint")} />
                  <Input id="register-confirm-password" label={t("auth.confirmPassword")} type="password" required minLength={8} autoComplete="new-password" value={confirmPassword} onChange={(e) => setConfirmPassword(e.target.value)} placeholder={t("auth.confirmPassword")} />
                  {errorMsg ? (
                    <div role="alert" className="rounded-md border border-negative/20 bg-negative-bg px-3.5 py-2.5 text-[14px] text-negative-fg">
                      {errorMsg}
                    </div>
                  ) : null}
                  <Button type="submit" variant="primary" className="w-full" disabled={submitting} data-testid="portal-register-submit">
                    {submitting ? t("auth.creatingAccount") : t("auth.createAccount")}
                  </Button>
                </form>
              )}

              <div className="mt-5 flex items-center justify-between gap-2 border-t border-border pt-4">
                <Button type="button" size="sm" variant="ghost" onClick={() => onNavigate("/docs")}>
                  {t("common.docs")}
                </Button>
                {registrationEnabled ? (
                  <Button type="button" size="sm" variant="ghost" onClick={onBackToSignIn}>
                    {t("auth.backToSignIn")}
                  </Button>
                ) : null}
              </div>
            </section>
          </div>
        </Panel>
      </main>
    </div>
  );
}
