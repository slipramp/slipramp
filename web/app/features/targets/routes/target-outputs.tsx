import {
  ActionIcon,
  Alert,
  Anchor,
  Badge,
  Code,
  CopyButton,
  Group,
  Paper,
  Stack,
  Table,
  Text,
  Tooltip,
} from "@mantine/core";
import { IconCheck, IconCopy, IconLock } from "@tabler/icons-react";
import { Link, useOutletContext } from "react-router";

import { createServerAPIClient } from "~/api/client.server";
import { getTargetOutputs } from "~/api/generated";
import { CommitReference } from "~/features/commits/git-commit";
import { displayTargetOutputs } from "~/features/targets/target-outputs.server";
import { shortIdentifier } from "~/shared/display";
import { RelativeTime } from "~/shared/display-values";
import { EmptyState, SectionHeader } from "~/shared/page";
import { skipPresentationSearchParamRevalidation } from "~/shared/search-params";

import type { Route } from "./+types/target-outputs";
import type { TargetOutletContext } from "./target";

export const shouldRevalidate = skipPresentationSearchParamRevalidation;

export async function loader({ context, params, request }: Route.LoaderArgs) {
  const client = createServerAPIClient(request, context);
  const result = await getTargetOutputs({
    client,
    path: { targetId: params.targetId },
    parseAs: "text",
  });
  return {
    outputs: displayTargetOutputs(result.data),
    error: result.error?.detail ?? "Target outputs could not be loaded.",
  };
}

export default function TargetOutputs({ loaderData }: Route.ComponentProps) {
  const { target } = useOutletContext<TargetOutletContext>();
  const { outputs, error } = loaderData;
  if (!outputs)
    return (
      <Alert color="red" title="Outputs unavailable">
        {error}
      </Alert>
    );

  const publication = outputs.publication;
  if (!publication) {
    const configured = Object.values(target.definition.spec.actions).some(
      (action) => action.outputs,
    );
    return (
      <EmptyState
        title="No published outputs"
        description={
          target.archivedAt
            ? "Archived targets have no current outputs."
            : configured
              ? "Outputs will appear when a publishing action succeeds."
              : "Declare outputs on an action to publish key/value pairs for this target."
        }
      />
    );
  }

  return (
    <Stack gap="md">
      <SectionHeader title="Current outputs" />
      <Group gap="xs">
        <Text size="sm">Published by</Text>
        <Anchor component={Link} size="sm" to={`/runs/${publication.runId}`}>
          {publication.action} · {shortIdentifier(publication.runId)}
        </Anchor>
        <CommitReference commit={publication.commit} repositoryId={target.repositoryId} />
        <RelativeTime c="dimmed" size="sm" value={publication.finishedAt} />
      </Group>
      {outputs.items.length === 0 ? (
        <EmptyState description="This Run published an empty output set." />
      ) : (
        <Paper className="technical-data-table" withBorder>
          <Table horizontalSpacing="md" verticalSpacing="sm" layout="fixed">
            <Table.Thead>
              <Table.Tr>
                <Table.Th w={{ base: "40%", sm: "33%" }}>Key</Table.Th>
                <Table.Th>JSON value</Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {outputs.items.map((output) => (
                <Table.Tr key={output.key}>
                  <Table.Th
                    scope="row"
                    tt="none"
                    style={{ verticalAlign: "top", letterSpacing: "normal" }}
                  >
                    <Code style={{ overflowWrap: "anywhere", whiteSpace: "pre-wrap" }}>
                      {output.key}
                    </Code>
                  </Table.Th>
                  <Table.Td>
                    {output.json === null ? (
                      <Badge
                        color="orange"
                        variant="light"
                        leftSection={<IconLock aria-hidden size={12} />}
                      >
                        Sensitive
                      </Badge>
                    ) : (
                      <OutputValue name={output.key} json={output.json} />
                    )}
                  </Table.Td>
                </Table.Tr>
              ))}
            </Table.Tbody>
          </Table>
        </Paper>
      )}
    </Stack>
  );
}

function OutputValue({ name, json }: Readonly<{ name: string; json: string }>) {
  return (
    <Group align="flex-start" justify="space-between" wrap="nowrap" gap="xs">
      <Text
        component="pre"
        ff="monospace"
        size="sm"
        mah={320}
        m={0}
        style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere", overflow: "auto" }}
      >
        {json}
      </Text>
      <CopyButton value={json}>
        {({ copy, copied }) => (
          <Tooltip label={copied ? "Copied" : "Copy JSON"}>
            <ActionIcon
              aria-label={`Copy ${name} as JSON`}
              color={copied ? "teal" : "gray"}
              variant="subtle"
              onClick={copy}
            >
              {copied ? <IconCheck size={16} /> : <IconCopy size={16} />}
            </ActionIcon>
          </Tooltip>
        )}
      </CopyButton>
    </Group>
  );
}
