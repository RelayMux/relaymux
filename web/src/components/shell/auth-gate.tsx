import { Eye, EyeOff, KeyRound, Lock, Mail } from "lucide-react";
import { useState, type FormEvent } from "react";
import { Alert, Button, Input, Panel } from "@/components/ui";
import { useI18n } from "@/i18n";
import { ApiError, loginSession, type SessionState } from "@/lib/api";
import type { BrandConfig } from "@/lib/brand";
import { AppearanceControls, BrandMark, Topbar } from "./topbar";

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
  const { t } = useI18n();
  const [showPassword, setShowPassword] = useState(false);
  const [needsTotp, setNeedsTotp] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [errorMsg, setErrorMsg] = useState("");

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (submitting) return;
    const values = new FormData(event.currentTarget);
    setErrorMsg("");
    setSubmitting(true);
    try {
      const sess = await loginSession(
        String(values.get("email") ?? ""),
        String(values.get("password") ?? ""),
        needsTotp ? String(values.get("totp") ?? "") : undefined,
      );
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
    <div className="flex min-h-dvh flex-col bg-bg text-fg">
      <Topbar>
        <div className="mx-auto flex h-14 max-w-[1280px] items-center justify-between gap-2 px-4 md:px-6">
          <Button variant="ghost" className="min-w-0 px-0" onClick={() => onNavigate("/docs")}><BrandMark name={brand.brandName} /></Button>
          <div className="flex items-center gap-1"><AppearanceControls /></div>
        </div>
      </Topbar>
      <main className="mx-auto flex w-full max-w-screen-lg flex-1 items-center justify-center gap-12 px-4 py-10 md:px-8">
        <aside className="hidden min-w-0 max-w-sm space-y-3 md:block">
          <p className="text-3xl font-bold tracking-(--tracking-display)">{brand.subtitle || brand.brandName}</p>
          <p className="text-fg-2">{brand.description}</p>
        </aside>
        <Panel className="w-full max-w-[408px] shrink-0 md:w-[408px]">
          <div className="space-y-5 p-5 sm:p-7">
            <div>
              <h1 className="text-xl font-bold">{title}</h1>
              <p className="mt-1 text-fg-2">{subtitle}</p>
            </div>
            <form className="space-y-4" onSubmit={(event) => void handleSubmit(event)}>
              <Input id="auth-email" name="email" label={t("auth.email")} data-testid="auth-email"
                type="email" autoComplete="username" placeholder="name@company.com" required
                leadingIcon={<Mail className="size-4" />} className="h-10" />
              <Input id="auth-password" name="password" label={t("auth.password")} data-testid="auth-password"
                type={showPassword ? "text" : "password"} autoComplete="current-password" required
                leadingIcon={<Lock className="size-4" />} className="h-10"
                trailingSlot={<Button variant="ghost" size="icon" className="size-6"
                  aria-label={t("auth.passwordVisibility")} aria-pressed={showPassword}
                  onClick={() => setShowPassword((value) => !value)}>
                  {showPassword ? <EyeOff aria-hidden="true" className="size-4" /> : <Eye aria-hidden="true" className="size-4" />}
                </Button>} />
              {needsTotp ? (
                <Input id="auth-totp" name="totp" label={t("auth.totpCode")} data-testid="auth-totp"
                  inputMode="numeric" maxLength={6} autoComplete="one-time-code" autoFocus
                  placeholder="123456" required leadingIcon={<KeyRound className="size-4" />} className="h-10 tabular-mono" />
              ) : null}
              {errorMsg ? <Alert type="error" content={errorMsg} /> : null}
              <Button variant="primary" type="submit" size="lg" className="w-full"
                loading={submitting} disabled={submitting} data-testid="auth-submit">
                {submitting ? t("auth.signingIn") : t("auth.signIn")}
              </Button>
              {!requireAdmin && registrationEnabled && onOpenRegister ? (
                <Button variant="outline" size="lg" className="w-full" onClick={onOpenRegister}
                  data-testid="auth-open-register">{t("auth.createAccount")}</Button>
              ) : null}
            </form>
            <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border pt-3">
              <Button variant="ghost" size="sm" onClick={() => onNavigate("/docs")}>{t("common.docs")}</Button>
              <Button variant="ghost" size="sm" onClick={() => setNeedsTotp((value) => !value)}
                aria-expanded={needsTotp} aria-controls={needsTotp ? "auth-totp" : undefined}>
                {needsTotp ? t("auth.hideTotp") : t("auth.useTotp")}
              </Button>
            </div>
          </div>
        </Panel>
      </main>
      {!brand.hideAttribution ? <footer className="p-4 text-center text-xs text-fg-2">{t("common.poweredBy")}</footer> : null}
    </div>
  );
}
