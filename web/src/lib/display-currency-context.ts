import { createContext, useContext } from "react";
import { formatMicroAmount } from "./api";

export type Currency = "CNY" | "USD";
export type DisplayFX = { rate_ppm: string; quoted_at: string; stale: boolean };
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
  return (micro: number, source: string, digits?: number): string => {
    if (!fx || !selected || source === selected || (source !== "CNY" && source !== "USD") ||
      !Number.isSafeInteger(micro) || !/^[0-9]{7,8}$/.test(fx.rate_ppm)) {
      return formatMicroAmount(micro, source, digits);
    }
    const rate = BigInt(fx.rate_ppm);
    if (rate < 4_000_000n || rate > 10_000_000n) return formatMicroAmount(micro, source, digits);
    const abs = BigInt(Math.abs(micro));
    const numerator = source === "USD" ? abs * rate : abs * 1_000_000n;
    const denominator = source === "USD" ? 1_000_000n : rate;
    const precision = Math.min(6, Math.max(2, digits ?? (abs > 0n && numerator < denominator * 100_000n ? 6 : 2)));
    const step = (10n ** BigInt(6 - precision)) * denominator;
    const rounded = (numerator + step / 2n) / step;
    const base = 10n ** BigInt(precision);
    const fraction = (rounded % base).toString().padStart(precision, "0");
    const symbol = selected === "CNY" ? "¥" : "$";
    if (abs > 0n && rounded === 0n) return `≈ ${micro < 0 ? "−" : ""}<${symbol}0.000001`;
    const formatted = (rounded / base).toLocaleString("en-US");
    return `≈ ${micro < 0 ? "−" : ""}${symbol}${formatted}.${fraction}`;
  };
}
