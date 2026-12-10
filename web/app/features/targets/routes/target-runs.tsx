import { Alert, Badge, Group, Stack, Text, UnstyledButton } from "@mantine/core";
import { IconChevronDown, IconChevronRight } from "@tabler/icons-react";
import { Link, replace, useSearchParams } from "react-router";

import { createServerAPIClient } from "~/api/client.server";
import { listRuns, listTargetRunCommits } from "~/api/generated";
import { CommitReference } from "~/features/commits/git-commit";
import { RunHistoryTable } from "~/features/runs/run-history-table";
import { useActivityRefresh } from "~/features/shell/activity-refresh";
import {
  clearRunCommit,
  historyPage,
  historyPageSize,
  selectRunCommit,
  selectedRunCommit,
} from "~/features/targets/target-run-history";
import { RelativeTime } from "~/shared/display-values";
import { ListPagination } from "~/shared/list-controls";
import { SectionHeader } from "~/shared/page";

import type { Route } from "./+types/target-runs";

export async function loader({ context, params, request, url: routeURL }: Route.LoaderArgs) {
  const client = createServerAPIClient(request, context);
  const url = new URL(routeURL);
  const search = url.searchParams;
  const original = search.toString();
  const page = historyPage(search, "page");
  const groups = await listTargetRunCommits({
    client,
    path: { targetId: params.targetId },
    query: { limit: historyPageSize, offset: (page - 1) * historyPageSize },
  });
  const pageData = groups.data;
  if (!pageData) return { error: groups.error?.detail ?? "Commit history could not be loaded." };

  if (historyPage(search, "page", pageData.total) !== page) {
    clearRunCommit(search);
    return replace(url.pathname + url.search);
  }

  const selected = selectedRunCommit(
    search,
    pageData.items.map((item) => item.commit.sha),
  );
  const group = pageData.items.find((item) => item.commit.sha === selected);
  const runsPage = historyPage(search, "runsPage");
  if (runsPage > 1 && selected && !search.has("commit")) search.set("commit", selected);
  if (search.toString() !== original) return replace(url.pathname + url.search);

  const runs =
    group &&
    (await listRuns({
      client,
      query: {
        repositoryId: group.repositoryId,
        targetId: params.targetId,
        commitSha: group.commit.sha,
        limit: historyPageSize,
        offset: (runsPage - 1) * historyPageSize,
      },
    }));
  if (runs?.data && historyPage(search, "runsPage", runs.data.total) !== runsPage) {
    return replace(url.pathname + url.search);
  }
  return {
    groups: pageData,
    page,
    selected,
    runsPage,
    runs: runs?.data,
    runsError:
      group && !runs?.data ? (runs?.error?.detail ?? "Runs could not be loaded.") : undefined,
  };
}

export default function TargetRuns({ loaderData }: Route.ComponentProps) {
  const [search] = useSearchParams();
  const { groups, page, selected, runs, runsPage, runsError } = loaderData;
  useActivityRefresh(runs?.items.some((run) => run.phase !== "finished") ?? false);
  if (!groups) {
    return (
      <Alert color="red" title="Run history unavailable">
        {loaderData.error}
      </Alert>
    );
  }

  return (
    <Stack gap="lg">
      <SectionHeader title="Runs by commit" />
      {groups.total === 0 && <Text c="dimmed">No Runs for this Target yet.</Text>}
      {groups.items.map(({ commit, repositoryId, runCount, latestRunAt }) => {
        const expanded = selected === commit.sha;
        const Chevron = expanded ? IconChevronDown : IconChevronRight;
        const panelId = `runs-${commit.sha}`;
        return (
          <Stack gap="sm" key={commit.sha}>
            <Group gap="sm" wrap="wrap">
              <UnstyledButton
                component={Link}
                maw="100%"
                to={selectRunCommit(search, expanded ? undefined : commit.sha)}
                preventScrollReset
                aria-expanded={expanded}
                aria-controls={expanded ? panelId : undefined}
                aria-label={`${expanded ? "Collapse" : "Expand"} Runs for ${commit.title ?? commit.sha}`}
              >
                <Group gap="xs" wrap="nowrap">
                  <Chevron size={16} aria-hidden style={{ flexShrink: 0 }} />
                  <Text fw={650} lineClamp={2} style={{ overflowWrap: "anywhere" }}>
                    {commit.title ?? `Commit ${commit.sha.slice(0, 12)}`}
                  </Text>
                  <Badge variant="light" style={{ flexShrink: 0 }}>
                    {runCount} {runCount === 1 ? "Run" : "Runs"}
                  </Badge>
                </Group>
              </UnstyledButton>
              {(commit.title || commit.url) && (
                <CommitReference commit={commit} repositoryId={repositoryId} />
              )}
              <Text c="dimmed" size="sm">
                Latest Run <RelativeTime inherit value={latestRunAt} />
              </Text>
            </Group>
            {expanded && (
              <Stack gap="sm" id={panelId}>
                {runsError && (
                  <Alert color="red" title="Runs unavailable">
                    {runsError}
                  </Alert>
                )}
                {runs && (
                  <RunHistoryTable
                    emptyMessage="No Runs for this commit."
                    runs={runs.items}
                    showActions
                    showSource
                    showTarget={false}
                  />
                )}
                {runs && runs.total > historyPageSize && (
                  <ListPagination
                    itemCount={runs.items.length}
                    noun="Runs"
                    page={runsPage}
                    pageParam="runsPage"
                    updatePageParams={(next) => next.set("commit", commit.sha)}
                    pageSize={historyPageSize}
                    total={runs.total}
                  />
                )}
              </Stack>
            )}
          </Stack>
        );
      })}
      {groups.total > 0 && (
        <ListPagination
          itemCount={groups.items.length}
          noun="commits"
          page={page}
          pageSize={historyPageSize}
          updatePageParams={clearRunCommit}
          total={groups.total}
        />
      )}
    </Stack>
  );
}
