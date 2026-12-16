import { Stack } from "@mantine/core";
import { redirect, replace } from "react-router";

import { createServerAPIClient } from "~/api/client.server";
import { listApiKeys } from "~/api/generated";
import { APIKeyListActions, APIKeyTable } from "~/features/access/access";
import { normalizeRevokedAPIKeyFilter, showRevokedAPIKeys } from "~/features/access/api-key-form";
import { ListPagination } from "~/shared/list-controls";
import { PageHeader } from "~/shared/page";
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

export default function PersonalAccess({ loaderData }: Route.ComponentProps) {
  return (
    <Stack gap="lg">
      <PageHeader
        actions={<APIKeyListActions createTo="/access/new" />}
        description="Credentials for scripts and tools acting as your user."
        title="Personal API keys"
      />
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
  );
}
