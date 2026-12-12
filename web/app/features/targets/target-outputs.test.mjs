import assert from "node:assert/strict";
import test from "node:test";

import { displayTargetOutputs } from "./target-outputs.server.ts";

test("preserves JSON number tokens and null while omitting sensitive values from loader data", () => {
  const result = displayTargetOutputs(`{"items":[
    {"key":"ids","sensitive":false,"value":[12345678901234567890123,0.10000000000000001]},
    {"key":"optional","sensitive":false,"value":null},
    {"key":"token","sensitive":true,"value":"not-for-display"}
  ]}`);
  assert.deepEqual(result.items, [
    { key: "ids", json: "[\n  12345678901234567890123,\n  0.10000000000000001\n]" },
    { key: "optional", json: "null" },
    { key: "token", json: null },
  ]);
});
