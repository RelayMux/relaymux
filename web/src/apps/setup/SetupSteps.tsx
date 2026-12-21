import { type FormEvent, useEffect, useState } from "react";
import { Button, Input, SkeletonBar } from "@/components/ui";
import { Checkbox } from "@/components/ui/form-controls";
import type { SetupKey } from "@/i18n/en-setup";
import { useSetupText } from "@/i18n/setup";
import { ApiError, apiRequest, initializeSetup } from "@/lib/api";
import type { BrandConfig } from "@/lib/brand";

function StepError({ message }: { message: string }) {
  return <p role="alert" className="break-words rounded-arco-medium bg-arco-danger-light-1 px-3 py-2 text-sm text-arco-danger-6">{message}</p>;
}

export function AdministratorStep({
  requiresToken,
  initialToken,
  onComplete,
  onConflict,
}: {
  requiresToken: boolean;
  initialToken: string;
  onComplete: () => void;
  onConflict: () => void;
}) {
  const text = useSetupText();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [confirmation, setConfirmation] = useState("");
  const [token, setToken] = useState<string>();
  const [visible, setVisible] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<SetupKey | null>(null);
  const lengthMet = Array.from(password.trim()).length >= 10;
  const mismatch = confirmation !== "" && confirmation !== password;
  const setupToken = token ?? initialToken;
  const canSubmit = lengthMet && confirmation === password && (!requiresToken || setupToken.length > 0);

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!canSubmit || busy) return;
    setBusy(true);
    setError(null);
    try {
      await initializeSetup({ email, password, ...(requiresToken ? { setup_token: setupToken } : {}) });
      onComplete();
    } catch (err) {
      if (err instanceof ApiError) {
        if (err.code === "already_initialized") {
          onConflict();
          return;
        }
        if (err.code === "invalid_setup_token") {
          setError("setup.tokenRejected");
          return;
        }
        if (err.status === 429) {
          setError("setup.rateLimited");
          return;
        }
        if (err.status === 400) {
          setError("setup.invalidAccount");
          return;
        }
      }
      setError("setup.createFailed");
    } finally {
      setBusy(false);
    }
  }

  return (
    <form className="space-y-4" onSubmit={submit}>
      <Input id="setup-email" label={text["setup.email"]} type="email" autoComplete="username"
        autoCapitalize="none" value={email} onChange={(e) => setEmail(e.target.value)} disabled={busy} required />
      <div className="space-y-1">
        <Input id="setup-password" label={text["setup.password"]} type={visible ? "text" : "password"}
          autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)}
          aria-describedby="setup-password-hint" disabled={busy} required
          trailingSlot={
            <Button size="sm" aria-label={text[visible ? "setup.hidePassword" : "setup.showPassword"]}
              aria-controls="setup-password setup-password-confirm" aria-pressed={visible} onClick={() => setVisible(!visible)}>
              {text[visible ? "setup.hide" : "setup.show"]}
            </Button>
          } />
        <p id="setup-password-hint" aria-live="polite" className={lengthMet ? "text-sm text-arco-success-6" : "text-sm text-arco-text-2"}>
          {text[lengthMet ? "setup.passwordMinimumMet" : "setup.passwordMinimum"]}
        </p>
      </div>
      <div className="space-y-1">
        <Input id="setup-password-confirm" label={text["setup.confirmPassword"]} type={visible ? "text" : "password"}
          autoComplete="new-password" value={confirmation} onChange={(e) => setConfirmation(e.target.value)}
          aria-invalid={mismatch || undefined} aria-describedby={mismatch ? "setup-password-match" : undefined} disabled={busy} required />
        {mismatch && <p id="setup-password-match" className="text-sm text-arco-danger-6">{text["setup.passwordMismatch"]}</p>}
      </div>
      {requiresToken && (
        <Input id="setup-token" label={text["setup.token"]} type="password" autoComplete="off"
          value={setupToken} onChange={(e) => setToken(e.target.value)} disabled={busy} required />
      )}
      {error && <StepError message={text[error]} />}
      <Button type="submit" variant="primary" className="w-full" disabled={!canSubmit} loading={busy}>
        {text["setup.createAndContinue"]}
      </Button>
    </form>
  );
}

