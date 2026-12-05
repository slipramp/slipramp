import { Alert, Badge, Button, Divider, Group, Paper, Stack, Text } from "@mantine/core";
import { data, Form, replace, useNavigation, useSearchParams } from "react-router";

import { createServerAPIClient } from "~/api/client.server";
import { getApiKey, getPrincipal, revokeApiKey } from "~/api/generated";
import { APIKeyScopeBadges } from "~/features/access/access";
import {
  APIKeyRotationForm,
  APIKeyScopeEditor,
  APIKeyTokens,
} from "~/features/access/api-key-detail";
import {
  apiKeyIsActive,
  apiKeyRotationIsOpen,
  rotateParam,
  shouldRevalidateAPIKeyRotation,
  updateAPIKeyRotation,
} from "~/features/access/api-key-form";
import {
  retirePreviousToken,
  rotateAPIKeyToken,
  saveAPIKeyScopes,
  type AccessActionResult,
} from "~/features/access/api-key-form.server";
import { getProductPrincipal } from "~/features/auth/product-authentication.server";
import { useActionSuccessToast } from "~/shared/action-notifications";
import { formValue, problemDetail } from "~/shared/form-data";
import { PageBackLink } from "~/shared/page-back-link";
import { PageHeader, SectionHeader } from "~/shared/page";
import { pageTitle } from "~/shared/page-title";

import type { Route } from "./+types/api-key";

export const shouldRevalidate = shouldRevalidateAPIKeyRotation;

export function meta({ loaderData }: Route.MetaArgs) {
  return [
    { title: pageTitle(loaderData && "apiKey" in loaderData ? loaderData.apiKey.name : "API key") },
  ];
}

export async function loader({ context, params, request }: Route.LoaderArgs) {
  const client = createServerAPIClient(request, context);
  const [result, currentPrincipal] = await Promise.all([
    getApiKey({ client, path: { apiKeyId: params.apiKeyId } }),
    getProductPrincipal(context),
  ]);
  if (!result.data) {
    const status = result.response?.status ?? 502;
    return data(
      { error: problemDetail(result.error, "The API key could not be loaded.") },
      { status },
    );
  }

  const apiKey = result.data;
  const isOwner = currentPrincipal?.principalId === apiKey.principalId;
  const owner = isOwner
    ? currentPrincipal
    : (await getPrincipal({ client, path: { principalId: apiKey.principalId } })).data;
  const ownerDisabled = owner && "disabledAt" in owner && Boolean(owner.disabledAt);
  const canRotate = !apiKey.revokedAt && (isOwner || owner?.kind === "service-account");

  const url = new URL(request.url);
  if (url.searchParams.has(rotateParam) && !(canRotate && apiKeyRotationIsOpen(url.searchParams))) {
    url.searchParams.delete(rotateParam);
    return replace(`${url.pathname}${url.search}`);
  }

  return {
    apiKey,
    isOwner,
    ownerName: owner?.displayName,
    ownerDisabled,
    canRotate,
    loadedAt: Date.now(),
  };
}

export async function action({
  context,
  params,
  request,
}: Route.ActionArgs): Promise<AccessActionResult> {
  const formData = await request.formData();
  const client = createServerAPIClient(request, context);
  const { apiKeyId } = params;

  switch (formValue(formData, "intent")) {
    case "rotate-api-key-token":
      return rotateAPIKeyToken(client, apiKeyId, formData);
    case "retire-previous-api-key-token":
      return retirePreviousToken(client, apiKeyId, formData);
    case "update-api-key-scopes":
      return saveAPIKeyScopes(client, apiKeyId, formData);
    case "revoke-api-key": {
      const result = await revokeApiKey({ client, path: { apiKeyId } });
      return result.response?.status === 204
        ? { message: "The API key was revoked." }
        : { error: problemDetail(result.error, "The API key could not be revoked.") };
    }
    default:
      return { error: "The requested API key operation is not supported." };
  }
}

export default function APIKeyDetail({ actionData, loaderData }: Route.ComponentProps) {
  const [params, setParams] = useSearchParams();
  const { state, formData } = useNavigation();
  const submitting = state !== "idle" ? formData?.get("intent") : undefined;
  useActionSuccessToast(actionData, "API key updated", actionData?.message);

  if ("error" in loaderData) {
    return (
      <Stack gap="md">
        <PageBackLink label="Back to API keys" to="/access" />
        <Alert color="red" title="API key unavailable">
          {loaderData.error}
        </Alert>
      </Stack>
    );
  }

  const { apiKey, canRotate, isOwner, loadedAt, ownerDisabled, ownerName } = loaderData;
  const showRotation = canRotate && apiKeyRotationIsOpen(params);
  const backTo = isOwner ? "/access" : `/principals/${apiKey.principalId}`;
  return (
    <Stack gap="lg">
      <PageHeader
        back={
          <PageBackLink label={isOwner ? "Back to API keys" : "Back to principal"} to={backTo} />
        }
        badges={
          ownerDisabled ? (
            <Badge color="orange" variant="light">
              Principal disabled
            </Badge>
          ) : undefined
        }
        description={ownerName}
        title={apiKey.name}
      />
      {actionData?.error ? (
        <Alert color="red" title="API key update failed">
          {actionData.error}
        </Alert>
      ) : null}

      <Stack gap="sm">
        <SectionHeader
          actions={
            canRotate && !showRotation ? (
              <Button
                onClick={() =>
                  setParams(updateAPIKeyRotation(params, true), { preventScrollReset: true })
                }
              >
                Rotate token
              </Button>
            ) : undefined
          }
          title="Tokens"
        />
        <Paper p="md" withBorder>
          <Stack gap="md">
            <APIKeyTokens
              apiKey={apiKey}
              canRetire={canRotate}
              loadedAt={loadedAt}
              submitting={submitting}
            />
            {showRotation ? (
              <>
                <Divider />
                <APIKeyRotationForm
                  apiKey={apiKey}
                  key={apiKey.id}
                  loadedAt={loadedAt}
                  onClose={() =>
                    setParams(updateAPIKeyRotation(params, false), {
                      preventScrollReset: true,
                      replace: true,
                    })
                  }
                />
              </>
            ) : null}
          </Stack>
        </Paper>
      </Stack>

      <Stack gap="sm">
        <SectionHeader title="Scopes" />
        <Paper p="md" withBorder>
          {canRotate && apiKeyIsActive(apiKey, loadedAt) ? (
            <APIKeyScopeEditor
              scopes={apiKey.scopes}
              key={apiKey.scopes.join(",")}
              submitting={submitting === "update-api-key-scopes"}
            />
          ) : (
            <APIKeyScopeBadges scopes={apiKey.scopes} />
          )}
        </Paper>
      </Stack>

      {apiKey.revokedAt ? null : (
        <Stack gap="sm">
          <SectionHeader title="Revoke key" />
          <Paper p="md" withBorder>
            <Form method="post" preventScrollReset>
              <input name="intent" type="hidden" value="revoke-api-key" />
              <Group justify="space-between">
                <Text c="dimmed" size="sm">
                  Immediately invalidate every token for this key.
                </Text>
                <Button
                  color="red"
                  loading={submitting === "revoke-api-key"}
                  type="submit"
                  variant="light"
                >
                  Revoke key
                </Button>
              </Group>
            </Form>
          </Paper>
        </Stack>
      )}
    </Stack>
  );
}
