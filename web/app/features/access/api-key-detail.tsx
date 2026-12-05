import {
  Alert,
  Badge,
  Button,
  Checkbox,
  Code,
  Group,
  Stack,
  Table,
  Text,
  TextInput,
} from "@mantine/core";
import { useState } from "react";
import { Form, useFetcher } from "react-router";

import type { ApiKey } from "~/api/generated";
import { APIKeyScopeFields, APIKeyToken, CredentialStatus } from "~/features/access/access";
import { apiKeyIsActive, retiringAPIKeyToken } from "~/features/access/api-key-form";
import type { AccessActionData } from "~/features/access/api-key-form.server";
import { RelativeTime, Timestamp } from "~/shared/display-values";

export function APIKeyTokens({
  apiKey,
  canRetire,
  loadedAt,
  submitting,
}: Readonly<{
  apiKey: ApiKey;
  canRetire: boolean;
  loadedAt: number;
  submitting: FormDataEntryValue | null | undefined;
}>) {
  const previous = retiringAPIKeyToken(apiKey, loadedAt);
  const showRetireAction = canRetire && previous;

  return (
    <Table.ScrollContainer minWidth={540} type="native">
      <Table verticalSpacing="sm">
        <Table.Thead>
          <Table.Tr>
            <Table.Th>Token prefix</Table.Th>
            <Table.Th>Status</Table.Th>
            <Table.Th>Expires / retires</Table.Th>
            <Table.Th>Last used</Table.Th>
            {showRetireAction ? <Table.Th aria-label="Token actions" /> : null}
          </Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          <Table.Tr>
            <Table.Td>
              <Code>{apiKey.tokenPrefix}</Code>
            </Table.Td>
            <Table.Td>
              <CredentialStatus apiKey={apiKey} loadedAt={loadedAt} />
            </Table.Td>
            <Table.Td>{expiry(apiKey.expiresAt)}</Table.Td>
            <Table.Td>{lastUsed(apiKey.lastUsedAt)}</Table.Td>
            {showRetireAction ? <Table.Td /> : null}
          </Table.Tr>
          {previous ? (
            <Table.Tr>
              <Table.Td>
                {previous.tokenPrefix ? (
                  <Code>{previous.tokenPrefix}</Code>
                ) : (
                  <Text c="dimmed" size="sm">
                    Unavailable
                  </Text>
                )}
              </Table.Td>
              <Table.Td>
                <Badge color="orange" variant="light">
                  Retiring
                </Badge>
              </Table.Td>
              <Table.Td>{expiry(previous.retiresAt)}</Table.Td>
              <Table.Td>
                {lastUsed(previous.lastUsedAt, previous.tokenPrefix ? "Never" : "Unknown")}
              </Table.Td>
              {showRetireAction ? (
                <Table.Td ta="right">
                  <Form method="post" preventScrollReset>
                    <input name="intent" type="hidden" value="retire-previous-api-key-token" />
                    <input name="tokenPrefix" type="hidden" value={apiKey.tokenPrefix} />
                    <Button
                      loading={submitting === "retire-previous-api-key-token"}
                      size="compact-sm"
                      type="submit"
                      variant="light"
                    >
                      Retire token
                    </Button>
                  </Form>
                </Table.Td>
              ) : null}
            </Table.Tr>
          ) : null}
        </Table.Tbody>
      </Table>
    </Table.ScrollContainer>
  );
}

function expiry(value?: string) {
  return value ? (
    <Timestamp size="sm" value={value} />
  ) : (
    <Text c="dimmed" size="sm">
      Never
    </Text>
  );
}

function lastUsed(value?: string, fallback = "Never") {
  return value ? (
    <RelativeTime size="sm" value={value} />
  ) : (
    <Text c="dimmed" size="sm">
      {fallback}
    </Text>
  );
}

export function APIKeyRotationForm({
  apiKey,
  loadedAt,
  onClose,
}: Readonly<{ apiKey: ApiKey; loadedAt: number; onClose: () => void }>) {
  const fetcher = useFetcher<AccessActionData>();
  const [immediate, setImmediate] = useState(false);
  const busy = fetcher.state !== "idle";
  const token = fetcher.data?.token;
  const previous = retiringAPIKeyToken(apiKey, loadedAt);
  const active = apiKeyIsActive(apiKey, loadedAt);

  if (token) {
    return (
      <Stack gap="md">
        <APIKeyToken token={token} />
        {previous ? (
          <Text size="sm">Update your clients, then retire the previous token above.</Text>
        ) : null}
        <Group justify="flex-end">
          <Button onClick={onClose} type="button">
            Done
          </Button>
        </Group>
      </Stack>
    );
  }

  return (
    <fetcher.Form method="post" preventScrollReset>
      <Stack gap="md">
        <input name="intent" type="hidden" value="rotate-api-key-token" />
        <input name="tokenPrefix" type="hidden" value={apiKey.tokenPrefix} />
        {!busy && fetcher.data?.error ? (
          <Alert color="red" title="Could not rotate token">
            {fetcher.data.error}
          </Alert>
        ) : null}
        <Text size="sm">
          {previous
            ? "Retire the previous token before starting another planned rotation."
            : "The previous token can keep working for up to 24 hours while you update your clients."}
        </Text>
        <TextInput
          description={
            active
              ? "Leave blank to keep the current expiry."
              : "An expired key needs a new expiry."
          }
          disabled={busy}
          label="New expiry"
          maw={400}
          name="expiresAt"
          placeholder="2027-01-01T00:00:00Z"
          required={!active}
        />
        <Checkbox
          checked={immediate}
          description="Existing tokens stop working as soon as the replacement is issued."
          disabled={busy}
          label="Invalidate existing tokens immediately"
          name="immediate"
          onChange={(event) => setImmediate(event.currentTarget.checked)}
          value="true"
        />
        <Group justify="flex-end">
          <Button disabled={busy} onClick={onClose} type="button" variant="default">
            Cancel
          </Button>
          <Button disabled={Boolean(previous) && !immediate} loading={busy} type="submit">
            Rotate token
          </Button>
        </Group>
      </Stack>
    </fetcher.Form>
  );
}

export function APIKeyScopeEditor({
  scopes,
  submitting,
}: Readonly<{ scopes: ApiKey["scopes"]; submitting: boolean }>) {
  const [draft, setDraft] = useState<string[]>(scopes);
  const changed =
    draft.length !== scopes.length ||
    draft.some((scope) => !scopes.some((saved) => saved === scope));

  return (
    <Form method="post" preventScrollReset>
      <Stack gap="sm">
        <input name="intent" type="hidden" value="update-api-key-scopes" />
        <APIKeyScopeFields
          disabled={submitting}
          onChange={setDraft}
          showLabel={false}
          value={draft}
        />
        <Group justify="flex-end">
          <Button
            disabled={!changed || draft.length === 0}
            loading={submitting}
            type="submit"
            variant="light"
          >
            Save scopes
          </Button>
        </Group>
      </Stack>
    </Form>
  );
}
