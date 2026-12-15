import assert from "node:assert/strict";
import test from "node:test";

import {
  clearRunCommitState,
  historyPage,
  loadCommitRuns,
  runCommitGroups,
  toggleRunCommit,
} from "./target-run-history.ts";

function group(sha, runCount = 1) {
  return { commit: { sha }, runCount, repositoryId: "repo" };
}

test("all commits start expanded, including new arrivals after a refresh", () => {
  const search = new URLSearchParams("keep=yes");
  const commits = [group("a"), group("b")];
  assert.ok(runCommitGroups(search, commits).every((item) => item.expanded));
  assert.equal(search.toString(), "keep=yes");
  const collapsed = new URLSearchParams(toggleRunCommit(search, "b"));
  const refreshed = runCommitGroups(collapsed, [group("new"), ...commits]);
  assert.deepEqual(
    refreshed.map((item) => item.expanded),
    [true, true, false],
  );
  assert.equal(search.toString(), "keep=yes");
});

test("collapsing and reopening commits preserves other groups' pagination", () => {
  const search = new URLSearchParams("page=2&runsPage.a=2&runsPage.b=3&keep=yes");
  const a = new URLSearchParams(toggleRunCommit(search, "a"));
  assert.equal(a.toString(), "page=2&runsPage.b=3&keep=yes&collapsed=a");
  const both = new URLSearchParams(toggleRunCommit(a, "c"));
  assert.deepEqual(both.getAll("collapsed"), ["a", "c"]);
  const reopened = new URLSearchParams(toggleRunCommit(both, "a"));
  assert.equal(reopened.toString(), "page=2&runsPage.b=3&keep=yes&collapsed=c");
  clearRunCommitState(reopened);
  assert.equal(reopened.toString(), "page=2&keep=yes");
});

test("route normalization drops stale and duplicate values and clamps each page", () => {
  const search = new URLSearchParams(
    "page=00&collapsed=a&collapsed=a&collapsed=missing&runsPage.a=2&runsPage.old=3&runsPage.b=99&runsPage.c=1&keep=yes",
  );
  assert.equal(historyPage(search, "page"), 1);
  const groups = runCommitGroups(search, [group("a", 51), group("b", 26), group("c")]);
  assert.deepEqual(
    groups.map((item) => item.runsPage),
    [1, 2, 1],
  );
  assert.equal(search.toString(), "runsPage.b=2&keep=yes&collapsed=a");
  runCommitGroups(search, []);
  assert.equal(search.toString(), "keep=yes");
});

test("the first page shares one read for interleaved Runs from different commits", async () => {
  const groups = runCommitGroups(new URLSearchParams(), [group("a", 2), group("b")]);
  const queries = [];
  const items = [
    { commit: { sha: "a" }, id: "new" },
    { commit: { sha: "b" } },
    { commit: { sha: "a" }, id: "old" },
  ];
  const loaded = await loadCommitRuns(groups, 1, async (query) => {
    queries.push(query);
    return { data: { items } };
  });
  assert.deepEqual(queries, [{ limit: 3 }]);
  assert.deepEqual(loaded[0].runs, [items[0], items[2]]);
  assert.deepEqual(loaded[1].runs, [items[1]]);
});

test("incomplete groups load their exact pages and an error stays with its commit", async () => {
  const search = new URLSearchParams("runsPage.b=2&collapsed=c");
  const groups = runCommitGroups(search, [group("a", 100), group("b", 26), group("c"), group("d")]);
  const queries = [];
  const loaded = await loadCommitRuns(groups, 1, async (query) => {
    queries.push(query);
    if (!query.commitSha)
      return { data: { items: Array.from({ length: 100 }, () => ({ commit: { sha: "a" } })) } };
    if (query.commitSha === "b") return { data: { items: [{ id: "older" }] } };
    return { error: { detail: "Unavailable" } };
  });
  assert.deepEqual(queries, [
    { limit: 100 },
    { repositoryId: "repo", commitSha: "b", limit: 25, offset: 25 },
    { repositoryId: "repo", commitSha: "d", limit: 25, offset: 0 },
  ]);
  assert.equal(loaded[0].runs.length, 25);
  assert.deepEqual(loaded[1].runs, [{ id: "older" }]);
  assert.equal(loaded[2].runs, undefined);
  assert.equal(loaded[3].runsError, "Unavailable");
});

test("later pages skip the recent Runs lookup and omit collapsed commits", async () => {
  const params = new URLSearchParams("collapsed=b&runsPage.a=2&runsPage.c=3");
  const groups = runCommitGroups(params, [group("a", 31), group("b"), group("c", 61)]);
  const queries = [];
  await loadCommitRuns(groups, 2, async (query) => {
    queries.push(query);
    return { data: { items: [] } };
  });
  assert.deepEqual(
    queries.map(({ commitSha, offset }) => [commitSha, offset]),
    [
      ["a", 25],
      ["c", 50],
    ],
  );
});
