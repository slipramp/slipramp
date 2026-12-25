import assert from "node:assert/strict";
import test from "node:test";
import {
  canonicalHealthParams,
  healthMetric,
  healthRange,
  healthValue,
  metricValue,
  segments,
  thresholdText,
} from "./health.ts";

const health = { metrics: [{ name: "errors" }, { name: "memory" }] };

test("Health URLs restore the range and metric and preserve unrelated selections", () => {
  const current = new URLSearchParams("view=health&tag=a&tag=b&range=7d&metric=memory");
  const restored = canonicalHealthParams(current, health);
  assert.equal(restored.toString(), current.toString());
  assert.equal(healthRange(restored), "7d");
  assert.equal(healthMetric(restored, health), health.metrics[1]);
  restored.set("metric", "errors");
  restored.set("range", "6h");
  assert.equal(canonicalHealthParams(restored, health).toString(), "view=health&tag=a&tag=b");
  assert.equal(healthMetric(current, health), health.metrics[1]);
});

const normalize = (input) => canonicalHealthParams(new URLSearchParams(input), health).toString();

test("Invalid, obsolete and repeated chart selections normalize to a stable URL", () => {
  assert.equal(normalize("metric=obsolete&range=10d&policy=ops"), "policy=ops");
  assert.equal(
    normalize("metric=memory&metric=errors&range=1h&range=24h"),
    "metric=memory&range=1h",
  );
  assert.equal(normalize("range=6h&range=7d&metric=errors&metric=memory"), "");
  assert.equal(healthMetric(new URLSearchParams(), { metrics: [] }), undefined);
});

test("Metric and threshold labels share display units and suppress expired values", () => {
  assert.equal(healthValue(0.01, "ratio"), "1%");
  assert.equal(healthValue(0.12, "seconds"), "120 ms");
  assert.equal(healthValue(2, "seconds"), "2 s");
  assert.equal(healthValue(1048576, "bytes"), "1 MiB");
  assert.equal(thresholdText({ above: 0 }, "number"), "above 0");
  assert.equal(thresholdText({ below: 0.9 }, "ratio"), "below 90%");
  assert.equal(metricValue({ state: "fresh", value: 0, unit: "ratio" }), "0%");
  assert.equal(metricValue({ state: "stale", value: 1, unit: "ratio" }), "Stale");
});

test("Missing chart samples split lines and preserve isolated zeroes", () => {
  assert.deepEqual(segments([null, 0, null, null, 2, 3, null]), [
    [{ index: 1, value: 0 }],
    [
      { index: 4, value: 2 },
      { index: 5, value: 3 },
    ],
  ]);
  assert.deepEqual(segments([null, null]), []);
});
