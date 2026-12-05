import assert from "node:assert/strict";
import test from "node:test";

import { downstreamRunsForArtifacts } from "./downstream-runs.ts";

const producer = { id: "producer", createdAt: "2026-11-23T18:00:00Z" };
const artifacts = [
  { id: "log-id", name: "log", runId: producer.id },
  { id: "plan-id", name: "plan", runId: producer.id },
  { id: "manifest-id", name: "manifest", runId: producer.id },
];

test("a Run consuming its own plan produces no downstream rows", () => {
  assert.deepEqual(downstreamRunsForArtifacts(artifacts, { "plan-id": [producer] }), []);
});

test("downstream rows show each Run once with its consumed artifacts, newest first", () => {
  const first = { id: "first", createdAt: "2026-11-23T19:00:00Z" };
  const second = { id: "second", createdAt: "2026-11-23T20:00:00Z" };
  const runs = { "plan-id": [producer, first], "manifest-id": [second, first] };
  assert.deepEqual(downstreamRunsForArtifacts(artifacts, runs), [
    { run: second, artifactNames: ["manifest"] },
    { run: first, artifactNames: ["plan", "manifest"] },
  ]);
});
