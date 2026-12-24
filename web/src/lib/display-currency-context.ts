import { createContext, useContext } from "react";
import { formatMicroAmount } from "./api";

export type Currency = "CNY" | "USD";
export type DisplayFX = { rate_ppm: string; source: string; quoted_at: string; stale: boolean };
type DisplayPreference = {
  currency: Currency | "";
  selected: Currency | "";
  fx?: DisplayFX;
  select: (currency: Currency) => void;
};

export const DisplayCurrencyContext = createContext<DisplayPreference>({ currency: "", selected: "", select: () => {} });

export function useDisplayCurrency() {
  return useContext(DisplayCurrencyContext);
}

export function useReferenceMoney() {
  const { selected, fx } = useDisplayCurrency();
  return (micro: number | string, source = "", digits?: number, divisor = 1): string => {
    if (typeof micro === "number" && !Number.isSafeInteger(micro)) return "—";
    if (typeof micro === "string" && !/^-?[0-9]+$/.test(micro)) return "—";
    const exact = BigInt(micro);
    const original = () => formatMicroAmount(typeof micro === "number" ? micro / divisor : micro, source, digits);
    if (!fx || !selected || source === selected || (source !== "CNY" && source !== "USD") ||
      !/^[0-9]{7,8}$/.test(fx.rate_ppm)) {
      return original();
    }
    const rate = BigInt(fx.rate_ppm);
    if (rate < 4_000_000n || rate > 10_000_000n) return original();
    const abs = exact < 0n ? -exact : exact;
    const numerator = source === "USD" ? abs * rate : abs * 1_000_000n;
    const denominator = (source === "USD" ? 1_000_000n : rate) * BigInt(divisor);
    const precision = Math.min(9, Math.max(2, digits ?? (abs > 0n && numerator < denominator * 100_000n ? 6 : 2)));
    const base = 10n ** BigInt(precision);
    const step = 1_000_000n * denominator;
    const rounded = (numerator * base + step / 2n) / step;
    const fraction = (rounded % base).toString().padStart(precision, "0");
    const symbol = selected === "CNY" ? "¥" : "$";
    if (abs > 0n && rounded === 0n) return `≈ ${exact < 0n ? "−" : ""}<${symbol}0.000001`;
    const formatted = (rounded / base).toLocaleString("en-US");
    return `≈ ${exact < 0n ? "−" : ""}${symbol}${formatted}.${fraction}`;
  };
}
