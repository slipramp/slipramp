import { Alert, Paper, Stack } from "@mantine/core";
import { redirect, replace } from "react-router";

import {
  apiKeyCreateBody,
  normalizeRevokedAPIKeyFilter,
  showRevokedAPIKeys,
} from "~/features/access/api-key-form";
import type { AccessActionResult } from "~/features/access/api-key-form.server";
import { createServerAPIClient } from "~/api/client.server";
import { createApiKey, listApiKeys } from "~/api/generated";
import {
  APIKeyForm,
  APIKeyRevokedFilter,
  APIKeyTable,
  CreatedToken,
} from "~/features/access/access";
import { useActionSuccessToast } from "~/shared/action-notifications";
import { PageHeader, SectionHeader } from "~/shared/page";
import { ListPagination } from "~/shared/list-controls";
import { formValue, problemDetail } from "~/shared/form-data";
import { pageTitle } from "~/shared/page-title";
import { pageFromSearchParam } from "~/shared/search-params";

import type { Route } from "./+types/access";

const pageSize = 25;

export function meta() {
  return [{ title: pageTitle("Personal API keys") }];
}

export async function loader({ context, request }: Route.LoaderArgs) {
  const url = new URL(request.url);
  if (normalizeRevokedAPIKeyFilter(url.searchParams))
    return replace(`${url.pathname}${url.search}`);

  const page = pageFromSearchParam(url.searchParams.get("page"), pageSize);
  const client = createServerAPIClient(request, context);
  const apiKeysResult = await listApiKeys({
    client,
    query: {
      includeRevoked: showRevokedAPIKeys(url.searchParams) || undefined,
      limit: pageSize,
      offset: (page - 1) * pageSize,
    },
  });

  if (apiKeysResult.data) {
    const lastPage = Math.max(1, Math.ceil(apiKeysResult.data.total / pageSize));
    if (page > lastPage) {
      if (lastPage === 1) url.searchParams.delete("page");
      else url.searchParams.set("page", String(lastPage));
      return redirect(`${url.pathname}${url.search}`);
    }
  }

  return {
    apiKeys: apiKeysResult.data?.items ?? [],
    apiKeysAvailable: apiKeysResult.data !== undefined,
    loadedAt: Date.now(),
    page,
    total: apiKeysResult.data?.total ?? 0,
  };
}

export async function action({ context, request }: Route.ActionArgs): Promise<AccessActionResult> {
  const formData = await request.formData();
  const client = createServerAPIClient(request, context);

  switch (formValue(formData, "intent")) {
    case "create-api-key": {
      const result = await createApiKey({ body: apiKeyCreateBody(formData), client });
      return result.data
        ? { token: result.data.token }
        : { error: problemDetail(result.error, "The API key could not be created.") };
    }
    default:
      return { error: "The requested access operation is not supported." };
  }
}

export default function PersonalAccess({ actionData, loaderData }: Route.ComponentProps) {
  useActionSuccessToast(
    actionData,
    "Access updated",
    actionData?.message ?? (actionData?.token ? "The API key was created." : undefined),
  );

  return (
    <Stack gap="lg">
      <PageHeader
        description="Credentials for scripts and tools acting as your user."
        title="Personal API keys"
      />

      {actionData?.error ? (
        <Alert color="red" title="Access change failed">
          {actionData.error}
        </Alert>
      ) : null}
      {actionData?.token ? <CreatedToken token={actionData.token} /> : null}

      <Stack gap="lg">
        <SectionHeader actions={<APIKeyRevokedFilter />} title="Your keys" />
        <Paper p="md" withBorder>
          <APIKeyForm intent="create-api-key" />
        </Paper>
        <APIKeyTable
          apiKeys={loaderData.apiKeys}
          available={loaderData.apiKeysAvailable}
          loadedAt={loaderData.loadedAt}
        />
        {loaderData.apiKeysAvailable && loaderData.total > 0 ? (
          <ListPagination
            itemCount={loaderData.apiKeys.length}
            noun="API keys"
            page={loaderData.page}
            pageSize={pageSize}
            total={loaderData.total}
          />
        ) : null}
      </Stack>
    </Stack>
  );
}
