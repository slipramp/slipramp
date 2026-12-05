import assert from "node:assert/strict";
import test from "node:test";

import {
  clearTargetFiltersPath,
  readTargetSyncStatusFilter,
  targetFilterPath,
} from "./target-filter.ts";

function readSyncStatus(search) {
  return readTargetSyncStatusFilter(new URL(`/targets${search}`, "http://localhost"));
}

test("the target list accepts each sync status filter and omits the default", () => {
  assert.deepEqual(readSyncStatus("?page=2"), { syncStatus: undefined });
  for (const syncStatus of ["matched", "different", "unknown", "different-or-unknown"]) {
    assert.deepEqual(readSyncStatus(`?syncStatus=${syncStatus}&page=2`), { syncStatus });
  }
  assert.equal(readSyncStatus("?syncStatus=").redirectTo, "/targets");
  assert.equal(
    readSyncStatus("?syncStatus=archived&page=2&runtime=terraform&extra=1&extra=2").redirectTo,
    "/targets?runtime=terraform&extra=1&extra=2",
  );
  assert.equal(
    readSyncStatus("?syncStatus=different&syncStatus=unknown&page=2").redirectTo,
    "/targets?syncStatus=different",
  );
});

test("target filter links reset pagination and keep unrelated URL state", () => {
  const current = new URLSearchParams(
    "q=network&syncStatus=different-or-unknown&runtime=old&page=2&extra=1&extra=2",
  );
  assert.equal(
    targetFilterPath("runtime", "terraform", current),
    "/targets?q=network&syncStatus=different-or-unknown&runtime=terraform&extra=1&extra=2",
  );
  assert.equal(clearTargetFiltersPath(current), "/targets?extra=1&extra=2");
  assert.equal(clearTargetFiltersPath(new URLSearchParams("syncStatus=unknown")), "/targets");
});

test("target filter links open the selected sync status", () => {
  for (const status of ["different", "unknown"]) {
    const url = new URL(targetFilterPath("syncStatus", status), "http://localhost");
    assert.equal(url.pathname, "/targets");
    assert.deepEqual(readTargetSyncStatusFilter(url), { syncStatus: status });
  }
});
