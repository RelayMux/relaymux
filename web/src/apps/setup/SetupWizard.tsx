import { Moon, Sun } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Button, Panel } from "@/components/ui";
import { useI18n } from "@/i18n";
import { useSetupText } from "@/i18n/setup";
import { fetchSession, fetchSetupStatus, type SetupStatus } from "@/lib/api";
import { useTheme } from "@/lib/theme";
import { AdministratorStep, SecurityStep, SiteSettingsStep } from "./SetupSteps";

export default function SetupWizard({
  brandName,
  initialToken,
  onNavigate,
}: {
  brandName: string;
  initialToken: string;
  onNavigate: (path: string, replace?: boolean) => void;
}) {
  const text = useSetupText();
  const { locale, toggleLocale } = useI18n();
  const { theme, toggleTheme } = useTheme();
  const [step, setStep] = useState<1 | 2 | 3>(1);
  const [status, setStatus] = useState<SetupStatus | null>(null);
  const [unavailable, setUnavailable] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const heading = useRef<HTMLHeadingElement>(null);

  function checkAgain() {
    setStatus(null);
    setUnavailable(false);
    setAttempt((count) => count + 1);
  }

  useEffect(() => {
    if (step !== 1) return;
    let active = true;
    async function check() {
      try {
        const current = await fetchSetupStatus();
        if (!active) return;
        if (current.needs_setup) {
          setStatus(current);
          return;
        }
        const session = await fetchSession();
        if (active) onNavigate(session?.user.role === "admin" ? "/admin/dashboard" : "/admin", true);
      } catch {
        if (active) setUnavailable(true);
      }
    }
    void check();
    return () => { active = false; };
  }, [attempt, step, onNavigate]);

  useEffect(() => {
    if (step !== 1) heading.current?.focus();
  }, [step]);

  const stepLabels = [text["setup.accountStep"], text["setup.siteStep"], text["setup.securityStep"]];
  const stepTitles = [text["setup.createAdmin"], text["setup.siteTitle"], text["setup.securityTitle"]];
  const ready = status !== null || step !== 1;

  return (
    <main className="flex min-h-dvh flex-col items-center justify-center bg-arco-bg-1 px-4 py-6 text-arco-text-1 sm:px-6 sm:py-10">
      <div className="w-full min-w-0 max-w-[520px]">
        <header className="mb-4 flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
          <span className="min-w-0 break-words text-lg font-semibold">{brandName}</span>
          <div className="flex flex-wrap items-center gap-2">
            <Button size="sm" aria-label={text["setup.switchLanguage"]} onClick={toggleLocale}>
              {locale === "en" ? "中文" : "English"}
            </Button>
            <Button size="icon" aria-label={text[theme === "dark" ? "setup.useLight" : "setup.useDark"]} onClick={toggleTheme}>
              {theme === "dark" ? <Sun size={17} aria-hidden="true" /> : <Moon size={17} aria-hidden="true" />}
            </Button>
          </div>
        </header>

        <Panel bodyPadding="none" className="w-full">
          <div className="min-w-0 p-5 sm:p-8">
            {ready ? (
              <ol aria-label={text["setup.progress"]} className="mb-6 grid grid-cols-3 gap-2 sm:gap-3">
                {stepLabels.map((label, index) => (
                  <li key={index} aria-current={index + 1 === step ? "step" : undefined}
                    className={index + 1 === step ? "min-w-0 font-semibold text-arco-text-1" : "min-w-0 text-arco-text-2"}>
                    <div aria-hidden="true" className={index + 1 <= step ? "mb-2 h-1 rounded-full bg-arco-primary-6" : "mb-2 h-1 rounded-full bg-arco-fill-2"} />
                    <span className="break-words text-sm">{label}</span>
                  </li>
                ))}
              </ol>
            ) : null}
            <h1 ref={heading} tabIndex={-1} className="mb-4 text-2xl font-semibold leading-tight sm:text-[28px]">
              {ready ? stepTitles[step - 1] : text["setup.title"]}
            </h1>

            {step === 1 && (status ? (
              <AdministratorStep
                requiresToken={status.requires_token}
                initialToken={initialToken}
                onComplete={() => setStep(2)}
                onConflict={checkAgain}
              />
            ) : unavailable ? (
              <div className="space-y-3">
                <p role="alert" className="text-arco-danger-6">{text["setup.unavailable"]}</p>
                <Button onClick={checkAgain}>{text["setup.retry"]}</Button>
              </div>
            ) : (
              <p role="status" className="text-arco-text-2">{text["setup.checking"]}</p>
            ))}
            {step === 2 && (
              <SiteSettingsStep
                generatedKey={status?.secret_key_auto_generated === true}
                onContinue={() => setStep(3)}
              />
            )}
            {step === 3 && <SecurityStep onComplete={() => window.location.replace("/admin/dashboard")} />}
          </div>
        </Panel>
      </div>
    </main>
  );
}
