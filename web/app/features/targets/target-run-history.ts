import { pageFromSearchParam } from "../../shared/search-params.ts";

export const historyPageSize = 25;
export function clearRunCommit(params: URLSearchParams) {
  params.delete("commit");
  params.delete("runsPage");
}

export function historyPage(params: URLSearchParams, name: "page" | "runsPage", total?: number) {
  const requested = pageFromSearchParam(params.get(name), historyPageSize);
  const page =
    total === undefined
      ? requested
      : Math.min(requested, Math.max(1, Math.ceil(total / historyPageSize)));
  if (page === 1) params.delete(name);
  else params.set(name, String(page));
  return page;
}

export function selectedRunCommit(params: URLSearchParams, commits: readonly string[]) {
  const requested = params.get("commit");
  if (requested === "none" && commits.length > 0) {
    params.set("commit", "none");
    params.delete("runsPage");
    return undefined;
  }
  if (requested !== null && commits.includes(requested)) {
    params.set("commit", requested);
    return requested;
  }
  params.delete("commit");
  if (requested !== null || commits.length === 0) params.delete("runsPage");
  return commits[0];
}

export function selectRunCommit(search: URLSearchParams, sha: string | undefined) {
  const params = new URLSearchParams(search);
  params.set("commit", sha ?? "none");
  params.delete("runsPage");
  return `?${params}`;
}
