import { formatMicroAmount } from "@/lib/api";
import type { CatalogRow } from "./catalog";
import type { PriceUnit } from "./m6-types";

export function priceSortValue(row: CatalogRow): number {
  if (row.billingMode === "per_call") return row.fixedMicro;
  if (row.billingMode === "items") return row.fixedMicro || row.inputMicroPer1m;
  return row.inputMicroPer1m;
}

function trimDecimals(formatted: string): string {
  const dot = formatted.lastIndexOf(".");
  if (dot === -1) return formatted;
  const head = formatted.slice(0, dot);
  let fraction = formatted.slice(dot + 1);
  while (fraction.length > 2 && fraction.endsWith("0")) {
    fraction = fraction.slice(0, -1);
  }
  return `${head}.${fraction}`;
}

export function formatTokenPrice(
  microPer1m: number,
  currency: string,
  unit: PriceUnit,
): string {
  if (unit === "1m") return formatMicroAmount(microPer1m, currency);
  return trimDecimals(formatMicroAmount(microPer1m / 1000, currency, 6));
}
