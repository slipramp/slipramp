import { Button, Paper, Stack, Text } from "@mantine/core";
import { IconListDetails } from "@tabler/icons-react";
import { Link, useOutletContext } from "react-router";

import { SectionHeader } from "~/shared/page";

import type { RepositoryOutletContext } from "./repository";

export default function RepositoryOverview() {
  const { repository, targetCount } = useOutletContext<RepositoryOutletContext>();

  return (
    <Stack gap="md">
      <SectionHeader
        actions={
          targetCount ? (
            <Button
              component={Link}
              leftSection={<IconListDetails size={16} />}
              size="compact-md"
              to={`/targets?repositoryId=${encodeURIComponent(repository.id)}`}
              variant="light"
            >
              View targets
            </Button>
          ) : null
        }
        title="Targets"
      />
      <Paper p="md" withBorder>
        <Stack gap={2}>
          <Text fw={600}>
            {targetCount === undefined
              ? "No active catalog"
              : `${targetCount} active target${targetCount === 1 ? "" : "s"}`}
          </Text>
          <Text c="dimmed" size="sm">
            {targetCount === undefined
              ? "Slipramp has not accepted a catalog revision for this repository yet."
              : targetCount === 0
                ? "This catalog contains no targets."
                : "Search and browse this repository’s targets in the main target index."}
          </Text>
        </Stack>
      </Paper>
    </Stack>
  );
}
