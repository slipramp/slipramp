import { Alert, Button, Stack } from "@mantine/core";
import { IconListDetails } from "@tabler/icons-react";
import { Link } from "react-router";

import type { Run } from "~/api/generated";
import { RunHistoryTable, RunHistoryWithActions } from "~/features/runs/run-history-table";
import { useActivityRefresh } from "~/features/shell/activity-refresh";
import { SectionHeader, SectionLink } from "~/shared/page";

export const recentRunLimit = 10;

export function RecentRuns({
  autoRefresh,
  available,
  description,
  emptyMessage,
  plainEmpty = false,
  runs,
  showActions = false,
  showSource = false,
  targetDetail = false,
  title = "Recent runs",
  viewAllTo,
}: Readonly<{
  autoRefresh?: boolean;
  available: boolean;
  description?: string;
  emptyMessage: string;
  plainEmpty?: boolean;
  runs: Run[];
  showActions?: boolean;
  showSource?: boolean;
  targetDetail?: boolean;
  title?: string;
  viewAllTo: string;
}>) {
  useActivityRefresh(autoRefresh ?? runs.some((run) => run.phase !== "finished"));
  const History = showActions ? RunHistoryWithActions : RunHistoryTable;

  return (
    <Stack gap="md">
      <SectionHeader
        actions={
          targetDetail ? (
            <SectionLink to={viewAllTo}>View all runs</SectionLink>
          ) : (
            <Button
              component={Link}
              leftSection={<IconListDetails size={16} />}
              size="compact-md"
              to={viewAllTo}
              variant="light"
            >
              View all runs
            </Button>
          )
        }
        description={description}
        title={title}
      />
      {!available ? (
        <Alert color="red" title="Run history unavailable">
          Run history could not be loaded.
        </Alert>
      ) : (
        <History
          emptyMessage={emptyMessage}
          plainEmpty={plainEmpty}
          runs={runs}
          showSource={showSource}
          targetDetail={targetDetail}
        />
      )}
    </Stack>
  );
}
