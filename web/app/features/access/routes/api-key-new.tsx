import { Alert, Button, Group, Paper, SimpleGrid, Stack, TextInput, Title } from "@mantine/core";
import { useState } from "react";
import { data, Form, Link, useNavigation } from "react-router";

import { createServerAPIClient } from "~/api/client.server";
import { createApiKey, createPrincipalApiKey, getPrincipal } from "~/api/generated";
import { APIKeyScopeFields, APIKeyToken } from "~/features/access/access";
import { apiKeyCreateBody } from "~/features/access/api-key-form";
import { getProductPrincipal } from "~/features/auth/product-authentication.server";
import { problemDetail } from "~/shared/form-data";
import { PageHeader } from "~/shared/page";
import { PageBackLink } from "~/shared/page-back-link";
import { pageTitle } from "~/shared/page-title";

import type { Route } from "./+types/api-key-new";

export function meta() {
  return [{ title: pageTitle("New API key") }];
}

export async function loader({ context, params, request }: Route.LoaderArgs) {
  const currentPrincipal = await getProductPrincipal(context);
  if (!params.principalId) return { owner: currentPrincipal };

  if (currentPrincipal?.role !== "admin") {
    return data({ error: "Only administrators can create service account keys." }, { status: 403 });
  }

  const result = await getPrincipal({
    client: createServerAPIClient(request, context),
    path: { principalId: params.principalId },
  });
  if (!result.data) {
    return data(
      { error: problemDetail(result.error, "The Principal could not be loaded.") },
      { status: result.response?.status ?? 502 },
    );
  }
  if (result.data.kind !== "service-account") {
    return data({ error: "Users must create their own personal API keys." }, { status: 403 });
  }

  return { owner: result.data };
}

export async function action({ context, params, request }: Route.ActionArgs) {
  const body = apiKeyCreateBody(await request.formData());
  const client = createServerAPIClient(request, context);
  const result = params.principalId
    ? await createPrincipalApiKey({ body, client, path: { principalId: params.principalId } })
    : await createApiKey({ body, client });

  return result.data
    ? { name: result.data.name, token: result.data.token }
    : { error: problemDetail(result.error, "The API key could not be created.") };
}

export default function NewAPIKey({ actionData, loaderData, params }: Route.ComponentProps) {
  const navigation = useNavigation();
  const submitting = navigation.formMethod === "POST";
  const [scopes, setScopes] = useState<string[]>([]);
  const backTo = params.principalId ? `/principals/${params.principalId}` : "/access";
  const back = (
    <PageBackLink
      label={params.principalId ? "Back to principal" : "Back to API keys"}
      to={backTo}
    />
  );

  if (actionData?.token) {
    return (
      <Stack gap="lg">
        <PageHeader back={back} description={actionData.name} title="API key created" />
        <Paper maw={900} p="lg" withBorder>
          <APIKeyToken token={actionData.token} />
        </Paper>
      </Stack>
    );
  }

  if ("error" in loaderData) {
    return (
      <Stack gap="md">
        {back}
        <Alert color="red" title="Cannot create API key">
          {loaderData.error}
        </Alert>
      </Stack>
    );
  }

  return (
    <Stack gap="lg">
      <PageHeader
        back={back}
        description={
          params.principalId
            ? `Service account key for ${loaderData.owner?.displayName}`
            : `Personal key for ${loaderData.owner?.displayName}`
        }
        title="New API key"
      />
      <Paper maw={900} p="lg" withBorder>
        <Form method="post">
          <Stack gap="lg">
            {actionData?.error ? (
              <Alert color="red" title="API key creation failed">
                {actionData.error}
              </Alert>
            ) : null}
            <SimpleGrid cols={{ base: 1, sm: 2 }}>
              <TextInput label="Key name" maxLength={200} name="name" required />
              <TextInput
                label="Expires at (optional)"
                name="expiresAt"
                placeholder="2027-01-01T00:00:00Z"
              />
            </SimpleGrid>
            <Stack gap="xs">
              <Title order={2}>Scopes</Title>
              <APIKeyScopeFields disabled={submitting} onChange={setScopes} value={scopes} />
            </Stack>
            <Group justify="flex-end">
              <Button component={Link} to={backTo} variant="default">
                Cancel
              </Button>
              <Button disabled={scopes.length === 0} loading={submitting} type="submit">
                Create API key
              </Button>
            </Group>
          </Stack>
        </Form>
      </Paper>
    </Stack>
  );
}
