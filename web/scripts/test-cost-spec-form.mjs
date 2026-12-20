import assert from "node:assert/strict";
import test from "node:test";
import { buildCostSpecJSON, estimateRouteMargin, parseCostSpecJSON } from "../src/apps/admin/costSpecForm.ts";
import { formatMicroAmount } from "../src/lib/api.ts";

const item = (meter, basis, price_micro) => ({ meter, basis, tiers: [{ price_micro }] });
const spec = (items, extra = {}) => ({ v: 1, currency: "USD", items, ...extra });
const parse = (data, modality) => parseCostSpecJSON(JSON.stringify(data), modality);

test("reopens existing token and cache prices in dollars without losing micro precision", () => {
  const data = spec([
    item("input_tokens", 1_000_000, 5_123),
    item("output_tokens", 1_000_000, 23_750_000),
    item("cache_read_tokens", 1_000_000, 0),
    item("cache_write_tokens", 1_000_000, 321_456),
  ]);
  const form = parse(data, "llm");
  assert.equal(form.isAdvanced, false);
  assert.equal(form.currency, "USD");
  assert.equal(form.prices.input_tokens, "0.005123");
  assert.equal(form.prices.output_tokens, "23.75");
  assert.deepEqual(JSON.parse(buildCostSpecJSON(form)), data);
});

test("serializes embedding and modality-specific billing units", () => {
  for (const [modality, meter, basis] of [
    ["embedding", "input_tokens", 1_000_000], ["embedding", "calls", 1],
    ["rerank", "calls", 1], ["image", "images", 1], ["video", "output_video_ms", 1000],
    ["audio", "audio_ms", 1000], ["audio", "characters", 1000],
  ]) {
    const data = spec([item(meter, basis, 83_005)], { currency: "CNY" });
    const form = parse(data, modality);
    assert.equal(form.isAdvanced, false, meter);
    assert.equal(form.prices[meter], "0.083005", meter);
    assert.deepEqual(JSON.parse(buildCostSpecJSON(form)), data, meter);
  }
  const monthly = { v: 1, currency: "USD", monthly_fee_micro: 4_800_000_001 };
  assert.deepEqual(JSON.parse(buildCostSpecJSON(parse(monthly, "video"))), monthly);
});

test("preserves advanced JSON and protects unsupported meters, bases and pricing options", () => {
  const input = item("input_tokens", 1_000_000, 1);
  for (const data of [
    spec([{ ...input, tiers: [{ through: 10, price_micro: 1 }, { price_micro: 2 }] }]),
    spec([{ ...input, when: { tier: "fast" } }], { specs: [{ tier: "fast" }] }),
    spec([input], { bundle_points: 100, bundle_micro: 500_000 }),
    spec([input], { fixed_rate_ppm: 7_000_000 }),
    spec([{ ...input, step: 1, min: 1, max: 50, incremental: true }]),
    spec([item("reasoning_tokens", 1_000_000, 1)]),
    spec([item("input_tokens", 1024, 1)]),
    spec([input, input]),
  ]) {
    const raw = JSON.stringify(data, null, 2);
    const form = parseCostSpecJSON(raw, "llm");
    assert.equal(form.isAdvanced, true);
    assert.equal(buildCostSpecJSON({ ...form, currency: "CNY" }), raw);
  }
});

test("keeps small prices and estimates live margin with base-currency FX and floor", () => {
  assert.equal(formatMicroAmount(5000, "CNY"), "¥0.0050");
  assert.equal(formatMicroAmount(-5000, "USD"), "-$0.0050");
  assert.equal(formatMicroAmount(100_000, "USD"), "$0.10");
  assert.equal(formatMicroAmount(0, "USD"), "$0.00");
  assert.equal(formatMicroAmount(5000, "CNY", 2), "¥0.01");
  const model = { modality: "image", billing_mode: "per_call", fixed_micro: 10_000_000 };
  for (const [cost, marginBps, status] of [[1_000_000, 3000, "healthy"], [1_400_000, 200, "low_margin"], [1_500_000, -500, "lossy"]]) {
    const raw = JSON.stringify(spec([item("calls", 1, cost)]));
    assert.deepEqual(estimateRouteMargin(model, raw, "CNY", 7_000_000, 500), {
      status, marginBps, retailMicro: 10_000_000, costMicro: cost * 7,
    });
    assert.equal(estimateRouteMargin(model, raw, "CNY", 0, 500).status, "cost_unknown");
  }
});
