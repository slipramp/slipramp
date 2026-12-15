import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import test from "node:test";

import { cancelSelectedRuns, runCancellationSelection } from "./run-cancellation.ts";

function cancellationForm(...ids) {
  const form = new FormData();
  form.set("intent", "cancel-selected");
  for (const id of ids) form.append("runId", id);
  return form;
}

test("select all only includes visible Runs that can still be canceled", () => {
  const queued = { id: "queue", phase: "queued", cancellation: { state: "not-requested" } };
  const running = { ...queued, id: "active", phase: "running" };
  const finished = { ...queued, id: "done", phase: "finished" };
  const canceling = { ...running, id: "canceling", cancellation: { state: "requested" } };
  const runs = [queued, running, finished, canceling];
  const { eligible } = runCancellationSelection(runs, new Set());
  assert.deepEqual(eligible, new Set(["queue", "active"]));

  const refreshed = [
    { ...queued, id: "new" },
    { ...running, cancellation: { state: "requested" } },
    { ...queued, phase: "assigned" },
  ];
  const { selected } = runCancellationSelection(refreshed, eligible);
  assert.deepEqual(selected, new Set(["queue"]));
  assert.equal(runCancellationSelection([finished], selected).selected.size, 0);
  assert.equal(
    runCancellationSelection([{ ...queued, phase: "finished" }], selected).selected.size,
    0,
  );
});

test("an empty, malformed, or unrelated form cannot start a partial cancellation", async () => {
  const unrelated = cancellationForm(randomUUID());
  unrelated.set("intent", "rerun-latest");
  const requests = [];
  for (const form of [cancellationForm(), cancellationForm(randomUUID(), "bad-id"), unrelated]) {
    const result = await cancelSelectedRuns(form, async (id) => requests.push(id));
    assert.ok(result.error);
  }
  assert.deepEqual(requests, []);
});

test("a cancellation batch reports each failure and requests each selected Run once", async () => {
  const first = randomUUID();
  const finished = randomUUID();
  const offline = randomUUID();
  const last = randomUUID();
  const form = cancellationForm(first, finished, offline, first.toUpperCase(), last);
  const requests = [];
  const result = await cancelSelectedRuns(form, async (id) => {
    requests.push(id);
    if (id === finished) return { error: { detail: "Run already finished." } };
    if (id === offline) throw new Error("Network error");
    return { data: { id } };
  });
  assert.deepEqual(requests, [first, finished, offline, last]);
  assert.deepEqual(result, {
    requested: 2,
    failures: [
      { runId: finished, message: "Run already finished." },
      { runId: offline, message: "The Run could not be canceled." },
    ],
  });
});

test("large Target queues are processed with bounded concurrency", async () => {
  const ids = Array.from({ length: 120 }, () => randomUUID());
  let active = 0;
  let peak = 0;
  const result = await cancelSelectedRuns(cancellationForm(...ids), async (id) => {
    peak = Math.max(peak, ++active);
    await Promise.resolve();
    active--;
    return { data: { id } };
  });
  assert.ok(peak > 1 && peak < ids.length);
  assert.deepEqual(result, { requested: ids.length, failures: [] });
});
