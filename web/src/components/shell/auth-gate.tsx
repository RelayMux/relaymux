import { Contrast, KeyRound, Lock } from "lucide-react";
import { type FormEvent, useState } from "react";
import { Button, Input, Panel } from "@/components/ui";
import { useI18n } from "@/i18n";
import { ApiError, loginSession, type SessionState } from "@/lib/api";
import type { BrandConfig } from "@/lib/brand";
import { useTheme } from "@/lib/theme";

export function AuthGate({
  brand,
  title,
  subtitle,
  requireAdmin = false,
  registrationEnabled = false,
  onAuthenticated,
  onNavigate,
  onOpenRegister,
}: {
  brand: BrandConfig;
  title: string;
  subtitle: string;
  requireAdmin?: boolean;
  registrationEnabled?: boolean;
  onAuthenticated: (session: SessionState) => void;
  onNavigate: (path: string) => void;
  onOpenRegister?: () => void;
}) {
  const { toggleTheme } = useTheme();
  const { locale, toggleLocale, t } = useI18n();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [totpCode, setTotpCode] = useState("");
  const [needsTotp, setNeedsTotp] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [errorMsg, setErrorMsg] = useState("");

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setErrorMsg("");
    setSubmitting(true);
    try {
      const sess = await loginSession(email, password, needsTotp ? totpCode : undefined);
      if (requireAdmin && sess.user.role !== "admin") {
        setErrorMsg(t("auth.adminRequired"));
        return;
      }
      onAuthenticated(sess);
    } catch (err) {
      if (err instanceof ApiError && err.code === "totp_required") {
        setNeedsTotp(true);
        setErrorMsg(t("auth.totpRequired"));
      } else if (err instanceof ApiError) {
        setErrorMsg(err.message);
      } else {
        setErrorMsg(t("auth.signInFailed"));
      }
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <div className="flex min-h-screen w-full flex-col bg-canvas text-primary">
      <header className="border-b border-hairline bg-panel">
        <div className="mx-auto flex h-12 max-w-[1320px] items-center justify-between px-4 md:px-6">
          <button
            type="button"
            onClick={() => onNavigate("/docs")}
            className="flex items-center gap-2 text-[14px] font-semibold tracking-[-0.01em] text-primary cursor-pointer"
          >
            <span className="flex h-6 w-6 items-center justify-center rounded-control border border-accent-border bg-accent-subtle text-[12px] font-semibold text-accent tabular-mono">
              {brand.brandName.slice(0, 2).toUpperCase()}
            </span>
            <span>{brand.brandName}</span>
          </button>
          <div className="flex items-center gap-1.5">
            <Button
              size="sm"
              variant="ghost"
              onClick={toggleLocale}
              aria-label={t("common.toggleLanguage")}
              className="tabular-mono"
            >
              {locale === "en" ? "EN" : "ZH"}
            </Button>
            <Button
              size="icon"
              variant="secondary"
              onClick={toggleTheme}
              aria-label={t("common.toggleTheme")}
              data-testid="theme-toggle"
            >
              <Contrast className="h-4 w-4" />
            </Button>
          </div>
        </div>
      </header>

      <main className="flex flex-1 items-center justify-center p-4">
        <Panel className="w-full max-w-[380px] p-6">
          <div className="flex items-center gap-2.5">
            <div className="flex h-8 w-8 items-center justify-center rounded-control border border-hairline bg-elevated text-accent">
              <Lock className="h-4 w-4" />
            </div>
            <div className="min-w-0">
              <h1 className="text-[24px] font-semibold tracking-[-0.02em] text-primary">{title}</h1>
              <p className="mt-1 text-[14px] text-secondary">{subtitle}</p>
            </div>
          </div>

          <form onSubmit={handleSubmit} className="mt-5 space-y-3.5">
            <Input
              id="auth-email"
              label={t("auth.email")}
              type="email"
              required
              autoComplete="username"
              value={email}
              onChange={(e) => setEmail(e.target.value)}
              placeholder="name@company.com"
            />
            <Input
              id="auth-password"
              label={t("auth.password")}
              type="password"
              required
              autoComplete="current-password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              placeholder="••••••••"
            />
            {needsTotp ? (
              <Input
                id="auth-totp"
                label={t("auth.totpCode")}
                type="text"
                inputMode="numeric"
                maxLength={6}
                required
                value={totpCode}
                onChange={(e) => setTotpCode(e.target.value)}
                placeholder="123456"
                leadingIcon={<KeyRound className="h-3.5 w-3.5" />}
                className="tabular-mono"
              />
            ) : null}

            {errorMsg ? (
              <div
                role="alert"
                className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[12px] text-danger"
              >
                {errorMsg}
              </div>
            ) : null}

            <Button
              type="submit"
              variant="primary"
              className="w-full"
              loading={submitting}
              disabled={submitting}
              data-testid="auth-submit"
            >
              {submitting ? t("auth.signingIn") : t("auth.signIn")}
            </Button>
            {!requireAdmin && registrationEnabled && onOpenRegister ? (
              <Button
                type="button"
                variant="secondary"
                className="w-full"
                onClick={onOpenRegister}
                data-testid="auth-open-register"
              >
                {t("auth.createAccount")}
              </Button>
            ) : null}
          </form>

          <div className="mt-4 flex items-center justify-between border-t border-hairline pt-3 text-[12px]">
            <button
              type="button"
              onClick={() => onNavigate("/docs")}
              className="text-secondary hover:text-primary cursor-pointer"
            >
              {t("common.docs")}
            </button>
            <button
              type="button"
              onClick={() => setNeedsTotp((v) => !v)}
              className="text-tertiary hover:text-primary cursor-pointer"
            >
              {needsTotp ? t("auth.hideTotp") : t("auth.useTotp")}
            </button>
          </div>
        </Panel>
      </main>
    </div>
  );
}
