import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import {
  clampTooltipPosition,
  formatSparklinePercent,
  normalizeSparklineBuckets,
  sparklineBarHeight,
  sparklineBucketTone,
  sparklineWindowKey,
} from "../src/components/charts/sparkline-utils.ts";
import { sparklineEn } from "../src/i18n/en-sparkline.ts";
import { sparklineZh } from "../src/i18n/zh-sparkline.ts";

const __dirname = path.dirname(fileURLToPath(import.meta.url));

test("normalizeSparklineBuckets clamps finite BPS to [0, 10000] and keeps missing values null", () => {
  const input = [12000, 10000, -50, null, undefined, Number.NaN, Number.POSITIVE_INFINITY, 5000];
  assert.deepEqual(normalizeSparklineBuckets(input), [
    10000,
    10000,
    0,
    null,
    null,
    null,
    null,
    5000,
  ]);
});

test("normalizeSparklineBuckets downsamples arrays longer than 24 buckets while preserving empty buckets", () => {
  const input = Array.from({ length: 48 }, (_, index) => {
    if (index < 2) return null;
    if (index < 4) return 15000;
    return 5000;
  });
  const result = normalizeSparklineBuckets(input, 24);
  assert.equal(result.length, 24);
  assert.equal(result[0], null);
  assert.equal(result[1], 10000);
  assert.equal(result[23], 5000);
});

test("sparklineBucketTone maps BPS thresholds independently per bucket", () => {
  assert.equal(sparklineBucketTone(10000), "healthy");
  assert.equal(sparklineBucketTone(9900), "healthy");
  assert.equal(sparklineBucketTone(9899), "warning");
  assert.equal(sparklineBucketTone(9500), "warning");
  assert.equal(sparklineBucketTone(9499), "danger");
  assert.equal(sparklineBucketTone(0), "danger");
  assert.equal(sparklineBucketTone(null), "empty");
  assert.equal(sparklineBucketTone(undefined), "empty");
  assert.equal(sparklineBucketTone(Number.NaN), "empty");
});

test("sparklineBarHeight uses fixed 0..10000 scale with visible 2px minimum for 0% and null", () => {
  const plotHeight = 20;
  assert.equal(sparklineBarHeight(10000, plotHeight), 20);
  assert.equal(sparklineBarHeight(15000, plotHeight), 20);
  assert.equal(sparklineBarHeight(5000, plotHeight), 10);
  assert.equal(sparklineBarHeight(2500, plotHeight), 5);
  assert.equal(sparklineBarHeight(0, plotHeight), 2);
  assert.equal(sparklineBarHeight(null, plotHeight), 2);
  assert.equal(sparklineBarHeight(10000, 0), 0);
  assert.equal(sparklineBarHeight(0, 1), 1);
  assert.equal(sparklineBarHeight(null, 1), 1);
});

test("formatSparklinePercent formats percentages and never exposes raw 10000 BPS", () => {
  assert.equal(formatSparklinePercent(10000), "100.0%");
  assert.equal(formatSparklinePercent(9900), "99.0%");
  assert.equal(formatSparklinePercent(9500), "95.0%");
  assert.equal(formatSparklinePercent(0), "0.0%");
  assert.equal(formatSparklinePercent(12500), "100.0%");
  assert.equal(formatSparklinePercent(-100), "0.0%");
  assert.equal(formatSparklinePercent(null), "—");
  assert.ok(!formatSparklinePercent(10000).includes("10000"));
});

test("sparklineWindowKey maps rightmost bucket to lastHour and earlier buckets to hoursAgo", () => {
  assert.deepEqual(sparklineWindowKey(23, 24), { key: "sparkline.lastHour" });
  assert.deepEqual(sparklineWindowKey(22, 24), { key: "sparkline.hoursAgo", count: 2 });
  assert.deepEqual(sparklineWindowKey(0, 24), { key: "sparkline.hoursAgo", count: 24 });
  assert.deepEqual(sparklineWindowKey(0, 1), { key: "sparkline.lastHour" });

  const formatEn = (idx, total) => {
    const desc = sparklineWindowKey(idx, total);
    return desc.key === "sparkline.lastHour"
      ? sparklineEn["sparkline.lastHour"]
      : sparklineEn["sparkline.hoursAgo"].replace("{n}", String(desc.count));
  };
  const formatZh = (idx, total) => {
    const desc = sparklineWindowKey(idx, total);
    return desc.key === "sparkline.lastHour"
      ? sparklineZh["sparkline.lastHour"]
      : sparklineZh["sparkline.hoursAgo"].replace("{n}", String(desc.count));
  };
  assert.equal(formatEn(23, 24), "Last 1h");
  assert.equal(formatEn(0, 24), "24h ago");
  assert.equal(formatZh(23, 24), "最近 1 小时");
  assert.equal(formatZh(0, 24), "24 小时前");
  assert.equal(sparklineEn["sparkline.noSamples"], "No samples");
  assert.equal(sparklineZh["sparkline.noSamples"], "无样本");
});

test("clampTooltipPosition keeps tooltip within 390px mobile viewport bounds", () => {
  const rightEdge = clampTooltipPosition({
    anchorLeft: 382,
    anchorTop: 40,
    anchorWidth: 6,
    anchorHeight: 18,
    tooltipWidth: 140,
    tooltipHeight: 26,
    viewportWidth: 390,
    viewportHeight: 844,
  });
  assert.ok(rightEdge.left + 140 <= 382);
  assert.ok(rightEdge.top >= 8);

  const leftTopEdge = clampTooltipPosition({
    anchorLeft: 0,
    anchorTop: 4,
    anchorWidth: 6,
    anchorHeight: 18,
    tooltipWidth: 140,
    tooltipHeight: 26,
    viewportWidth: 390,
    viewportHeight: 844,
  });
  assert.equal(leftTopEdge.left, 8);
  assert.equal(leftTopEdge.top, 30);
});

test("MiniSparkline source uses pure SVG with zero VChart/Canvas imports", () => {
  const src = fs.readFileSync(
    path.resolve(__dirname, "../src/components/charts/MiniSparkline.tsx"),
    "utf8",
  );
  assert.ok(src.includes("<svg"));
  assert.ok(src.includes("createPortal"));
  assert.ok(src.includes('role="tooltip"'));
  assert.ok(src.includes("z-10"));
  assert.ok(!src.includes("@visactor/vchart"));
  assert.ok(!src.includes("VChartPlot"));
  assert.ok(!src.includes("<canvas"));
});
