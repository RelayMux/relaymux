import assert from "node:assert/strict";
import test from "node:test";
import { formatOutputTps, requestOutputTps } from "../src/lib/usage-trend.ts";

test("requestOutputTps counts reasoning_tokens for pure thinking and long thinking rows", () => {
  const pureThinking = requestOutputTps({
    is_stream: true,
    status_code: 200,
    error_code: "",
    ttft_ms: 1000,
    duration_ms: 321_000,
    output_tokens: 0,
    reasoning_tokens: 32_000,
  });
  assert.equal(pureThinking, 100);
  assert.equal(formatOutputTps(pureThinking), "100 Tok/s");

  const longThinkingShortText = requestOutputTps({
    is_stream: true,
    status_code: 200,
    error_code: "",
    ttft_ms: 1000,
    duration_ms: 490_090,
    output_tokens: 233,
    reasoning_tokens: 48_676,
  });
  assert.ok(longThinkingShortText !== null);
  assert.ok(Math.abs(longThinkingShortText - 100) < 1e-9);
});

test("requestOutputTps preserves legacy rows and rejects ineligible or invalid inputs", () => {
  assert.equal(
    requestOutputTps({
      is_stream: true,
      status_code: 200,
      error_code: "",
      ttft_ms: 500,
      duration_ms: 2500,
      output_tokens: 100,
    }),
    50,
  );
  assert.equal(
    requestOutputTps({
      is_stream: true,
      status_code: 200,
      error_code: "",
      ttft_ms: 500,
      duration_ms: 2500,
      output_tokens: 0,
      reasoning_tokens: 0,
    }),
    null,
  );
  assert.equal(
    requestOutputTps({
      is_stream: true,
      status_code: 200,
      error_code: "",
      ttft_ms: 500,
      duration_ms: 2500,
      output_tokens: 10,
      reasoning_tokens: -1,
    }),
    null,
  );
  assert.equal(
    requestOutputTps({
      is_stream: true,
      status_code: 502,
      error_code: "upstream_stream_error",
      ttft_ms: 500,
      duration_ms: 2500,
      output_tokens: 10,
      reasoning_tokens: 500,
    }),
    null,
  );
});