type Currency = "" | "USD" | "CNY";
interface SiteSettings {
  settings: { revision: number; base_currency: Currency };
  console_config: { registration_enabled: boolean };
}

function fetchSiteSettings() {
  return apiRequest<SiteSettings>("/api/v1/admin/settings");
}

async function fetchDefaultBrand() {
  const { data } = await apiRequest<{ data: BrandConfig[] }>("/api/v1/admin/brands");
  return data.find((entry) => entry.host === "default");
}

export function SiteSettingsStep({ generatedKey, onContinue }: { generatedKey: boolean; onContinue: () => void }) {
  const text = useSetupText();
  const [original, setOriginal] = useState<SiteSettings | null>(null);
  const [originalName, setOriginalName] = useState("");
  const [name, setName] = useState("");
  const [currency, setCurrency] = useState<Currency>("");
  const [registration, setRegistration] = useState(false);
  const [loadFailed, setLoadFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<SetupKey | null>(null);

  useEffect(() => {
    let active = true;
    void Promise.all([fetchSiteSettings(), fetchDefaultBrand()]).then(([current, brand]) => {
      if (!active) return;
      const currentName = brand?.brandName ?? "";
      setOriginal(current);
      setOriginalName(currentName);
      setName(currentName);
      setCurrency(current.settings.base_currency);
      setRegistration(current.console_config.registration_enabled);
    }).catch(() => {
      if (active) setLoadFailed(true);
    });
    return () => { active = false; };
  }, [attempt]);

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!original || busy) return;
    const nextName = name.trim();
    const updateCurrency = currency !== "" && currency !== original.settings.base_currency;
    const updateRegistration = registration !== original.console_config.registration_enabled;
    setBusy(true);
    setError(null);
    try {
      if (updateCurrency || updateRegistration) {
        const current = await fetchSiteSettings();
        const changeCurrency = updateCurrency && currency !== current.settings.base_currency;
        const changeRegistration = updateRegistration && registration !== current.console_config.registration_enabled;
        if (changeCurrency || changeRegistration) {
          await apiRequest("/api/v1/admin/settings", {
            method: "PUT",
            body: {
              ...(changeCurrency ? { commerce: { revision: current.settings.revision, base_currency: currency } } : {}),
              ...(changeRegistration ? { console_config: { registration_enabled: registration } } : {}),
            },
          });
        }
      }
      if (nextName && nextName !== originalName) {
        const brand = await fetchDefaultBrand();
        if (brand?.brandName !== nextName) {
          await apiRequest("/api/v1/admin/brands", {
            method: "PUT",
            body: { ...brand, host: "default", brandName: nextName },
          });
        }
      }
      onContinue();
    } catch (err) {
      setError(err instanceof ApiError && err.status === 429 ? "setup.rateLimited" : "setup.saveFailed");
    } finally {
      setBusy(false);
    }
  }

  return (
    <form className="space-y-4" onSubmit={save}>
      {generatedKey && <p role="note" className="rounded-arco-medium bg-arco-fill-1 p-3 text-sm text-arco-text-1">{text["setup.backupKey"]}</p>}
      {original ? (
        <>
          <Input id="setup-site-name" label={text["setup.brandName"]} value={name}
            disabled={busy} onChange={(e) => setName(e.target.value)} />
          <div className="flex flex-col gap-1.5 text-sm text-arco-text-2">
            <label htmlFor="setup-currency">{text["setup.baseCurrency"]}</label>
            <select id="setup-currency" value={currency} disabled={busy}
              className="h-9 w-full rounded-arco-medium border border-arco-border-2 bg-arco-bg-2 px-3 text-arco-text-1 focus-visible:outline-2 focus-visible:outline-arco-primary-6"
              onChange={(e) => setCurrency(e.target.value as Currency)}>
              {original.settings.base_currency === "" && <option value="">{text["setup.defaultCurrency"]}</option>}
              <option value="USD">USD</option>
              <option value="CNY">CNY</option>
            </select>
          </div>
          <Checkbox checked={registration} disabled={busy} onChange={(e) => setRegistration(e.target.checked)}>
            {text["setup.allowRegistration"]}
          </Checkbox>
          {error && <StepError message={text[error]} />}
        </>
      ) : loadFailed ? (
        <>
          <StepError message={text["setup.settingsUnavailable"]} />
          <Button onClick={() => { setLoadFailed(false); setAttempt((count) => count + 1); }}>{text["setup.retry"]}</Button>
        </>
      ) : (
        <div role="status" className="space-y-2">
          <p className="text-sm text-arco-text-2">{text["setup.loadingSettings"]}</p>
          <SkeletonBar className="h-9 w-full" />
        </div>
      )}
      <div className="flex flex-col gap-2 sm:flex-row sm:justify-end">
        <Button disabled={busy} onClick={onContinue}>{text["setup.skipSite"]}</Button>
        {original && <Button type="submit" variant="primary" loading={busy}>{text["setup.saveContinue"]}</Button>}
      </div>
    </form>
  );
}

