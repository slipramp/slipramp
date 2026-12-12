import { Alert, Anchor, Badge, Code, Paper, Stack, Table, Text } from "@mantine/core";
import { Link } from "react-router";

import { createServerAPIClient } from "~/api/client.server";
import { getTargetDependencies, type TargetDependency } from "~/api/generated";
import { shortIdentifier } from "~/shared/display";
import { EmptyState, SectionHeader } from "~/shared/page";
import { skipPresentationSearchParamRevalidation } from "~/shared/search-params";

import type { Route } from "./+types/target-dependencies";

export const shouldRevalidate = skipPresentationSearchParamRevalidation;

export async function loader({ context, params, request }: Route.LoaderArgs) {
  const client = createServerAPIClient(request, context);
  const result = await getTargetDependencies({ client, path: { targetId: params.targetId } });
  return {
    items: result.data?.items,
    error: result.error?.detail ?? "Target dependencies could not be loaded.",
  };
}

const statusColors = {
  current: "green",
  outdated: "orange",
  missing: "gray",
  waiting: "blue",
  blocked: "red",
} satisfies Record<TargetDependency["status"], string>;

export default function TargetDependencies({ loaderData, params }: Route.ComponentProps) {
  const { items, error } = loaderData;
  if (!items)
    return (
      <Alert color="red" title="Dependencies unavailable">
        {error}
      </Alert>
    );
  if (!items.length) {
    return (
      <EmptyState
        title="No dependencies"
        description="This Target has no upstream requirements or downstream consumers."
      />
    );
  }
  return (
    <Stack gap="xl">
      <DependencyTable
        title="Upstream"
        rows={items.filter((item) => item.consumerId === params.targetId)}
      />
      <DependencyTable
        title="Downstream"
        rows={items.filter((item) => item.producerId === params.targetId)}
      />
    </Stack>
  );
}

function DependencyTable({ title, rows }: Readonly<{ title: string; rows: TargetDependency[] }>) {
  if (!rows.length) return null;
  return (
    <Stack gap="sm">
      <SectionHeader title={title} />
      <Paper className="technical-data-table" withBorder>
        <Table.ScrollContainer minWidth={660}>
          <Table horizontalSpacing="md" verticalSpacing="sm">
            <Table.Thead>
              <Table.Tr>
                <Table.Th>Producer</Table.Th>
                <Table.Th>Requirement</Table.Th>
                <Table.Th>Consumer</Table.Th>
                <Table.Th>Status</Table.Th>
                <Table.Th>Upstream Run</Table.Th>
                <Table.Th>Last successful consumer</Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {rows.map((item) => (
                <Table.Tr
                  key={[item.consumerId, item.action, item.producerId, item.input].join("/")}
                >
                  <Table.Td>
                    <Anchor
                      component={Link}
                      size="sm"
                      to={`/targets/${item.producerId}/dependencies`}
                    >
                      {item.producer}
                    </Anchor>
                    {item.producerAction && (
                      <Text c="dimmed" size="xs">
                        {item.producerAction}
                      </Text>
                    )}
                  </Table.Td>
                  <Table.Td>
                    {item.input ? (
                      <>
                        <Code style={{ overflowWrap: "anywhere" }}>{item.key ?? item.file}</Code>
                        <Text size="xs" c="dimmed">
                          Input {item.input}
                        </Text>
                      </>
                    ) : (
                      "Successful Run"
                    )}
                  </Table.Td>
                  <Table.Td>
                    <Anchor
                      component={Link}
                      size="sm"
                      to={`/targets/${item.consumerId}/dependencies`}
                    >
                      {item.consumer}
                    </Anchor>
                    <Text c="dimmed" size="xs">
                      {item.action}
                    </Text>
                  </Table.Td>
                  <Table.Td>
                    <Badge color={statusColors[item.status]} variant="light">
                      {item.status}
                    </Badge>
                  </Table.Td>
                  <Table.Td>
                    <RunLink id={item.producerRunId} />
                  </Table.Td>
                  <Table.Td>
                    <RunLink id={item.consumerRunId} />
                  </Table.Td>
                </Table.Tr>
              ))}
            </Table.Tbody>
          </Table>
        </Table.ScrollContainer>
      </Paper>
    </Stack>
  );
}

function RunLink({ id }: Readonly<{ id: string | undefined }>) {
  return id ? (
    <Anchor component={Link} size="sm" to={`/runs/${id}`}>
      {shortIdentifier(id)}
    </Anchor>
  ) : (
    "—"
  );
}
