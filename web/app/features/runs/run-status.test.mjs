import assert from "node:assert/strict";
import test from "node:test";

import {
  lifecycleStageLabel,
  preparationNotice,
  readRunActivityFilter,
  runStatusColor,
  runStatusLabel,
} from "./run-status.ts";

test("preparation warnings follow refreshed Run data and distinguish past observations", () => {
  const preparing = { phase: "preparing", observationState: "current" };
  const diagnostic = {
    container: "action",
    reason: "CreateContainerConfigError",
    message: 'Secret "aws-iam" in namespace "slipramp-dev-runs" was not found.',
    observedAt: "2026-10-27T12:00:00Z",
  };
  assert.equal(preparationNotice(preparing), undefined);
  const blocked = { ...preparing, preparationDiagnostic: diagnostic };
  assert.deepEqual(preparationNotice(blocked), { ...diagnostic, title: "Preparation blocked" });
  assert.equal(
    preparationNotice({ ...blocked, observationState: "unknown" }).title,
    "Last preparation issue",
  );
  assert.equal(preparationNotice({ ...blocked, preparationDiagnostic: undefined }), undefined);
  assert.equal(preparationNotice({ ...blocked, phase: "running" }), undefined);
  for (const outcome of ["failed", "timed-out"]) {
    assert.deepEqual(preparationNotice({ ...blocked, phase: "finished", outcome }), {
      ...diagnostic,
      title: "Last preparation issue",
    });
  }
  assert.equal(
    preparationNotice({ ...blocked, phase: "finished", outcome: "succeeded" }),
    undefined,
  );
});

function readActivity(search) {
  return readRunActivityFilter(new URL("/runs" + search, "http://localhost"));
}

test("run history accepts each Inbox activity and normalizes invalid or repeated filters", () => {
  assert.deepEqual(readActivity("?page=2"), { activity: undefined });
  for (const activity of ["queued", "starting", "running", "canceling"]) {
    assert.deepEqual(readActivity(`?activity=${activity}&page=2`), { activity });
  }
  assert.equal(
    readActivity("?activity=finished&page=2&cluster=lab").redirectTo,
    "/runs?cluster=lab",
  );
  assert.equal(readActivity("?activity=").redirectTo, "/runs");
  assert.equal(
    readActivity("?activity=starting&activity=queued&page=2&source=git").redirectTo,
    "/runs?activity=starting&source=git",
  );
});

test("pending review takes precedence over the queued execution status", () => {
  const pending = { phase: "queued", review: { state: "pending" } };
  const approved = { phase: "queued", review: { state: "approved" } };

  assert.equal(runStatusLabel(pending), "Awaiting review");
  assert.equal(runStatusColor(pending), "yellow");
  assert.equal(runStatusLabel(approved), "queued");
  assert.equal(runStatusColor(approved), "gray");
});

test("the queued lifecycle step shows Awaiting Approval only while approval blocks the Run", () => {
  const pending = { phase: "queued", review: { state: "pending" } };
  assert.equal(lifecycleStageLabel("queued", pending), "Awaiting Approval");
  const awaitingReview = { ...pending, schedulingState: "awaiting-review" };
  assert.equal(lifecycleStageLabel("queued", awaitingReview), "Awaiting Approval");
  assert.equal(lifecycleStageLabel("assigned", awaitingReview), "Assigned");
  assert.equal(
    lifecycleStageLabel("queued", { ...pending, schedulingState: "target-busy" }),
    "Queued",
  );
  assert.equal(
    lifecycleStageLabel("queued", { ...pending, review: { state: "approved" } }),
    "Queued",
  );
  assert.equal(lifecycleStageLabel("queued", { ...pending, phase: "finished" }), "Queued");
});

test("queued status presents the derived scheduling reason", () => {
  const review = { state: "not-required" };

  assert.equal(
    runStatusLabel({ phase: "queued", review, schedulingState: "awaiting-gates" }),
    "Waiting for gates",
  );
  assert.equal(
    runStatusLabel({ phase: "queued", review, schedulingState: "target-busy" }),
    "Target busy",
  );
  assert.equal(
    runStatusLabel({ phase: "queued", review, schedulingState: "cluster-unreachable" }),
    "Cluster unreachable",
  );
  assert.equal(
    runStatusLabel({ phase: "queued", review, schedulingState: "cluster-capacity" }),
    "Cluster at capacity",
  );
  assert.equal(
    runStatusLabel({ phase: "queued", review, schedulingState: "eligible" }),
    "Eligible",
  );
});

test("the queued badge names the first unsatisfied Gate in release order", () => {
  const lock = {
    title: "Global lock",
    type: "lock",
    key: "lock/global",
    version: "4",
    state: "blocking",
  };
  const window = {
    title: "Target window",
    type: "window",
    key: "window/target",
    version: "2",
    state: "unavailable",
  };
  const run = {
    phase: "queued",
    review: { state: "approved" },
    schedulingState: "awaiting-gates",
    gates: { requirements: [lock, window, { name: "network-idle", state: "unevaluated" }] },
  };
  lock.overrides = [{ key: lock.key, version: "3" }];
  assert.equal(runStatusLabel(run), "Global lock active");
  lock.overrides.push({ key: lock.key, version: "4" });
  assert.equal(runStatusLabel(run), "Target window unavailable");
  window.state = "passing";
  assert.equal(runStatusLabel(run), "Waiting for network-idle");
  run.schedulingState = "awaiting-review";
  assert.equal(runStatusLabel(run), "Awaiting review");
});
