import assert from "node:assert/strict";
import test from "node:test";

import { historyPage, selectedRunCommit, selectRunCommit } from "./target-run-history.ts";

test("the newest group opens by default and an invalid selection clears its Run page", () => {
  const search = new URLSearchParams("commit=missing&runsPage=3&page=2&keep=yes");
  assert.equal(selectedRunCommit(search, ["b", "a"]), "b");
  assert.equal(search.toString(), "page=2&keep=yes");
  assert.equal(selectedRunCommit(search, []), undefined);
});

test("selecting and collapsing groups preserves outer pagination and resets inner pagination", () => {
  const original = new URLSearchParams("page=2&commit=a&runsPage=4&keep=yes");
  const next = new URLSearchParams(selectRunCommit(original, "b"));
  assert.equal(selectedRunCommit(next, ["a", "b"]), "b");
  assert.equal(next.toString(), "page=2&commit=b&keep=yes");
  const collapsed = new URLSearchParams(selectRunCommit(next, undefined));
  assert.equal(selectedRunCommit(collapsed, ["a", "b"]), undefined);
  assert.equal(collapsed.toString(), "page=2&commit=none&keep=yes");
  assert.equal(original.get("runsPage"), "4");
});

test("history pagination normalizes invalid and out-of-range pages independently", () => {
  const search = new URLSearchParams("page=00&runsPage=99&keep=yes");
  assert.equal(historyPage(search, "page"), 1);
  assert.equal(historyPage(search, "runsPage", 26), 2);
  assert.equal(search.toString(), "runsPage=2&keep=yes");
  assert.equal(historyPage(search, "runsPage", 5), 1);
  assert.equal(search.toString(), "keep=yes");
});
