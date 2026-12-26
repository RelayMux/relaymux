import { cn } from "@/lib/cn";
import { useDisplayCurrency, useReferenceMoney, type Currency } from "@/lib/display-currency-context";
import { toMicroDecimal } from "./retailSpecForm";

function convertWithFallbackRate(
  exact: bigint,
  source: Currency,
  target: Currency,
  ratePPM: number,
  digits?: number,
): string | null {
  if (!Number.isSafeInteger(ratePPM) || ratePPM < 4_000_000 || ratePPM > 10_000_000) {
    return null;
  }
  const rate = BigInt(ratePPM);
  const abs = exact < 0n ? -exact : exact;
  const numerator = source === "USD" ? abs * rate : abs * 1_000_000n;
  const denominator = source === "USD" ? 1_000_000n : rate;
  const step = 1_000_000n * denominator;
  const preferred = Math.min(9, Math.max(2, digits ?? (abs > 0n && numerator < denominator * 100_000n ? 6 : 2)));
  const precision = abs > 0n && numerator * 2n * 10n ** BigInt(preferred) < step ? Math.max(6, preferred) : preferred;
  const base = 10n ** BigInt(precision);
  const rounded = (numerator * base + step / 2n) / step;
  const fraction = (rounded % base).toString().padStart(precision, "0");
  const symbol = target === "CNY" ? "¥" : "$";
  if (abs > 0n && rounded === 0n) {
    return `≈ ${exact < 0n ? "−" : ""}<${symbol}0.000001`;
  }
  const formatted = (rounded / base).toLocaleString("en-US");
  return `≈ ${exact < 0n ? "−" : ""}${symbol}${formatted}.${fraction}`;
}

export function CurrencyConversionHint({
  micro,
  decimal,
  baseCurrency,
  fxRatePPM = 0,
  digits,
  prefix = "",
  suffix = "",
  testId = "currency-conversion-hint",
  className,
}: {
  micro?: number | string;
  decimal?: string;
  baseCurrency: string;
  fxRatePPM?: number;
  digits?: number;
  prefix?: string;
  suffix?: string;
  testId?: string;
  className?: string;
}) {
  const { selected } = useDisplayCurrency();
  const referenceMoney = useReferenceMoney();

  if (
    (selected !== "USD" && selected !== "CNY") ||
    (baseCurrency !== "USD" && baseCurrency !== "CNY") ||
    selected === baseCurrency
  ) {
    return null;
  }

  let exactMicro: bigint | null = null;
  if (micro !== undefined) {
    if (typeof micro === "number" && Number.isSafeInteger(micro)) {
      exactMicro = BigInt(micro);
    } else if (typeof micro === "string" && /^-?[0-9]+$/.test(micro)) {
      exactMicro = BigInt(micro);
    }
  } else if (decimal !== undefined && decimal.trim() !== "") {
    const parsed = toMicroDecimal(decimal);
    if (parsed !== undefined) {
      exactMicro = BigInt(parsed);
    }
  }

  if (exactMicro === null) return null;

  const fromContext = referenceMoney(exactMicro.toString(), baseCurrency, digits);
  const converted = fromContext.startsWith("≈ ")
    ? fromContext
    : convertWithFallbackRate(exactMicro, baseCurrency, selected, fxRatePPM, digits);

  if (!converted) return null;

  return (
    <span
      data-testid={testId}
      className={cn("text-[11px] font-normal text-fg-3 tabular-mono", className)}
    >
      {prefix}
      {converted}
      {suffix}
    </span>
  );
}
