import { ActionIcon, Menu } from "@mantine/core";
import { IconDotsVertical, IconOctagonFilled } from "@tabler/icons-react";
import { useEffect } from "react";
import { Form, useFetcher, useNavigation } from "react-router";

import type { Run } from "~/api/generated";
import { shortIdentifier } from "~/shared/display";
import { applicablePlan, canCancelRun } from "./action-run";
import type { loader } from "./routes/run-artifacts";
import { ArtifactAction, RerunMenuItems } from "./run-action-controls";

export function RunHistoryActions({ run }: Readonly<{ run: Run }>) {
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
          loading={submitting}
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
