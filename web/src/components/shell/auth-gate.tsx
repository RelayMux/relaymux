import { KeyRound, Languages, Lock, Mail, Moon, Sun } from "lucide-react";
import { useState } from "react";
import {
  ConsoleAlert,
  ConsoleButton,
  ConsoleCard,
  ConsoleField,
  ConsoleForm,
  ConsoleFormItem,
  ConsoleIconButton,
  ConsoleInput,
  ConsolePasswordInput,
  ConsoleText,
} from "@/components/ui/console-layout";
import { useI18n } from "@/i18n";
import { ApiError, loginSession, type SessionState } from "@/lib/api";
import type { BrandConfig } from "@/lib/brand";
import { useTheme } from "@/lib/theme";

interface LoginValues {
  email?: string;
  password?: string;
  totp?: string;
}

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
  const { theme, toggleTheme } = useTheme();
  const { toggleLocale, t } = useI18n();
  const [needsTotp, setNeedsTotp] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [errorMsg, setErrorMsg] = useState("");
  const brandInitials = brand.brandName.slice(0, 2).toUpperCase() || "RM";

  async function handleSubmit(values: LoginValues) {
    setErrorMsg("");
    setSubmitting(true);
    try {
      const sess = await loginSession(
        values.email ?? "",
        values.password ?? "",
        needsTotp ? (values.totp ?? "") : undefined,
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
    <div className="flex min-h-screen w-full text-arco-text-1">
      <aside
        className="hidden w-[40%] max-w-[520px] min-w-[380px] shrink-0 flex-col justify-between border-r border-arco-border-2 bg-arco-bg-2 p-10 lg:flex"
        aria-label={brand.brandName}
      >
        <button
          type="button"
          onClick={() => onNavigate("/docs")}
          className="inline-flex max-w-full cursor-pointer items-center gap-3 self-start border-0 bg-transparent p-0 text-left focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-arco-primary-6"
        >
          <span
            aria-hidden="true"
            className="inline-flex h-10 w-10 shrink-0 items-center justify-center rounded-arco-medium bg-arco-primary-6 text-[14px] font-semibold text-arco-white"
          >
            {brandInitials}
          </span>
          <span className="truncate text-[18px] font-semibold leading-none text-arco-text-1">
            {brand.brandName}
          </span>
        </button>

        <div className="max-w-[360px]">
          <span className="mb-2 block text-[12px] font-semibold tracking-[0.04em] text-arco-primary-6 uppercase">
            {brand.subtitle}
          </span>
          <ConsoleText type="secondary" className="block text-[15px]">
            {brand.description}
          </ConsoleText>
        </div>

        <ConsoleText type="secondary" className="text-[12px]">
          {!brand.hideAttribution ? t("common.poweredBy") : ""}
        </ConsoleText>
      </aside>

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex min-h-[60px] items-center justify-between gap-2 px-4 py-3 lg:justify-end lg:px-7 lg:pt-5">
          <button
            type="button"
            onClick={() => onNavigate("/docs")}
            className="inline-flex max-w-full cursor-pointer items-center gap-2 border-0 bg-transparent p-0 text-left focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-arco-primary-6 lg:hidden"
          >
            <span
              aria-hidden="true"
              className="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-arco-medium bg-arco-primary-6 text-[12px] font-semibold text-arco-white"
            >
              {brandInitials}
            </span>
            <span className="truncate text-[16px] font-semibold leading-none text-arco-text-1">
              {brand.brandName}
            </span>
          </button>
          <div className="flex shrink-0 items-center gap-2">
            <ConsoleIconButton
              label={t("common.toggleLanguage")}
              icon={<Languages className="h-4 w-4" aria-hidden="true" />}
              onClick={toggleLocale}
              testId="locale-toggle"
            />
            <ConsoleIconButton
              label={t("common.toggleTheme")}
              icon={
                theme === "dark" ? (
                  <Sun className="h-4 w-4" aria-hidden="true" />
                ) : (
                  <Moon className="h-4 w-4" aria-hidden="true" />
                )
              }
              onClick={toggleTheme}
              testId="theme-toggle"
            />
          </div>
        </header>

        <main className="flex w-full flex-1 items-center justify-center px-4 py-6">
          <ConsoleCard bordered={false} className="w-full max-w-[408px] rounded-arco-medium">
            <div className="mb-5 flex items-start gap-3">
              <span
                aria-hidden="true"
                className="inline-flex h-10 w-10 shrink-0 items-center justify-center rounded-arco-medium bg-arco-primary-light-1 text-arco-primary-6"
              >
                <Lock className="h-4 w-4" />
              </span>
              <div className="min-w-0">
                <h1 className="m-0 text-[20px] font-semibold leading-7 text-arco-text-1">
                  {title}
                </h1>
                <ConsoleText type="secondary" className="mt-1 block text-[14px]">
                  {subtitle}
                </ConsoleText>
              </div>
            </div>

            <ConsoleForm
              layout="vertical"
              onSubmit={(values) => void handleSubmit(values as LoginValues)}
            >
              <ConsoleField id="auth-email" label={t("auth.email")}>
                <ConsoleFormItem field="email" rules={[{ required: true }, { type: "email" }]}>
                  <ConsoleInput
                    id="auth-email"
                    data-testid="auth-email"
                    type="email"
                    size="large"
                    autoComplete="username"
                    placeholder="name@company.com"
                    prefix={<Mail className="h-4 w-4" aria-hidden="true" />}
                  />
                </ConsoleFormItem>
              </ConsoleField>

              <ConsoleField id="auth-password" label={t("auth.password")}>
                <ConsoleFormItem field="password" rules={[{ required: true }]}>
                  <ConsolePasswordInput
                    id="auth-password"
                    data-testid="auth-password"
                    size="large"
                    autoComplete="current-password"
                    placeholder="••••••••"
                    prefix={<Lock className="h-4 w-4" aria-hidden="true" />}
                  />
                </ConsoleFormItem>
              </ConsoleField>

              {needsTotp ? (
                <ConsoleField id="auth-totp" label={t("auth.totpCode")}>
                  <ConsoleFormItem field="totp" rules={[{ required: true }]}>
                    <ConsoleInput
                      id="auth-totp"
                      data-testid="auth-totp"
                      type="text"
                      inputMode="numeric"
                      maxLength={6}
                      autoComplete="one-time-code"
                      autoFocus
                      size="large"
                      placeholder="123456"
                      prefix={<KeyRound className="h-4 w-4" aria-hidden="true" />}
                      className="tabular-mono"
                    />
                  </ConsoleFormItem>
                </ConsoleField>
              ) : null}

              {errorMsg ? (
                <div className="mb-4">
                  <ConsoleAlert type="error" showIcon content={errorMsg} />
                </div>
              ) : null}

              <div className="flex flex-col gap-3">
                <ConsoleButton
                  type="primary"
                  size="large"
                  long
                  htmlType="submit"
                  loading={submitting}
                  disabled={submitting}
                  testId="auth-submit"
                >
                  {submitting ? t("auth.signingIn") : t("auth.signIn")}
                </ConsoleButton>

                {!requireAdmin && registrationEnabled && onOpenRegister ? (
                  <ConsoleButton
                    type="secondary"
                    size="large"
                    long
                    onClick={onOpenRegister}
                    testId="auth-open-register"
                  >
                    {t("auth.createAccount")}
                  </ConsoleButton>
                ) : null}
              </div>
            </ConsoleForm>

            <div className="mt-4 flex flex-wrap items-center justify-between gap-2 border-t border-arco-border-2 pt-4">
              <ConsoleButton type="text" size="small" onClick={() => onNavigate("/docs")}>
                {t("common.docs")}
              </ConsoleButton>
              <ConsoleButton
                type="text"
                size="small"
                onClick={() => setNeedsTotp((value) => !value)}
                aria-expanded={needsTotp}
                aria-controls={needsTotp ? "auth-totp" : undefined}
              >
                {needsTotp ? t("auth.hideTotp") : t("auth.useTotp")}
              </ConsoleButton>
            </div>
          </ConsoleCard>
        </main>
      </div>
    </div>
  );
}
