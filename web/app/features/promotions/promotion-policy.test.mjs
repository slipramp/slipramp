import assert from "node:assert/strict";
import test from "node:test";

import {
  promotionStagePolicyColor,
  promotionStagePolicyPresentation,
  readStagePolicyUpdate,
  reviewDurations,
  reviewExpiry,
} from "./promotion-policy.ts";

const stage = (promotion, review, effectiveMode, enrichment) => ({
  capabilities: {
    promotion: { status: promotion },
    review: { status: review },
  },
  enrichment,
  policy: { effectiveMode },
});

test("unavailable promotion is presented without actionable policy controls", () => {
  for (const effectiveMode of ["automatic", "review-required"]) {
    const presentation = promotionStagePolicyPresentation(
      stage("unavailable", "unavailable", effectiveMode),
    );

    assert.equal(presentation.editable, false);
    assert.equal(presentation.label, "Not promotable");
    assert.equal(presentation.reviewRequiredDisabled, true);
    assert.notEqual(presentation.label, "Auto");
    assert.notEqual(presentation.label, "Review required");
  }
});

test("policy editing remains available for promotable metadata-free and enriched Stages", () => {
  const metadataFree = promotionStagePolicyPresentation(stage("ready", "unavailable", "automatic"));
  const enriched = promotionStagePolicyPresentation(
    stage("ready", "ready", "review-required", { application: "app", environment: "prod" }),
  );

  assert.equal(metadataFree.editable, true);
  assert.equal(metadataFree.label, "Auto");
  assert.equal(enriched.editable, true);
  assert.equal(enriched.label, "Review required");
});

test("review-required remains disabled while review capability is unavailable", () => {
  assert.equal(
    promotionStagePolicyPresentation(stage("ready", "unavailable", "automatic"))
      .reviewRequiredDisabled,
    true,
  );
  assert.equal(
    promotionStagePolicyPresentation(stage("ready", "ready", "automatic")).reviewRequiredDisabled,
    false,
  );
});

test("automatic policy is neutral while review-required remains attention-colored", () => {
  assert.equal(promotionStagePolicyColor("automatic"), "gray");
  assert.equal(promotionStagePolicyColor("review-required"), "yellow");
});

const now = Date.parse("2026-12-31T23:30:12.345Z");

function reviewForm(duration) {
  const form = new FormData();
  form.set("policyMode", "review-required");
  form.set("reviewDuration", duration);
  form.set("reason", "  Release freeze  ");
  return form;
}

test("review presets count from save time even if the dialog was open for a while", () => {
  const expected = {
    "1 hour": "2027-01-01T00:30:12.345Z",
    "4 hours": "2027-01-01T03:30:12.345Z",
    "24 hours": "2027-01-01T23:30:12.345Z",
    "1 week": "2027-01-07T23:30:12.345Z",
  };
  for (const [label, expiresAt] of Object.entries(expected)) {
    const { value } = reviewDurations.find((option) => option.label === label);
    const form = reviewForm(value);
    form.set("expiresAt", "2030-01-01T00:00:00Z");
    assert.equal(
      Date.parse(reviewExpiry(value, undefined, now - 60_000)),
      Date.parse(expiresAt) - 60_000,
    );
    assert.deepEqual(readStagePolicyUpdate(form, now), {
      mode: "review-required",
      reason: "Release freeze",
      expiresAt,
    });
  }
});

test("editing the reason preserves the exact saved deadline", () => {
  const form = reviewForm("custom");
  const expiresAt = "2027-01-01T03:45:29.123456Z";
  form.set("expiresAt", expiresAt);
  assert.deepEqual(readStagePolicyUpdate(form, now), {
    mode: "review-required",
    reason: "Release freeze",
    expiresAt,
  });
});

test("automatic and indefinite review both clear a previous expiry", () => {
  const form = reviewForm("indefinite");
  form.set("expiresAt", "2027-01-01T01:00:00Z");
  for (const mode of ["review-required", "automatic"]) {
    form.set("policyMode", mode);
    if (mode === "automatic") form.set("reviewDuration", "1w");
    assert.deepEqual(readStagePolicyUpdate(form, now), { mode, reason: "Release freeze" });
  }
});

test("incomplete or expired review durations cannot turn into indefinite review", () => {
  for (const duration of ["", "unknown", "custom"]) {
    assert.ok(readStagePolicyUpdate(reviewForm(duration), now).error);
  }
  const form = reviewForm("custom");
  for (const value of ["invalid", "2025-01-01T00:00:00Z", new Date(now).toISOString()]) {
    form.set("expiresAt", value);
    assert.ok(readStagePolicyUpdate(form, now).error);
  }
});
