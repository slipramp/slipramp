import {
  Anchor,
  Badge,
  Button,
  Checkbox,
  Code,
  CopyButton,
  Divider,
  Flex,
  Group,
  NativeSelect,
  Paper,
  SimpleGrid,
  Stack,
  Switch,
  Table,
  Text,
  TextInput,
} from "@mantine/core";
import { IconPlus } from "@tabler/icons-react";
import { Fragment } from "react";
import { Form, Link, useNavigation, useSearchParams } from "react-router";

import {
  apiKeyIsActive,
  apiKeyScopeGroups,
  apiKeyScopeOptions,
  showRevokedAPIKeys,
  updateRevokedAPIKeyFilter,
} from "~/features/access/api-key-form";
import type { ApiKey, ApiKeyScope } from "~/api/generated";
import { RelativeTime } from "~/shared/display-values";

export function APIKeyToken({ token }: Readonly<{ token: string }>) {
  return (
    <Stack gap="xs">
      <Text fw={600}>Copy this API key now</Text>
      <Text c="dimmed" size="sm">
        This is the only time Slipramp will display the complete token.
      </Text>
      <Code block style={{ overflowWrap: "anywhere" }}>
        {token}
      </Code>
      <Group justify="flex-end">
        <CopyButton value={token}>
          {({ copied, copy }) => (
            <Button onClick={copy} size="compact-sm" variant="light">
              {copied ? "Copied" : "Copy token"}
            </Button>
          )}
        </CopyButton>
      </Group>
    </Stack>
  );
}

export function APIKeyListActions({ createTo }: Readonly<{ createTo?: string }>) {
  const [params, setParams] = useSearchParams();

  return (
    <Group>
      <Switch
        checked={showRevokedAPIKeys(params)}
        label="Show revoked"
        onChange={(event) => {
          setParams(updateRevokedAPIKeyFilter(params, event.currentTarget.checked), {
            preventScrollReset: true,
            replace: true,
          });
        }}
      />
      {createTo ? (
        <Button component={Link} leftSection={<IconPlus size={17} />} to={createTo}>
          New API key
        </Button>
      ) : null}
    </Group>
  );
}

export function APIKeyTable({
  apiKeys,
  available = true,
  loadedAt,
}: Readonly<{
  apiKeys: ApiKey[];
  available?: boolean;
  loadedAt: number;
}>) {
  if (!available) {
    return <Text c="dimmed">API keys are unavailable while the API is disconnected.</Text>;
  }
  if (apiKeys.length === 0) {
    return <Text c="dimmed">No API keys to show.</Text>;
  }

  return (
    <Paper style={{ overflow: "hidden" }} withBorder>
      <Table verticalSpacing="sm">
        <Table.Thead>
          <Table.Tr>
            <Table.Th>Name</Table.Th>
            <Table.Th>Current token last used</Table.Th>
            <Table.Th miw={104}>Status</Table.Th>
          </Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {apiKeys.map((apiKey) => (
            <Table.Tr key={apiKey.id}>
              <Table.Td>
                <Anchor
                  component={Link}
                  fw={600}
                  style={{ overflowWrap: "anywhere" }}
                  to={`/access/${apiKey.id}`}
                >
                  {apiKey.name}
                </Anchor>
              </Table.Td>
              <Table.Td>
                {apiKey.lastUsedAt ? (
                  <RelativeTime c="dimmed" size="sm" value={apiKey.lastUsedAt} />
                ) : (
                  <Text c="dimmed" size="sm">
                    Never
                  </Text>
                )}
              </Table.Td>
              <Table.Td>
                <CredentialStatus apiKey={apiKey} loadedAt={loadedAt} />
              </Table.Td>
            </Table.Tr>
          ))}
        </Table.Tbody>
      </Table>
    </Paper>
  );
}

export function APIKeyScopeBadges({ scopes }: Readonly<{ scopes: ApiKeyScope[] }>) {
  return (
    <Group gap={4}>
      {scopes.map((scope) => (
        <Badge key={scope} size="sm" variant="light">
          {apiKeyScopeOptions.find((option) => option.value === scope)?.label ?? scope}
        </Badge>
      ))}
    </Group>
  );
}

export function APIKeyScopeFields({
  disabled,
  onChange,
  value,
}: Readonly<{
  disabled: boolean;
  onChange: (scopes: string[]) => void;
  value: string[];
}>) {
  return (
    <Checkbox.Group aria-label="Scopes" disabled={disabled} onChange={onChange} value={value}>
      <Stack gap="sm">
        <Text c="dimmed" size="sm">
          Select at least one scope. The key can only use permissions its owner has.
        </Text>
        {apiKeyScopeGroups.map((group) => (
          <Fragment key={group.label}>
            <Divider />
            <Flex
              aria-label={group.label}
              bd={0}
              component="fieldset"
              direction={{ base: "column", xs: "row" }}
              gap="xs"
              m={0}
              miw={0}
              p={0}
            >
              <Text fw={650} size="sm" w={{ xs: 160 }}>
                {group.label}
              </Text>
              <Stack gap="xs">
                {group.scopes.map((scope) => (
                  <Checkbox
                    key={scope.value}
                    label={scope.label}
                    name="scopes"
                    value={scope.value}
                  />
                ))}
              </Stack>
            </Flex>
          </Fragment>
        ))}
      </Stack>
    </Checkbox.Group>
  );
}

export function ServiceAccountForm() {
  const navigation = useNavigation();
  const isSubmitting =
    navigation.state === "submitting" &&
    navigation.formData?.get("intent") === "create-service-account";

  return (
    <Form method="post">
      <input name="intent" type="hidden" value="create-service-account" />
      <Stack gap="sm">
        <SimpleGrid cols={{ base: 1, sm: 2 }}>
          <TextInput label="Display name" maxLength={200} name="displayName" required />
          <NativeSelect
            data={[
              { label: "Viewer", value: "viewer" },
              { label: "Operator", value: "operator" },
              { label: "Administrator", value: "admin" },
            ]}
            defaultValue="operator"
            label="Role"
            name="role"
          />
        </SimpleGrid>
        <Group justify="flex-end">
          <Button loading={isSubmitting} type="submit">
            Create service account
          </Button>
        </Group>
      </Stack>
    </Form>
  );
}

export function CredentialStatus({
  apiKey,
  loadedAt,
}: Readonly<{ apiKey: ApiKey; loadedAt: number }>) {
  if (apiKey.revokedAt) {
    return (
      <Badge color="red" variant="light">
        Revoked
      </Badge>
    );
  }
  if (!apiKeyIsActive(apiKey, loadedAt)) {
    return (
      <Badge color="orange" variant="light">
        Expired
      </Badge>
    );
  }

  return (
    <Badge color="green" variant="light">
      Active
    </Badge>
  );
}
