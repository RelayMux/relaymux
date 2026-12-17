import { Contrast, Lock } from "lucide-react";
import { type FormEvent, useState } from "react";
import { Button, Input, Panel } from "@/components/ui";
import { useI18n } from "@/i18n";
import { ApiError, registerSession, type SessionState } from "@/lib/api";
import type { BrandConfig } from "@/lib/brand";
import { useTheme } from "@/lib/theme";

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
  const { toggleTheme } = useTheme();
  const { locale, toggleLocale, t } = useI18n();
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
    <div data-testid="portal-register-view" className="flex min-h-screen w-full flex-col bg-canvas text-primary">
      <header className="border-b border-hairline bg-panel">
        <div className="mx-auto flex h-12 max-w-[1320px] items-center justify-between px-4 md:px-6">
          <button type="button" onClick={() => onNavigate("/docs")} className="flex items-center gap-2 text-[14px] font-semibold tracking-[-0.01em] text-primary cursor-pointer">
            <span className="flex h-6 w-6 items-center justify-center rounded-control border border-accent-border bg-accent-subtle text-[12px] font-semibold text-accent tabular-mono">
              {brand.brandName.slice(0, 2).toUpperCase()}
            </span>
            <span>{brand.brandName}</span>
          </button>
          <div className="flex items-center gap-1.5">
            <Button size="sm" variant="ghost" onClick={toggleLocale} aria-label={t("common.toggleLanguage")} className="tabular-mono">
              {locale === "en" ? "EN" : "ZH"}
            </Button>
            <Button size="icon" variant="secondary" onClick={toggleTheme} aria-label={t("common.toggleTheme")} data-testid="theme-toggle">
              <Contrast className="h-4 w-4" />
            </Button>
          </div>
        </div>
      </header>

      <main className="flex flex-1 items-center justify-center p-4">
        <Panel className="w-full max-w-[400px] p-6">
          <div className="flex items-center gap-2.5">
            <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-control border border-hairline bg-elevated text-accent">
              <Lock className="h-4 w-4" />
            </div>
            <div className="min-w-0">
              <h1 className="text-[24px] font-semibold leading-tight text-primary">{t("auth.registerTitle")}</h1>
              <p className="mt-1 text-[14px] text-secondary">{t("auth.registerSubtitle")}</p>
            </div>
          </div>

          {!registrationEnabled ? (
            <div className="mt-5 space-y-4">
              <div role="alert" data-testid="portal-register-disabled" className="rounded-control border border-warning-border bg-warning-bg px-3.5 py-2.5 text-[14px] text-warning">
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
                <div role="alert" className="rounded-control border border-danger-border bg-danger-bg px-3.5 py-2.5 text-[14px] text-danger">
                  {errorMsg}
                </div>
              ) : null}
              <Button type="submit" variant="primary" className="w-full" disabled={submitting} data-testid="portal-register-submit">
                {submitting ? t("auth.creatingAccount") : t("auth.createAccount")}
              </Button>
            </form>
          )}

          <div className="mt-4 flex items-center justify-between border-t border-hairline pt-3 text-[14px]">
            <button type="button" onClick={() => onNavigate("/docs")} className="text-secondary hover:text-primary cursor-pointer">
              {t("common.docs")}
            </button>
            {registrationEnabled ? (
              <button type="button" onClick={onBackToSignIn} className="text-tertiary hover:text-primary cursor-pointer">
                {t("auth.backToSignIn")}
              </button>
            ) : null}
          </div>
        </Panel>
      </main>
    </div>
  );
}
