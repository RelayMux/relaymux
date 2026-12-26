import assert from "node:assert/strict";
import test from "node:test";
import { currencySymbol, formatMicroAmount } from "../src/lib/api.ts";
import { formatCatalogRate } from "../src/lib/catalog-pricing.ts";

const usdToCnyFX = {
  rate_ppm: "7200000",
  source: "fixture",
  quoted_at: "2026-12-26T00:00:00Z",
  stale: false,
};

test("currencySymbol maps USD and CNY", () => {
  assert.equal(currencySymbol("USD"), "$");
  assert.equal(currencySymbol("CNY"), "¥");
  assert.equal(currencySymbol(""), "");
  assert.equal(currencySymbol("EUR"), "");
});

test("formatMicroAmount formats USD default amounts accurately", () => {
  assert.equal(formatMicroAmount(0, "USD"), "$0.00");
  assert.equal(formatMicroAmount(2_000_000, "USD"), "$2.00");
  assert.equal(formatMicroAmount(10_500_000, "USD"), "$10.50");
  assert.equal(formatMicroAmount(-1_250_000, "USD"), "-$1.25");
  assert.equal(formatMicroAmount(25_000, "USD"), "$0.0250");
  assert.equal(formatMicroAmount(20, "USD"), "$0.000020");
  assert.equal(formatMicroAmount("1234567890", "USD"), "$1,234.56789");
  assert.equal(formatMicroAmount("invalid", "USD"), "—");
});

test("formatCatalogRate renders exact USD prices by default without approximation prefix", () => {
  assert.equal(formatCatalogRate(2_000_000, "USD", "USD", usdToCnyFX, 1_000_000n, 1_000_000n, 2), "$2.00");
  assert.equal(formatCatalogRate(10_000_000, "USD", "USD", usdToCnyFX, 1_000_000n, 1_000_000n, 2), "$10.00");
  assert.equal(formatCatalogRate(2_000_000, "USD", "USD", usdToCnyFX, 1_000n, 1_000_000n, 5), "$0.00200");
});

test("formatCatalogRate converts USD to CNY using live FX rate_ppm", () => {
  assert.equal(formatCatalogRate(2_000_000, "USD", "CNY", usdToCnyFX, 1_000_000n, 1_000_000n, 2), "≈ ¥14.40");
  assert.equal(formatCatalogRate(10_000_000, "USD", "CNY", usdToCnyFX, 1_000_000n, 1_000_000n, 2), "≈ ¥72.00");
  assert.equal(formatCatalogRate(2_000_000, "USD", "CNY", usdToCnyFX, 1_000n, 1_000_000n, 5), "≈ ¥0.01440");
  assert.equal(formatCatalogRate(500, "USD", "CNY", usdToCnyFX, 1_000_000n, 1_000_000n, 2), "≈ ¥0.0036");
});

test("formatCatalogRate converts CNY to USD and falls back safely on missing or out-of-range FX", () => {
  assert.equal(formatCatalogRate(7_200_000, "CNY", "USD", usdToCnyFX, 1_000_000n, 1_000_000n, 2), "≈ $1.00");
  assert.equal(formatCatalogRate(2_000_000, "USD", "CNY", undefined, 1_000_000n, 1_000_000n, 2), "$2.00");
  assert.equal(
    formatCatalogRate(2_000_000, "USD", "CNY", { ...usdToCnyFX, rate_ppm: "1000000" }, 1_000_000n, 1_000_000n, 2),
    "$2.00",
  );
  assert.equal(
    formatCatalogRate(2_000_000, "USD", "CNY", { ...usdToCnyFX, rate_ppm: "15000000" }, 1_000_000n, 1_000_000n, 2),
    "$2.00",
  );
  assert.equal(formatCatalogRate(-2_000_000, "USD", "CNY", usdToCnyFX, 1_000_000n, 1_000_000n, 2), "≈ -¥14.40");
});
