export interface SessionUser {
  id: string;
  email: string;
  role: "admin" | "user";
  status: string;
  balance_micro: number;
  held_micro: number;
  totp_enabled: boolean;
}

export interface SessionState {
  user: SessionUser;
  csrf_token: string;
  expires_at?: string;
}

export interface SetupStatus {
  needs_setup: boolean;
  requires_token: boolean;
  secret_key_auto_generated?: boolean;
}

export interface SetupInitializeInput {
  email: string;
  password: string;
  setup_token?: string;
  brand_name?: string;
  base_currency?: "USD" | "CNY";
  registration_enabled?: boolean;
}

export class ApiError extends Error {
  status: number;
  code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

let cachedCsrfToken = "";

export function setCsrfToken(token: string) {
  cachedCsrfToken = token;
}

export function getCsrfToken(): string {
  return cachedCsrfToken;
}

let ledgerIdentity: { currency: string; generation: string } | undefined;

export function setLedgerIdentity(currency: string, generation: string) {
  ledgerIdentity = (currency === "USD" || currency === "CNY") && /^[1-9][0-9]*$/.test(generation)
    ? { currency, generation } : undefined;
}

export async function apiRequest<T>(
  path: string,
  options: {
    method?: string;
    body?: unknown;
    csrf?: string;
  } = {},
): Promise<T> {
  const method = (options.method ?? "GET").toUpperCase();
  const headers: Record<string, string> = {};
  if (options.body !== undefined) {
    headers["Content-Type"] = "application/json";
  }
  if (method !== "GET" && method !== "HEAD" && method !== "OPTIONS") {
    if (ledgerIdentity && /^\/api\/v1\/(?:portal|admin)\//.test(path)) {
      headers["X-RelayMux-Ledger-Currency"] = ledgerIdentity.currency;
      headers["X-RelayMux-Ledger-Generation"] = ledgerIdentity.generation;
    }
    const token = options.csrf ?? cachedCsrfToken;
    if (token) {
      headers["X-CSRF-Token"] = token;
    }
  }
  const res = await fetch(path, {
    method,
    headers,
    credentials: "include",
    body: options.body !== undefined ? JSON.stringify(options.body) : undefined,
  });
  const text = await res.text();
  let parsed: unknown = null;
  if (text) {
    try {
      parsed = JSON.parse(text);
    } catch {
      parsed = null;
    }
  }
  if (!res.ok) {
    let code = "request_failed";
    let message = `HTTP ${res.status}`;
    if (parsed && typeof parsed === "object") {
      const obj = parsed as Record<string, unknown>;
      if (obj.error && typeof obj.error === "object") {
        const errObj = obj.error as Record<string, unknown>;
        if (typeof errObj.code === "string") code = errObj.code;
        if (typeof errObj.message === "string") message = errObj.message;
      } else if (typeof obj.error === "string") {
        message = obj.error;
      }
    }
    throw new ApiError(res.status, code, message);
  }
  return parsed as T;
}

export async function fetchSession(): Promise<SessionState | null> {
  const data = await apiRequest<{
    authenticated: boolean;
    user?: SessionUser;
    csrf_token?: string;
  }>("/api/v1/auth/session");
  if (!data.authenticated || !data.user || !data.csrf_token) {
    setCsrfToken("");
    return null;
  }
  setCsrfToken(data.csrf_token);
  return { user: data.user, csrf_token: data.csrf_token };
}

export function fetchSetupStatus(): Promise<SetupStatus> {
  return apiRequest<SetupStatus>("/api/v1/public/setup/status");
}

export async function initializeSetup(input: SetupInitializeInput): Promise<SessionState> {
  const session = await apiRequest<SessionState>("/api/v1/public/setup/initialize", {
    method: "POST",
    body: { ...input, email: input.email.trim() },
  });
  setCsrfToken(session.csrf_token);
  return session;
}

export async function loginSession(
  email: string,
  password: string,
  totpCode?: string,
): Promise<SessionState> {
  const data = await apiRequest<SessionState>("/api/v1/auth/login", {
    method: "POST",
    body: {
      email: email.trim(),
      password,
      totp_code: totpCode?.trim() || undefined,
    },
  });
  setCsrfToken(data.csrf_token);
  return data;
}

export async function registerSession(
  email: string,
  password: string,
): Promise<SessionState> {
  const data = await apiRequest<SessionState>("/api/v1/auth/register", {
    method: "POST",
    body: {
      email: email.trim(),
      password,
    },
  });
  setCsrfToken(data.csrf_token);
  return data;
}

export async function logoutSession(): Promise<void> {
  try {
    await apiRequest<{ ok: boolean }>("/api/v1/auth/logout", { method: "POST" });
  } finally {
    setCsrfToken("");
  }
}

export function currencySymbol(currency?: string): string {
  if (currency === "USD") return "$";
  if (currency === "CNY") return "¥";
  return "";
}

export function formatMicroAmount(micro: number | string, currency?: string, digits?: number): string {
  if (typeof micro === "string") {
    if (!/^-?[0-9]+$/.test(micro)) return "—";
    const exact = BigInt(micro);
    const abs = exact < 0n ? -exact : exact;
    const fraction = (abs % 1_000_000n).toString().padStart(6, "0").replace(/0+$/, "");
    return (exact < 0n ? "-" : "") + currencySymbol(currency) + (abs / 1_000_000n).toLocaleString("en-US") + (fraction ? "." + fraction : "");
  }
  const units = micro / 1_000_000;
  const sym = currencySymbol(currency);
  const precision = units !== 0 && Math.abs(units) < 0.00005 ? Math.max(6, digits ?? 0) : digits ?? (units !== 0 && Math.abs(units) < 0.10 ? 4 : 2);
  const abs = Math.abs(units).toLocaleString("en-US", {
    minimumFractionDigits: precision,
    maximumFractionDigits: precision,
  });
  const sign = micro < 0 ? "-" : "";
  return sym ? `${sign}${sym}${abs}` : `${sign}${abs}`;
}

export function formatCredits(micro: number): string {
  const units = micro / 1_000_000;
  return units.toLocaleString("en-US", {
    minimumFractionDigits: 2,
    maximumFractionDigits: 4,
  });
}

export function formatRelativeReset(isoTime: string): string {
  const diffMs = new Date(isoTime).getTime() - Date.now();
  if (Number.isNaN(diffMs) || diffMs <= 0) return "now";
  const totalMin = Math.floor(diffMs / 60_000);
  const days = Math.floor(totalMin / 1440);
  const hours = Math.floor((totalMin % 1440) / 60);
  const mins = totalMin % 60;
  if (days > 0) return `${days}d ${hours}h`;
  if (hours > 0) return `${hours}h ${mins}m`;
  return `${mins}m`;
}
