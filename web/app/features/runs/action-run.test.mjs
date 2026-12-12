import assert from "node:assert/strict";
import test from "node:test";

import {
  actionRunPath,
  applicablePlan,
  canCancelRun,
  otherTargetActions,
  runCreationURLSelection,
  targetOutputLabel,
  updateRunCreationSearchParams,
} from "./action-run.ts";

test("builds an encoded action Run path", () => {
  assert.equal(
    actionRunPath("target-id", "canary/deploy"),
    "/targets/target-id/actions/canary%2Fdeploy/run",
  );
});

test("lists other target actions by name with their display titles", () => {
  assert.deepEqual(
    otherTargetActions(
      {
        preview: { intent: "preview", command: ["pyinfra", "--dry"], title: "Preview" },
        sync: { intent: "reconcile", command: ["pyinfra"] },
        canary: { intent: "reconcile", command: ["pyinfra", "--limit", "canary"], title: "Canary" },
      },
      "preview",
    ),
    [
      { name: "canary", title: "Canary" },
      { name: "sync", title: undefined },
    ],
  );
});

test("Run creation dialog round-trips through URL state without disturbing page filters", () => {
  const current = new URLSearchParams("q=database&page=2");
  const opened = updateRunCreationSearchParams(current, {
    actionName: "canary/deploy",
    targetId: "target-id",
  });

  assert.equal(opened.get("q"), "database");
  assert.equal(opened.get("page"), "2");
  assert.deepEqual(runCreationURLSelection(opened), {
    actionName: "canary/deploy",
    targetId: "target-id",
  });

  const closed = updateRunCreationSearchParams(opened);
  assert.equal(closed.toString(), "q=database&page=2");
});

test("Apply uses a retained, sealed artifact and its frozen consumer from a successful Run", () => {
  const artifact = {
    id: "binary-plan-id",
    name: "production-preview",
    state: "sealed",
    retentionState: "retained",
  };
  const consumer = { action: "apply", input: "plan" };
  const run = { outcome: "succeeded", artifactConsumers: { "production-preview": [consumer] } };
  const expired = { ...artifact, retentionState: "expired" };
  assert.deepEqual(applicablePlan(run, [expired, artifact]), { artifact, consumer });
  for (const unusable of [
    expired,
    { ...artifact, state: "open" },
    { ...artifact, name: "undeclared" },
  ]) {
    assert.equal(applicablePlan(run, [unusable]), undefined);
  }
  assert.equal(applicablePlan({ ...run, outcome: "failed" }, [artifact]), undefined);
});

test("Cancel is available only before completion or a cancellation request", () => {
  const run = { phase: "queued", cancellation: { state: "not-requested" } };
  assert.equal(canCancelRun(run), true);
  assert.equal(canCancelRun({ ...run, phase: "finished" }), false);
  assert.equal(canCancelRun({ ...run, cancellation: { state: "requested" } }), false);
});

test("output labels distinguish structured keys and published files", () => {
  assert.equal(targetOutputLabel({ target: "network", key: "subnet_ids" }), "network/subnet_ids");
  assert.equal(
    targetOutputLabel({ target: "network", action: "plan", name: "result" }),
    "network/plan/result",
  );
});
