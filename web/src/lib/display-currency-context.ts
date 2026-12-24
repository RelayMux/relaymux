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
  return (micro: number | string, source: string, digits?: number): string => {
    if (typeof micro === "number" && !Number.isSafeInteger(micro)) return "—";
    if (typeof micro === "string" && !/^-?[0-9]+$/.test(micro)) return "—";
    const exact = BigInt(micro);
    const original = () => {
      if (typeof micro === "number") return formatMicroAmount(micro, source, digits);
      const abs = exact < 0n ? -exact : exact;
      const fraction = (abs % 1_000_000n).toString().padStart(6, "0").replace(/0+$/, "");
      return (exact < 0n ? "−" : "") + (source === "CNY" ? "¥" : "$") + (abs / 1_000_000n).toLocaleString("en-US") + (fraction ? "." + fraction : "");
    };
    if (!fx || !selected || source === selected || (source !== "CNY" && source !== "USD") ||
      !/^[0-9]{7,8}$/.test(fx.rate_ppm)) {
      return original();
    }
    const rate = BigInt(fx.rate_ppm);
    if (rate < 4_000_000n || rate > 10_000_000n) return original();
    const abs = exact < 0n ? -exact : exact;
    const numerator = source === "USD" ? abs * rate : abs * 1_000_000n;
    const denominator = source === "USD" ? 1_000_000n : rate;
    const precision = Math.min(6, Math.max(2, digits ?? (abs > 0n && numerator < denominator * 100_000n ? 6 : 2)));
    const step = (10n ** BigInt(6 - precision)) * denominator;
    const rounded = (numerator + step / 2n) / step;
    const base = 10n ** BigInt(precision);
    const fraction = (rounded % base).toString().padStart(precision, "0");
    const symbol = selected === "CNY" ? "¥" : "$";
    if (abs > 0n && rounded === 0n) return `≈ ${exact < 0n ? "−" : ""}<${symbol}0.000001`;
    const formatted = (rounded / base).toLocaleString("en-US");
    return `≈ ${exact < 0n ? "−" : ""}${symbol}${formatted}.${fraction}`;
  };
}
