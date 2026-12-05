import assert from "node:assert/strict";
import test from "node:test";

import {
  defaultRunOutput,
  runDetailSearchParamNames,
  runLogOutputs,
  selectedRunDetailValue,
  updateRunDetailSearchParams,
} from "./run-detail-url-state.ts";

test("automatic output follows the Run phase and selects the first readable report at completion", () => {
  const restricted = { artifactId: "private", state: "restricted" };
  const reports = [
    restricted,
    { artifactId: "plan", state: "available" },
    { artifactId: "steps", state: "available" },
  ];
  for (const phase of ["queued", "assigned", "preparing"]) {
    assert.equal(defaultRunOutput(phase, reports), "details");
  }
  assert.equal(defaultRunOutput("running", reports), "log");
  assert.equal(defaultRunOutput("finished", []), "log");
  assert.equal(defaultRunOutput("finished", [restricted]), "log");
  assert.equal(defaultRunOutput("finished", reports), "report:plan");
});

test("the retained plan stays visible during review and selectable once apply has a log", () => {
  const plan = { name: "plan-log", id: "preview", kind: "log", retentionState: "retained" };
  const apply = { name: "apply-log", id: "apply", kind: "log", retentionState: "retained" };
  const review = runLogOutputs("apply", [plan]);
  assert.equal(defaultRunOutput("queued", [], review.hasPreviousLog), "log");
  assert.equal(review.latest.artifact, plan);

  const running = runLogOutputs("apply", [apply, plan]);
  assert.equal(running.latest.artifact, apply);
  const pinned = selectedRunDetailValue(
    new URLSearchParams("output=plan-log"),
    runDetailSearchParamNames.output,
    running.tabs.map((log) => log.value),
    running.latest.value,
  );
  assert.equal(running.tabs.find((log) => log.value === pinned).artifact, plan);
});

test("selects valid output and lifecycle values with a safe fallback", () => {
  const search = new URLSearchParams("output=report:artifact-a&stage=running");

  assert.equal(
    selectedRunDetailValue(
      search,
      runDetailSearchParamNames.output,
      ["report:artifact-a", "log", "details"],
      "log",
    ),
    "report:artifact-a",
  );
  assert.equal(
    selectedRunDetailValue(
      search,
      runDetailSearchParamNames.stage,
      ["queued", "assigned", "preparing", "running", "finished"],
      "finished",
    ),
    "running",
  );
  assert.equal(
    selectedRunDetailValue(
      new URLSearchParams("output=report:missing"),
      runDetailSearchParamNames.output,
      ["log", "details"],
      "details",
    ),
    "details",
  );
});

test("an unselected output follows a newly available automatic report", () => {
  const unselected = new URLSearchParams();
  const explicitLog = new URLSearchParams("output=log");
  const values = ["report:artifact-a", "log", "details"];

  assert.equal(
    selectedRunDetailValue(unselected, runDetailSearchParamNames.output, values, "log"),
    "log",
  );
  assert.equal(
    selectedRunDetailValue(
      unselected,
      runDetailSearchParamNames.output,
      values,
      "report:artifact-a",
    ),
    "report:artifact-a",
  );
  assert.equal(
    selectedRunDetailValue(
      explicitLog,
      runDetailSearchParamNames.output,
      values,
      "report:artifact-a",
    ),
    "log",
  );
});

test("output and lifecycle transitions preserve unrelated and report state", () => {
  const current = new URLSearchParams(
    "output=report:artifact-a&stage=running&report=artifact-a&reportHost=web-1&source=manual",
  );
  const next = updateRunDetailSearchParams(current, {
    [runDetailSearchParamNames.logQuery]: "server.package",
    [runDetailSearchParamNames.output]: "log",
    [runDetailSearchParamNames.stage]: "finished",
  });

  assert.equal(next.get("output"), "log");
  assert.equal(next.get("stage"), "finished");
  assert.equal(next.get("logQuery"), "server.package");
  assert.equal(next.get("report"), "artifact-a");
  assert.equal(next.get("reportHost"), "web-1");
  assert.equal(next.get("source"), "manual");
});
