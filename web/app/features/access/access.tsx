import {
  Anchor,
  Badge,
  Button,
  Checkbox,
  Code,
  CopyButton,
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
import type { CSSProperties } from "react";
import { Form, Link, useNavigation, useSearchParams } from "react-router";

import {
  apiKeyIsActive,
  apiKeyScopeOptions,
  showRevokedAPIKeys,
  updateRevokedAPIKeyFilter,
} from "~/features/access/api-key-form";
import type { ApiKey, ApiKeyScope } from "~/api/generated";
import { RelativeTime } from "~/shared/display-values";

export function CreatedToken({ token }: Readonly<{ token: string }>) {
  return (
    <Paper p="md" withBorder>
      <APIKeyToken token={token} />
    </Paper>
  );
}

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

export function APIKeyForm({
  intent,
  principalId,
}: Readonly<{
  intent: "create-api-key" | "create-principal-api-key";
  principalId?: string;
}>) {
  const navigation = useNavigation();
  const isSubmitting =
    navigation.state === "submitting" &&
    navigation.formData?.get("intent") === intent &&
    (principalId === undefined || navigation.formData.get("principalId") === principalId);

  return (
    <Form method="post">
      <Stack gap="sm">
        <input name="intent" type="hidden" value={intent} />
        {principalId ? <input name="principalId" type="hidden" value={principalId} /> : null}
        <SimpleGrid cols={{ base: 1, sm: 2 }}>
          <TextInput label="Key name" maxLength={200} name="name" required />
          <TextInput
            label="Expires at (optional)"
            name="expiresAt"
            placeholder="2027-01-01T00:00:00Z"
          />
        </SimpleGrid>
        <Group align="flex-end" gap="lg" justify="space-between" wrap="wrap">
          <APIKeyScopeFields style={{ flex: "1 1 720px" }} />
          <Button loading={isSubmitting} type="submit">
            Create API key
          </Button>
        </Group>
      </Stack>
    </Form>
  );
}

export function APIKeyRevokedFilter() {
  const [params, setParams] = useSearchParams();

  return (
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
    <Table.ScrollContainer minWidth={620} type="native">
      <Table verticalSpacing="sm">
        <Table.Thead>
          <Table.Tr>
            <Table.Th>Name</Table.Th>
            <Table.Th>Scopes</Table.Th>
            <Table.Th>Current token last used</Table.Th>
            <Table.Th>Status</Table.Th>
          </Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {apiKeys.map((apiKey) => (
            <Table.Tr key={apiKey.id}>
              <Table.Td>
                <Anchor component={Link} fw={600} to={`/access/${apiKey.id}`}>
                  {apiKey.name}
                </Anchor>
              </Table.Td>
              <Table.Td>
                <APIKeyScopeBadges scopes={apiKey.scopes} />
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
    </Table.ScrollContainer>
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
  showLabel = true,
  style,
  value,
}: Readonly<{
  disabled?: boolean;
  onChange?: (scopes: string[]) => void;
  showLabel?: boolean;
  style?: CSSProperties;
  value?: string[];
}>) {
  return (
    <Checkbox.Group
      aria-label={showLabel ? undefined : "Scopes"}
      disabled={disabled}
      label={showLabel ? "Scopes" : undefined}
      onChange={onChange}
      style={style}
      value={value}
      withAsterisk={showLabel}
    >
      <Group mt="xs">
        {apiKeyScopeOptions.map((scope) => (
          <Checkbox key={scope.value} label={scope.label} name="scopes" value={scope.value} />
        ))}
      </Group>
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
