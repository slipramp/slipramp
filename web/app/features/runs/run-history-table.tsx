import {
  Anchor,
  Badge,
  Checkbox,
  Group,
  Paper,
  Stack,
  Table,
  Text,
  VisuallyHidden,
} from "@mantine/core";
import type { ReactNode } from "react";
import { Link } from "react-router";

import type { Run } from "~/api/generated";
import { CommitReference } from "~/features/commits/git-commit";
import { KawaiiActivity } from "~/features/mascot/kawaii-activity";
import { runActivity } from "~/features/mascot/execution-activity";
import {
  RunCancellationForm,
  RunHistoryActions,
  SelectAllRuns,
  useRunCancellation,
} from "~/features/runs/run-history-actions";
import { runActionHistoryPath } from "~/features/runs/run-history-filters";
import { RunSourceLabel } from "~/features/runs/run-source";
import { runStatusColor, runStatusLabel } from "~/features/runs/run-status";
import { targetFilterPath } from "~/features/targets/target-filter";
import { formatDuration, shortIdentifier } from "~/shared/display";
import { RelativeTime } from "~/shared/display-values";
import { Identity } from "~/shared/identity";
import { EmptyState } from "~/shared/page";
import { useTimeZone } from "~/shared/time-zone-preference";

type RunHistoryProps = Readonly<{
  emptyMessage: string;
  historyFilters?: URLSearchParams;
  plainEmpty?: boolean;
  repositoryNames?: ReadonlyMap<string, string>;
  runs: Run[];
  showRevision?: boolean;
  showSource?: boolean;
  targetDetail?: boolean;
}>;

export function RunHistoryWithActions(props: RunHistoryProps) {
  const cancellation = useRunCancellation(props.runs);
  return (
    <RunHistoryTable {...props} cancellation={cancellation}>
      <RunCancellationForm {...cancellation} />
    </RunHistoryTable>
  );
}

export function RunHistoryTable({
  cancellation,
  children,
  emptyMessage,
  historyFilters,
  plainEmpty = false,
  repositoryNames,
  runs,
  showRevision = false,
  showSource = false,
  targetDetail = false,
}: RunHistoryProps & {
  cancellation?: ReturnType<typeof useRunCancellation>;
  children?: ReactNode;
}) {
  const { timeZone } = useTimeZone();
  const selectable = cancellation && cancellation.eligible.size > 0;

  if (runs.length === 0) {
    return plainEmpty ? (
      <Text c="dimmed">{emptyMessage}</Text>
    ) : (
      <EmptyState description={emptyMessage} />
    );
  }

  const minWidth =
    (targetDetail ? 490 : 640) +
    (showRevision ? 150 : 0) +
    (showSource ? 150 : 0) +
    (selectable ? 48 : 0);

  return (
    <Paper withBorder>
      {children}
      <Table.ScrollContainer minWidth={minWidth} pos="relative" type="native">
        <Table verticalSpacing="sm">
          <Table.Thead>
            <Table.Tr>
              {selectable && (
                <Table.Th w={48}>
                  <SelectAllRuns {...cancellation} runs={runs} />
                </Table.Th>
              )}
              <Table.Th>{targetDetail ? "Action / run" : "Workload / run"}</Table.Th>
              <Table.Th>Status</Table.Th>
              {!targetDetail && <Table.Th>Execution</Table.Th>}
              {showRevision ? <Table.Th>Revision</Table.Th> : null}
              {showSource ? <Table.Th>Source / actor</Table.Th> : null}
              <Table.Th>Timing</Table.Th>
              {cancellation && (
                <Table.Th w={48}>
                  <VisuallyHidden>Actions</VisuallyHidden>
                </Table.Th>
              )}
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {runs.map((run) => (
              <Table.Tr
                key={run.id}
                bg={
                  cancellation?.selected.has(run.id)
                    ? "var(--mantine-primary-color-light)"
                    : undefined
                }
              >
                {selectable && (
                  <Table.Td>
                    <Checkbox
                      aria-label={`Select run ${shortIdentifier(run.id)}`}
                      checked={cancellation.selected.has(run.id)}
                      disabled={cancellation.pending || !cancellation.eligible.has(run.id)}
                      form={cancellation.formId}
                      name="runId"
                      value={run.id}
                      onChange={(event) => {
                        const next = new Set(cancellation.selected);
                        if (event.currentTarget.checked) next.add(run.id);
                        else next.delete(run.id);
                        cancellation.setChecked(next);
                      }}
                    />
                  </Table.Td>
                )}
                <Table.Td>
                  <RunSummary
                    actionFilterTo={historyFilters && runActionHistoryPath(historyFilters, run)}
                    run={run}
                    showTarget={!targetDetail}
                  />
                </Table.Td>
                <Table.Td>
                  <RunStatus run={run} />
                </Table.Td>
                {!targetDetail && (
                  <Table.Td>
                    <RunExecution run={run} />
                  </Table.Td>
                )}
                {showRevision ? (
                  <Table.Td>
                    <RunRevision
                      repositoryName={repositoryNames?.get(run.repositoryId)}
                      run={run}
                    />
                  </Table.Td>
                ) : null}
                {showSource ? (
                  <Table.Td>
                    <RunSource run={run} timeZone={timeZone} />
                  </Table.Td>
                ) : null}
                <Table.Td className="run-history-timing">
                  <RunTiming run={run} />
                </Table.Td>
                {cancellation && (
                  <Table.Td>
                    <RunHistoryActions
                      run={run}
                      canceling={cancellation.pending && cancellation.selected.has(run.id)}
                    />
                  </Table.Td>
                )}
              </Table.Tr>
            ))}
          </Table.Tbody>
        </Table>
      </Table.ScrollContainer>
    </Paper>
  );
}

