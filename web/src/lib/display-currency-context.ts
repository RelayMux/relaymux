import { createContext, useContext } from "react";
import { formatMicroAmount } from "./api";
import { formatCatalogRate, type PriceUnit } from "./catalog-pricing";

export type Currency = "CNY" | "USD";
export type DisplayFX = { rate_ppm: string; source: string; quoted_at: string; stale: boolean };
export type ReferenceMoney = (micro: number | string, source?: string, digits?: number, divisor?: number) => string;
type DisplayPreference = {
  currency: Currency | "";
  selected: Currency | "";
  fx?: DisplayFX;
  select: (currency: Currency) => void;
};

export const DisplayCurrencyContext = createContext<DisplayPreference>({ currency: "", selected: "", select: () => {} });
export const CatalogUnitContext = createContext<PriceUnit>("1m");

const sessionSignal = "relaymux-catalog-session";

export function notifyCatalogSessionChange() {
  window.dispatchEvent(new Event(sessionSignal));
  try {
    localStorage.setItem(sessionSignal, String(Date.now()));
  } catch {
    // Focus and visibility checks also work when storage is unavailable.
  }
}

export function watchCatalogSession(check: () => void) {
  const whenVisible = () => { if (!document.hidden) check(); };
  const onStorage = (event: StorageEvent) => { if (event.key === sessionSignal) whenVisible(); };
  window.addEventListener(sessionSignal, whenVisible);
  window.addEventListener("focus", whenVisible);
  window.addEventListener("storage", onStorage);
  document.addEventListener("visibilitychange", whenVisible);
  const timer = window.setInterval(whenVisible, 10_000);
  return () => {
    window.removeEventListener(sessionSignal, whenVisible);
    window.removeEventListener("focus", whenVisible);
    window.removeEventListener("storage", onStorage);
    document.removeEventListener("visibilitychange", whenVisible);
    window.clearInterval(timer);
  };
}

export function useDisplayCurrency() {
  return useContext(DisplayCurrencyContext);
}

export function useReferenceMoney(): ReferenceMoney {
  const { selected, fx } = useDisplayCurrency();
  return (micro: number | string, source = "", digits?: number, divisor = 1): string => {
    if (!Number.isSafeInteger(divisor) || divisor < 1) return "—";
    if (typeof micro === "number" && !Number.isSafeInteger(micro)) return "—";
    if (typeof micro === "string" && !/^-?[0-9]+$/.test(micro)) return "—";
    const exact = BigInt(micro);
    const original = () => divisor === 1
      ? formatMicroAmount(micro, source, digits)
      : formatCatalogRate(micro, source, "", undefined, 1n, BigInt(divisor), digits ?? 2);
    if (!fx || (selected !== "USD" && selected !== "CNY") || source === selected || (source !== "CNY" && source !== "USD") ||
      typeof fx.rate_ppm !== "string" || !/^[0-9]{7,8}$/.test(fx.rate_ppm)) {
      return original();
    }
    const rate = BigInt(fx.rate_ppm);
    if (rate < 4_000_000n || rate > 10_000_000n) return original();
    const abs = exact < 0n ? -exact : exact;
    const numerator = source === "USD" ? abs * rate : abs * 1_000_000n;
    const denominator = (source === "USD" ? 1_000_000n : rate) * BigInt(divisor);
    const step = 1_000_000n * denominator;
    const preferred = Math.min(9, Math.max(2, digits ?? (abs > 0n && numerator < denominator * 100_000n ? 6 : 2)));
    // Preserve a nonzero amount when a compact display would round it to zero.
    const precision = abs > 0n && numerator * 2n * 10n ** BigInt(preferred) < step ? Math.max(6, preferred) : preferred;
    const base = 10n ** BigInt(precision);
    const rounded = (numerator * base + step / 2n) / step;
    const fraction = (rounded % base).toString().padStart(precision, "0");
    const symbol = selected === "CNY" ? "¥" : "$";
    if (abs > 0n && rounded === 0n) return `≈ ${exact < 0n ? "−" : ""}<${symbol}0.000001`;
    const formatted = (rounded / base).toLocaleString("en-US");
    return `≈ ${exact < 0n ? "−" : ""}${symbol}${formatted}.${fraction}`;
  };
}
