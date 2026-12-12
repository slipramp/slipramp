import assert from "node:assert/strict";
import test from "node:test";

import {
  kargoObservationIsLate,
  kargoObservationWarningThresholdMilliseconds,
  stageAutoPromotionPresentation,
} from "./kargo-observation.ts";

test("Kargo observations warn only after the observation warning threshold", () => {
  const now = new Date("2026-11-12T12:01:00Z");

  assert.equal(kargoObservationWarningThresholdMilliseconds, 60_000);
  assert.equal(kargoObservationIsLate("2026-11-12T12:00:01Z", now), false);
  assert.equal(kargoObservationIsLate("2026-11-12T12:00:00Z", now), false);
  assert.equal(kargoObservationIsLate("2026-11-12T11:59:59Z", now), true);
});

test("invalid and future Kargo observations remain neutral", () => {
  const now = new Date("2026-11-12T12:00:00Z");

  assert.equal(kargoObservationIsLate("not-a-timestamp", now), false);
  assert.equal(kargoObservationIsLate("2026-11-12T12:00:01Z", now), false);
});

test("Kargo auto-promotion shows the observed setting independently of Slipramp policy", () => {
  const stage = { observationStale: false, policy: { effectiveMode: "review-required" } };
  assert.deepEqual(stageAutoPromotionPresentation({ ...stage, autoPromotionEnabled: true }), {
    color: "green",
    label: "Enabled",
  });
  assert.deepEqual(stageAutoPromotionPresentation({ ...stage, autoPromotionEnabled: false }), {
    color: "gray",
    label: "Disabled",
  });
});

test("stale Kargo observations qualify the last auto-promotion setting and keep it neutral", () => {
  for (const autoPromotionEnabled of [true, false]) {
    assert.deepEqual(
      stageAutoPromotionPresentation({ autoPromotionEnabled, observationStale: true }),
      {
        color: "gray",
        label: autoPromotionEnabled ? "Enabled (stale)" : "Disabled (stale)",
      },
    );
  }
});