function RunSummary({
  actionFilterTo,
  run,
  showTarget,
}: Readonly<{ actionFilterTo?: string; run: Run; showTarget: boolean }>) {
  return (
    <Stack align="flex-start" gap={0}>
      <Anchor component={Link} fw={600} size="sm" to={`/runs/${run.id}`}>
        Run {shortIdentifier(run.id)}
      </Anchor>
      <Text c="dimmed" className="run-history-action" size="xs">
        {showTarget ? (
          <>
            <Anchor c="inherit" component={Link} size="xs" to={`/targets/${run.targetId}`}>
              {run.target}
            </Anchor>
            {" / "}
          </>
        ) : null}
        {actionFilterTo ? (
          <Anchor
            aria-label={`Filter runs by ${run.target} / ${run.action}`}
            c="inherit"
            component={Link}
            size="xs"
            to={actionFilterTo}
          >
            {run.action}
          </Anchor>
        ) : (
          run.action
        )}
      </Text>
    </Stack>
  );
}

function RunStatus({ run }: Readonly<{ run: Run }>) {
  return (
    <Group className="run-history-status" gap="xs" justify="space-between">
      <Stack align="flex-start" gap={4}>
        <Badge className="status-badge" color={runStatusColor(run)} variant="light">
          {runStatusLabel(run)}
        </Badge>
        {run.observationState === "unknown" ? (
          <Badge color="yellow" variant="outline">
            Controller updates unavailable
          </Badge>
        ) : null}
      </Stack>
      <KawaiiActivity activity={runActivity(run)} animationKey={run.id} compact />
    </Group>
  );
}

function RunExecution({ run }: Readonly<{ run: Run }>) {
  return (
    <Stack gap={0}>
      <Anchor component={Link} size="sm" to={targetFilterPath("runtime", run.runtime)}>
        {run.runtime}
      </Anchor>
      <Anchor
        c="dimmed"
        component={Link}
        size="xs"
        to={`/placements/${encodeURIComponent(run.placement)}`}
      >
        {run.placement}
      </Anchor>
    </Stack>
  );
}

function RunRevision({ repositoryName, run }: Readonly<{ repositoryName?: string; run: Run }>) {
  return (
    <Stack align="flex-start" gap={0}>
      <CommitReference commit={run.commit} repositoryId={run.repositoryId} />
      <Anchor c="dimmed" component={Link} size="xs" to={`/repositories/${run.repositoryId}`}>
        {repositoryName ?? shortIdentifier(run.repositoryId)}
      </Anchor>
    </Stack>
  );
}

function RunSource({ run, timeZone }: Readonly<{ run: Run; timeZone: string }>) {
  const principal =
    run.createdBy?.displayName ??
    (run.source.type === "git" ||
    run.source.type === "dependency" ||
    run.source.type === "schedule" ||
    run.source.type === "pull-request"
      ? "Automation"
      : "System");

  return (
    <Stack gap={0}>
      {run.source.type === "promotion" && run.source.promotion ? (
        <Anchor component={Link} size="sm" to={`/promotions/${run.source.promotion.promotionId}`}>
          <RunSourceLabel source={run.source} timeZone={timeZone} />
        </Anchor>
      ) : (
        <Text size="sm">
          <RunSourceLabel source={run.source} timeZone={timeZone} />
        </Text>
      )}
      <Identity avatarSize={22} name={principal} nameProps={{ c: "dimmed", fw: 500, size: "xs" }} />
    </Stack>
  );
}

function RunTiming({ run }: Readonly<{ run: Run }>) {
  let runtime = "Not started";
  if (run.startedAt) {
    runtime = `${formatDuration(run.startedAt, run.finishedAt)} ${run.finishedAt ? "runtime" : "elapsed"}`;
  }

  return (
    <Stack gap={0}>
      <RelativeTime size="sm" value={run.createdAt} />
      <Text
        c="dimmed"
        size="xs"
        suppressHydrationWarning={Boolean(run.startedAt && !run.finishedAt)}
      >
        {runtime}
      </Text>
    </Stack>
  );
}
