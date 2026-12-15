import { ActionIcon, Anchor, Button, Checkbox, Group, Menu, Stack, Text } from "@mantine/core";
import { notifications } from "@mantine/notifications";
import { IconDotsVertical, IconOctagonFilled } from "@tabler/icons-react";
import { useEffect, useId, useState } from "react";
import { Form, Link, useFetcher, useNavigation } from "react-router";

import type { Run } from "~/api/generated";
import { shortIdentifier } from "~/shared/display";
import { applicablePlan, canCancelRun } from "./action-run";
import type { loader } from "./routes/run-artifacts";
import type { action } from "./routes/runs";
import { ArtifactAction, RerunMenuItems } from "./run-action-controls";
import { runCancellationSelection } from "./run-cancellation";

export function useRunCancellation(runs: Run[]) {
  const formId = useId();
  const [checked, setChecked] = useState(() => new Set<string>());
  const fetcher = useFetcher<typeof action>();
  const { data, reset, state } = fetcher;
  const { eligible, selected } = runCancellationSelection(runs, checked);
  if (selected.size !== checked.size) setChecked(selected);

  useEffect(() => {
    if (state !== "idle" || !data) return;
    reset();
    if (data.error !== undefined) {
      notifications.show({ color: "red", title: "Cancellation failed", message: data.error });
      return;
    }

    const { failures, requested } = data;
    if (failures.length === 0) {
      notifications.show({
        color: "green",
        message: `Cancellation requested for ${requested} ${requested === 1 ? "Run" : "Runs"}.`,
      });
      return;
    }

    const total = requested + failures.length;
    notifications.show({
      autoClose: false,
      color: "red",
      title: `Could not cancel ${failures.length} of ${total} ${total === 1 ? "Run" : "Runs"}`,
      message: (
        <Stack gap="xs" mah={240} style={{ overflowY: "auto" }}>
          {failures.map(({ runId, message }) => (
            <Text key={runId} size="sm">
              <Anchor component={Link} to={`/runs/${runId}`}>
                Run {shortIdentifier(runId)}
              </Anchor>
              {" · "}
              {message}
            </Text>
          ))}
        </Stack>
      ),
    });
  }, [data, reset, state]);

  return { eligible, selected, setChecked, formId, fetcher, pending: state !== "idle" };
}

type RunCancellation = ReturnType<typeof useRunCancellation>;

export function SelectAllRuns({
  eligible,
  selected,
  pending,
  setChecked,
  runs,
}: RunCancellation & { runs?: Run[] }) {
  const ids = runs ? runs.map((run) => run.id).filter((id) => eligible.has(id)) : [...eligible];
  const count = ids.filter((id) => selected.has(id)).length;
  return (
    <Checkbox
      aria-label={
        runs
          ? "Select all cancelable runs in this table"
          : "Select all cancelable runs on this page"
      }
      label={runs ? undefined : "Select all"}
      checked={ids.length > 0 && count === ids.length}
      disabled={pending || ids.length === 0}
      indeterminate={count > 0 && count < ids.length}
      onChange={(event) => {
        const next = new Set(selected);
        for (const id of ids) {
          if (event.currentTarget.checked) next.add(id);
          else next.delete(id);
        }
        setChecked(next);
      }}
    />
  );
}

export function RunCancellationForm({
  selectAll,
  ...selection
}: RunCancellation & { selectAll?: boolean }) {
  const { selected, setChecked, formId, fetcher, pending } = selection;
  if (!selection.eligible.size || (!selectAll && !selected.size)) return null;

  return (
    <fetcher.Form action="/runs" id={formId} method="post" preventScrollReset>
      <input name="intent" type="hidden" value="cancel-selected" />
      <Group gap="md" justify="space-between" px={selectAll ? 0 : "md"} py={selectAll ? 0 : "sm"}>
        {selectAll && <SelectAllRuns {...selection} />}
        {selected.size > 0 && (
          <>
            <Text component="output" fw={600} size="sm">
              {selected.size} selected
            </Text>
            <Group gap="xs">
              <Button
                aria-label="Clear selection"
                disabled={pending}
                onClick={() => setChecked(new Set())}
                size="compact-sm"
                type="button"
                variant="subtle"
              >
                Clear
              </Button>
              <Button
                color="red"
                leftSection={<IconOctagonFilled aria-hidden size={14} />}
                loading={pending}
                size="compact-sm"
                type="submit"
                variant="light"
              >
                Cancel selected
              </Button>
            </Group>
          </>
        )}
      </Group>
    </fetcher.Form>
  );
}

export function RunHistoryActions({ run, canceling }: Readonly<{ run: Run; canceling: boolean }>) {
  const runPath = `/runs/${run.id}`;
  const navigation = useNavigation();
  const submitting = navigation.state !== "idle" && navigation.formAction === runPath;
  const finished = run.phase === "finished";
  const disabled = !finished && !canCancelRun(run);
  const label = `Actions for run ${shortIdentifier(run.id)}`;

  return (
    <Menu position="bottom-end" shadow="md" width={240}>
      <Menu.Target>
        <ActionIcon
          aria-label={label}
          color="gray"
          disabled={disabled}
          loading={submitting || canceling}
          title={disabled ? "Cancellation already requested" : label}
          variant="subtle"
        >
          <IconDotsVertical aria-hidden size={18} />
        </ActionIcon>
      </Menu.Target>
      <Menu.Dropdown>
        {finished ? (
          <>
            <Menu.Label>Run again</Menu.Label>
            <RerunMenuItems action={runPath} run={run} />
            {run.outcome === "succeeded" &&
              Object.values(run.artifactConsumers).some((consumers) =>
                consumers.some((consumer) => consumer.action === "apply"),
              ) && <ApplyPlanMenuItem run={run} />}
          </>
        ) : canCancelRun(run) ? (
          <Form action={runPath} method="post">
            <input name="intent" type="hidden" value="cancel" />
            <Menu.Item
              color="red"
              leftSection={<IconOctagonFilled aria-hidden size={16} />}
              type="submit"
            >
              Cancel run
            </Menu.Item>
          </Form>
        ) : null}
      </Menu.Dropdown>
    </Menu>
  );
}

function ApplyPlanMenuItem({ run }: Readonly<{ run: Run }>) {
  const { data, load } = useFetcher<typeof loader>();
  useEffect(() => {
    void load(`/runs/${run.id}/artifacts`);
  }, [load, run.id]);

  if (!data) {
    return (
      <Menu.Label>
        <output>
          {data === null
            ? "Plan availability could not be checked."
            : "Checking plan availability…"}
        </output>
      </Menu.Label>
    );
  }
  const selection = applicablePlan(run, data);
  return selection ? (
    <>
      <Menu.Divider />
      <ArtifactAction {...selection} display="menu" />
    </>
  ) : null;
}
