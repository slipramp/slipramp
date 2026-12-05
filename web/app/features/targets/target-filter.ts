import type { TargetSyncStatusFilter } from "~/api/generated";

export type TargetFilterName = "runtime" | "placement" | "syncStatus";

export const targetListFilterNames = ["q", "repositoryId", "runtime", "placement", "syncStatus"];

export const targetSyncStatusOptions = [
  { label: "All statuses", value: "" },
  { label: "Out of sync or unknown", value: "different-or-unknown" },
  { label: "Out of sync", value: "different" },
  { label: "Unknown", value: "unknown" },
  { label: "Synced", value: "matched" },
] satisfies { label: string; value: TargetSyncStatusFilter | "" }[];

export function readTargetSyncStatusFilter(url: URL) {
  const values = url.searchParams.getAll("syncStatus");
  const syncStatus =
    targetSyncStatusOptions.find((option) => option.value === values[0])?.value || undefined;
  if (values.length === 0 || (values.length === 1 && syncStatus)) return { syncStatus };

  const canonical = new URL(url);
  if (syncStatus) canonical.searchParams.set("syncStatus", syncStatus);
  else canonical.searchParams.delete("syncStatus");
  canonical.searchParams.delete("page");
  return { syncStatus, redirectTo: canonical.pathname + canonical.search };
}

export function targetFilterPath(name: TargetFilterName, value: string, current?: URLSearchParams) {
  const searchParams = new URLSearchParams(current);
  searchParams.set(name, value);
  searchParams.delete("page");
  return `/targets?${searchParams}`;
}

export function clearTargetFiltersPath(current: URLSearchParams) {
  const searchParams = new URLSearchParams(current);
  for (const name of targetListFilterNames) searchParams.delete(name);
  searchParams.delete("page");
  return searchParams.size > 0 ? `/targets?${searchParams}` : "/targets";
}
