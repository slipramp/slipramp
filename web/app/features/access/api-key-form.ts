import type { ShouldRevalidateFunctionArgs } from "react-router";

import type { ApiKey, ApiKeyCreate, ApiKeyScope } from "~/api/generated";

export const editScopesParam = "editScopes";

export const apiKeyScopeOptions = [
  { label: "Read product state", value: "slipramp:read" },
  { label: "Create and cancel Runs", value: "slipramp:runs:write" },
  { label: "Decide Run reviews", value: "slipramp:runs:review" },
  { label: "Manage Server gate locks and windows", value: "slipramp:gates:manage" },
  { label: "Override Run gates", value: "slipramp:runs:override-gates" },
  { label: "Override Promotion gates", value: "slipramp:promotions:override-gates" },
  { label: "Acknowledge Inbox problems", value: "slipramp:inbox:write" },
  { label: "Submit Kargo Promotions", value: "slipramp:promotions:submit" },
  { label: "Decide Promotions and change policy", value: "slipramp:promotions:write" },
  { label: "Administrator", value: "slipramp:admin" },
] as const satisfies ReadonlyArray<{ label: string; value: ApiKeyScope }>;

export function apiKeyCreateBody(formData: FormData): ApiKeyCreate {
  const expiresAt = formValue(formData, "expiresAt");

  return {
    expiresAt: expiresAt || undefined,
    name: formValue(formData, "name"),
    scopes: apiKeyScopesFromForm(formData),
  };
}

export function apiKeyScopesFromForm(formData: FormData): ApiKeyScope[] {
  return formData
    .getAll("scopes")
    .flatMap((value) => (typeof value === "string" ? value.split(",") : []))
    .filter((value): value is ApiKeyScope =>
      apiKeyScopeOptions.some((scope) => scope.value === value),
    );
}

export function apiKeyIsActive(apiKey: ApiKey, loadedAt: number) {
  return !apiKey.revokedAt && (!apiKey.expiresAt || Date.parse(apiKey.expiresAt) > loadedAt);
}

export function apiKeyForScopeEditing(
  params: URLSearchParams,
  apiKeys: ApiKey[],
  loadedAt: number,
) {
  const selection = params.getAll(editScopesParam);
  if (selection.length !== 1) return undefined;

  return apiKeys.find((apiKey) => apiKey.id === selection[0] && apiKeyIsActive(apiKey, loadedAt));
}

export function updateScopeEditSearchParams(params: URLSearchParams, apiKeyId?: string) {
  const next = new URLSearchParams(params);
  if (apiKeyId) next.set(editScopesParam, apiKeyId);
  else next.delete(editScopesParam);
  return next;
}

export function shouldRevalidateAPIKeys({
  currentUrl,
  defaultShouldRevalidate,
  formMethod,
  nextUrl,
}: ShouldRevalidateFunctionArgs) {
  const dialogNavigation =
    formMethod === undefined &&
    currentUrl.pathname === nextUrl.pathname &&
    currentUrl.search !== nextUrl.search &&
    updateScopeEditSearchParams(currentUrl.searchParams).toString() ===
      updateScopeEditSearchParams(nextUrl.searchParams).toString();

  return dialogNavigation ? false : defaultShouldRevalidate;
}

function formValue(formData: FormData, name: string) {
  const value = formData.get(name);

  return typeof value === "string" ? value.trim() : "";
}
