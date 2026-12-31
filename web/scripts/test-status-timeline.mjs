import assert from "node:assert/strict";
import test from "node:test";
import {
  EMPTY_BUCKET_SELECTION,
  clearBuckets,
  computePopoverPosition,
  createStatusFormatters,
  formatBucketRange,
  formatEventDuration,
  formatLocalTimeZoneLabel,
  formatUtcOffsetLabel,
  getActiveBucket,
  hoverBucket,
  leaveBucket,
  navigateBucket,
  shouldShowComponentStateLabel,
  togglePinBucket,
} from "../src/apps/docs/status-timeline-utils.ts";

test("computePopoverPosition places popover above anchor when desktop viewport has room", () => {
  const pos = computePopoverPosition(
    { top: 320, bottom: 340, left: 600, right: 616, width: 16, height: 20 },
    { width: 288, height: 128 },
    { width: 1280, height: 720 },
  );
  assert.equal(pos.placement, "above");
  assert.equal(pos.width, 288);
  assert.equal(pos.top, 184);
  assert.equal(pos.left, 464);
});

test("computePopoverPosition flips below when anchor is near top of viewport", () => {
  const pos = computePopoverPosition(
    { top: 60, bottom: 80, left: 200, right: 216, width: 16, height: 20 },
    { width: 288, height: 128 },
    { width: 1280, height: 720 },
  );
  assert.equal(pos.placement, "below");
  assert.equal(pos.top, 88);
});

test("computePopoverPosition clamps horizontally on 390px mobile viewport without overflow", () => {
  const leftEdge = computePopoverPosition(
    { top: 280, bottom: 300, left: 4, right: 12, width: 8, height: 20 },
    { width: 288, height: 128 },
    { width: 390, height: 844 },
  );
  assert.equal(leftEdge.left, 12);
  assert.ok(leftEdge.left + leftEdge.width <= 390 - 12);

  const rightEdge = computePopoverPosition(
    { top: 280, bottom: 300, left: 374, right: 386, width: 12, height: 20 },
    { width: 288, height: 128 },
    { width: 390, height: 844 },
  );
  assert.equal(rightEdge.left, 390 - 12 - rightEdge.width);
  assert.ok(rightEdge.left >= 12);

  const oversized = computePopoverPosition(
    { top: 280, bottom: 300, left: 190, right: 200, width: 10, height: 20 },
    { width: 520, height: 128 },
    { width: 390, height: 844 },
  );
  assert.equal(oversized.width, 366);
  assert.equal(oversized.left, 12);
});

test("bucket selection state enforces global pin mutual exclusion and clean leave", () => {
  const a = { componentId: "gateway", startsAt: 1000, index: 10 };
  const b = { componentId: "model:alpha", startsAt: 110800, index: 55 };

  let state = EMPTY_BUCKET_SELECTION;
  assert.equal(getActiveBucket(state), null);

  state = hoverBucket(state, a);
  assert.deepEqual(getActiveBucket(state), a);
  assert.equal(state.pinned, null);

  // Leaving a different bucket is a no-op; leaving hovered bucket clears it cleanly.
  assert.deepEqual(leaveBucket(state, b), state);
  state = leaveBucket(state, a);
  assert.equal(getActiveBucket(state), null);

  // Pinning A and then pinning B replaces A so at most 1 bucket is pinned globally.
  state = togglePinBucket(state, a);
  assert.deepEqual(state.pinned, a);
  assert.equal(state.hovered, null);

  state = hoverBucket(state, b);
  assert.deepEqual(getActiveBucket(state), b);
  assert.deepEqual(state.pinned, a);

  // Leaving B returns to pinned A.
  state = leaveBucket(state, b);
  assert.deepEqual(getActiveBucket(state), a);

  // Clicking B switches pin from A to B.
  state = togglePinBucket(state, b);
  assert.deepEqual(state.pinned, b);
  assert.equal(state.hovered, null);

  // Keyboard navigation moves the active pin when pinned.
  state = navigateBucket(state, a);
  assert.deepEqual(state.pinned, a);
  assert.equal(state.hovered, null);

  // Re-clicking pinned A closes cleanly.
  state = togglePinBucket(state, a);
  assert.deepEqual(state, EMPTY_BUCKET_SELECTION);

  // clearBuckets resets both hover and pin.
  state = hoverBucket(togglePinBucket(state, a), b);
  assert.deepEqual(clearBuckets(), EMPTY_BUCKET_SELECTION);
});

test("local timezone formatting helpers use provided timezone instead of hardcoded UTC", () => {
  const sampleDate = new Date("2026-12-26T00:00:00Z");
  assert.equal(formatUtcOffsetLabel(sampleDate, "UTC"), "UTC");
  assert.equal(formatLocalTimeZoneLabel(sampleDate, "UTC"), "UTC");
  assert.equal(formatUtcOffsetLabel(sampleDate, "Asia/Shanghai"), "UTC+8");
  assert.equal(formatLocalTimeZoneLabel(sampleDate, "Asia/Shanghai"), "Asia/Shanghai (UTC+8)");

  const shanghaiFmt = createStatusFormatters("en-US", "Asia/Shanghai");
  const sameDayRange = formatBucketRange(Date.parse("2026-12-26T00:00:00Z") / 1000, shanghaiFmt);
  assert.match(sameDayRange, /08:00/);
  assert.match(sameDayRange, /11:00/);
  assert.doesNotMatch(sameDayRange, /UTC/);

  // Cross-midnight range in Asia/Shanghai (23:00 Dec 26 -> 02:00 Dec 27).
  const crossDayRange = formatBucketRange(Date.parse("2026-12-26T15:00:00Z") / 1000, shanghaiFmt);
  assert.match(crossDayRange, /Dec 26/);
  assert.match(crossDayRange, /Dec 27/);
});

test("formatEventDuration matches compact status incident duration format", () => {
  assert.equal(formatEventDuration(1000, 1240, 2000), "4 min");
  assert.equal(formatEventDuration(0, 7500, 9000), "2 h 5 min");
  assert.equal(formatEventDuration(1000, undefined, 1600), "10 min");
  assert.equal(formatEventDuration(2000, 1000, 3000), "0 min");
});

test("shouldShowComponentStateLabel hides idle unknown labels on healthy inference rows", () => {
  assert.equal(shouldShowComponentStateLabel({ group: "modality", state: "unknown" }, false), false);
  assert.equal(shouldShowComponentStateLabel({ group: "video", state: "unknown" }, false), false);
  assert.equal(shouldShowComponentStateLabel({ group: "modality", state: "operational" }, false), true);
  assert.equal(shouldShowComponentStateLabel({ group: "video", state: "degraded" }, false), true);
  assert.equal(shouldShowComponentStateLabel({ group: "video", state: "outage" }, false), true);
  assert.equal(shouldShowComponentStateLabel({ group: "video", state: "maintenance" }, false), true);
  assert.equal(shouldShowComponentStateLabel({ group: "platform", state: "unknown" }, false), true);
  assert.equal(shouldShowComponentStateLabel({ group: "modality", state: "unknown" }, true), true);
});
