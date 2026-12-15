import { Alert, Group, Stack, Text, UnstyledButton } from "@mantine/core";
import { IconChevronDown, IconChevronRight } from "@tabler/icons-react";
import { Link, replace, useSearchParams } from "react-router";

import { createServerAPIClient } from "~/api/client.server";
import { listRuns, listTargetRunCommits } from "~/api/generated";
import { CommitReference } from "~/features/commits/git-commit";
import { RunCancellationForm, useRunCancellation } from "~/features/runs/run-history-actions";
import { RunHistoryTable } from "~/features/runs/run-history-table";
import {
  clearRunCommitState,
  historyPage,
  historyPageSize,
  loadCommitRuns,
  runCommitGroups,
  toggleRunCommit,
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
    clearRunCommitState(search);
    return replace(url.pathname + url.search);
  }

  const commits = runCommitGroups(search, pageData.items);
  if (search.toString() !== original) return replace(url.pathname + url.search);

  const items = await loadCommitRuns(commits, page, (query) =>
    listRuns({
      client,
      query: { ...query, targetId: params.targetId },
      signal: request.signal,
    }),
  );
  return { groups: { items, total: pageData.total }, page };
}

export default function TargetRuns({ loaderData }: Route.ComponentProps) {
  const [search] = useSearchParams();
  const { groups, page } = loaderData;
  const cancellation = useRunCancellation(groups?.items.flatMap((group) => group.runs ?? []) ?? []);

  if (!groups) {
    return (
      <Alert color="red" title="Run history unavailable">
        {loaderData.error}
      </Alert>
    );
  }

  return (
    <Stack className="target-run-history" gap="lg">
      <SectionHeader
        title="Runs by commit"
        actions={<RunCancellationForm {...cancellation} selectAll={groups.items.length > 1} />}
      />
      {groups.total === 0 && <Text c="dimmed">No Runs for this Target yet.</Text>}
      {groups.items.map((group) => {
        const { commit, repositoryId, runCount, latestRunAt, expanded, runs, runsError } = group;
        const Chevron = expanded ? IconChevronDown : IconChevronRight;
        const panelId = `runs-${commit.sha}`;
        return (
          <Stack gap="sm" key={commit.sha}>
            <Group gap="sm" wrap="wrap">
              <UnstyledButton
                component={Link}
                maw="100%"
                to={toggleRunCommit(search, commit.sha)}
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
                </Group>
              </UnstyledButton>
              {(commit.title || commit.url) && (
                <CommitReference commit={commit} repositoryId={repositoryId} />
              )}
              <Text c="dimmed" ml="auto" size="sm">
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
                    cancellation={cancellation}
                    emptyMessage="No Runs for this commit."
                    runs={runs}
                    showSource
                    targetDetail
                  />
                )}
                {runs && runCount > historyPageSize && (
                  <ListPagination
                    itemCount={runs.length}
                    noun="Runs"
                    page={group.runsPage}
                    pageParam={group.pageParam}
                    pageSize={historyPageSize}
                    total={runCount}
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
          updatePageParams={clearRunCommitState}
          total={groups.total}
        />
      )}
    </Stack>
  );
}
