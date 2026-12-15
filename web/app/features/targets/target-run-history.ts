import type { ListRunsData, Problem, RunList, TargetRunCommit } from "~/api/generated";
import { pageFromSearchParam } from "../../shared/search-params.ts";

export const historyPageSize = 25;
const runsPagePrefix = "runsPage.";
const concurrentCommitReads = 5;
const maximumRunListSize = 100;

export function clearRunCommitState(params: URLSearchParams) {
  params.delete("collapsed");
  for (const name of new Set(params.keys())) {
    if (name.startsWith(runsPagePrefix)) params.delete(name);
  }
}

export function historyPage(params: URLSearchParams, name: string, total?: number) {
  const requested = pageFromSearchParam(params.get(name), historyPageSize);
  const page =
    total === undefined
      ? requested
      : Math.min(requested, Math.max(1, Math.ceil(total / historyPageSize)));
  if (page === 1) params.delete(name);
  else params.set(name, String(page));
  return page;
}

export function toggleRunCommit(search: URLSearchParams, sha: string) {
  const next = new URLSearchParams(search);
  if (next.has("collapsed", sha)) {
    next.delete("collapsed", sha);
  } else {
    next.append("collapsed", sha);
    next.delete(runsPagePrefix + sha);
  }
  return `?${next}`;
}

export function runCommitGroups(params: URLSearchParams, commits: readonly TargetRunCommit[]) {
  const visible = new Set(commits.map(({ commit }) => commit.sha));
  const requested = params.getAll("collapsed");
  const collapsed = new Set(requested.filter((sha) => visible.has(sha)));
  if (collapsed.size !== requested.length) {
    params.delete("collapsed");
    for (const sha of collapsed) params.append("collapsed", sha);
  }

  for (const name of new Set(params.keys())) {
    if (!name.startsWith(runsPagePrefix)) continue;
    const sha = name.slice(runsPagePrefix.length);
    if (!visible.has(sha) || collapsed.has(sha)) params.delete(name);
  }

  return commits.map((group) => {
    const pageParam = runsPagePrefix + group.commit.sha;
    return {
      ...group,
      expanded: !collapsed.has(group.commit.sha),
      pageParam,
      runsPage: historyPage(params, pageParam, group.runCount),
    };
  });
}

type CommitGroup = ReturnType<typeof runCommitGroups>[number];
type LoadedGroup = CommitGroup & { runs?: RunList["items"]; runsError?: string };
type LoadRuns = (
  query: NonNullable<ListRunsData["query"]>,
) => Promise<{ data?: RunList; error?: Problem }>;

export async function loadCommitRuns(groups: CommitGroup[], page: number, load: LoadRuns) {
  // The newest Runs often cover the entire first page of commits in one request.
  const runCount = groups.reduce((sum, group) => sum + group.runCount, 0);
  const recent =
    page === 1 && groups.filter((group) => group.expanded).length > 1
      ? await load({ limit: Math.min(maximumRunListSize, runCount) })
      : undefined;
  const byCommit = Map.groupBy(recent?.data?.items ?? [], (run) => run.commit.sha);

  async function loadGroup(group: CommitGroup): Promise<LoadedGroup> {
    if (!group.expanded) return group;
    const offset = (group.runsPage - 1) * historyPageSize;
    const items = byCommit.get(group.commit.sha);
    if (items && items.length >= Math.min(group.runCount, offset + historyPageSize)) {
      return { ...group, runs: items.slice(offset, offset + historyPageSize) };
    }

    const result = await load({
      repositoryId: group.repositoryId,
      commitSha: group.commit.sha,
      limit: historyPageSize,
      offset,
    });
    return {
      ...group,
      runs: result.data?.items,
      runsError: result.data ? undefined : (result.error?.detail ?? "Runs could not be loaded."),
    };
  }

  const loaded = [];
  for (let start = 0; start < groups.length; start += concurrentCommitReads) {
    const batch = groups.slice(start, start + concurrentCommitReads);
    loaded.push(...(await Promise.all(batch.map(loadGroup))));
  }
  return loaded;
}