export function SecurityStep({ onComplete }: { onComplete: () => void }) {
  const text = useSetupText();
  const [enrollment, setEnrollment] = useState<{ secret: string; otpauth_uri: string } | null>(null);
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<SetupKey | null>(null);

  async function start() {
    if (busy) return;
    setBusy(true);
    setError(null);
    try {
      setEnrollment(await apiRequest<NonNullable<typeof enrollment>>("/api/v1/admin/auth/totp/setup", { method: "POST" }));
    } catch (err) {
      setError(err instanceof ApiError && err.status === 429 ? "setup.rateLimited" : "setup.totpFailed");
    } finally {
      setBusy(false);
    }
  }

  async function enable(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!enrollment || code.length !== 6 || busy) return;
    setBusy(true);
    setError(null);
    try {
      await apiRequest("/api/v1/admin/auth/totp/enable", { method: "POST", body: { code } });
      onComplete();
    } catch (err) {
      if (err instanceof ApiError && err.code === "invalid_totp") setError("setup.totpInvalid");
      else if (err instanceof ApiError && err.status === 429) setError("setup.rateLimited");
      else setError("setup.totpFailed");
    } finally {
      setBusy(false);
    }
  }

  return (
    <form className="space-y-4" onSubmit={enable}>
      <p className="text-sm leading-6 text-arco-text-2">
        {text[enrollment ? "setup.totpInstructions" : "setup.totpDescription"]}
      </p>
      {enrollment && (
        <>
          <dl className="min-w-0 space-y-3 rounded-arco-medium border border-arco-border-1 bg-arco-fill-1 p-3 text-sm">
            <div>
              <dt className="mb-1 font-medium">{text["setup.totpSecret"]}</dt>
              <dd className="break-all"><code>{enrollment.secret}</code></dd>
            </div>
            <div>
              <dt className="mb-1 font-medium">{text["setup.totpURI"]}</dt>
              <dd className="break-all"><code>{enrollment.otpauth_uri}</code></dd>
            </div>
          </dl>
          <Input id="setup-totp" label={text["setup.totpCode"]} autoComplete="one-time-code" inputMode="numeric"
            value={code} onChange={(e) => setCode(e.target.value.replace(/\D/g, "").slice(0, 6))}
            className="tabular-nums" disabled={busy} required />
        </>
      )}
      {error && <StepError message={text[error]} />}
      <div className="flex flex-col gap-2 sm:flex-row sm:justify-end">
        <Button disabled={busy} onClick={onComplete}>{text["setup.totpSkip"]}</Button>
        {enrollment ? (
          <Button type="submit" variant="primary" loading={busy} disabled={code.length !== 6}>{text["setup.totpEnable"]}</Button>
        ) : (
          <Button variant="primary" loading={busy} onClick={() => void start()}>{text["setup.totpStart"]}</Button>
        )}
      </div>
    </form>
  );
}
