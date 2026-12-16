import type { ShouldRevalidateFunctionArgs } from "react-router";

import type { ApiKey, ApiKeyCreate, ApiKeyScope } from "~/api/generated";

export const rotateParam = "rotate";
const showRevokedParam = "showRevoked";

export const apiKeyScopeGroups: {
  label: string;
  scopes: { label: string; value: ApiKeyScope }[];
}[] = [
  {
    label: "General",
    scopes: [
      { label: "Read product state", value: "slipramp:read" },
      { label: "Acknowledge Inbox problems", value: "slipramp:inbox:write" },
    ],
  },
  {
    label: "Runs",
    scopes: [
      { label: "Create and cancel Runs", value: "slipramp:runs:write" },
      { label: "Decide Run reviews", value: "slipramp:runs:review" },
    ],
  },
  {
    label: "Promotions",
    scopes: [
      { label: "Submit Kargo Promotions", value: "slipramp:promotions:submit" },
      { label: "Decide Promotions and change policy", value: "slipramp:promotions:write" },
    ],
  },
  {
    label: "Gates",
    scopes: [
      { label: "Manage Server gate locks and windows", value: "slipramp:gates:manage" },
      { label: "Override Run gates", value: "slipramp:runs:override-gates" },
      { label: "Override Promotion gates", value: "slipramp:promotions:override-gates" },
    ],
  },
  {
    label: "Administration",
    scopes: [{ label: "Administrator", value: "slipramp:admin" }],
  },
];

export const apiKeyScopeOptions = apiKeyScopeGroups.flatMap((group) => group.scopes);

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

export function retiringAPIKeyToken(apiKey: ApiKey, loadedAt: number) {
  const previous = apiKey.previousToken;
  return previous && !apiKey.revokedAt && Date.parse(previous.retiresAt) > loadedAt
    ? previous
    : undefined;
}

export function apiKeyRotationIsOpen(params: URLSearchParams) {
  const values = params.getAll(rotateParam);
  return values.length === 1 && values[0] === "1";
}

export function updateAPIKeyRotation(params: URLSearchParams, open: boolean) {
  const next = new URLSearchParams(params);
  if (open) next.set(rotateParam, "1");
  else next.delete(rotateParam);
  return next;
}

export function shouldRevalidateAPIKeyRotation({
  currentUrl,
  defaultShouldRevalidate,
  formMethod,
  nextUrl,
}: ShouldRevalidateFunctionArgs) {
  if (
    formMethod ||
    currentUrl.pathname !== nextUrl.pathname ||
    !nextUrl.pathname.startsWith("/access/")
  ) {
    return defaultShouldRevalidate;
  }

  const nextParams = nextUrl.searchParams;
  if (nextParams.has(rotateParam) && !apiKeyRotationIsOpen(nextParams)) return true;

  const rotationChanged =
    currentUrl.search !== nextUrl.search &&
    updateAPIKeyRotation(currentUrl.searchParams, false).toString() ===
      updateAPIKeyRotation(nextParams, false).toString();

  return rotationChanged ? false : defaultShouldRevalidate;
}

export function showRevokedAPIKeys(params: URLSearchParams) {
  const values = params.getAll(showRevokedParam);
  return values.length === 1 && values[0] === "1";
}

export function normalizeRevokedAPIKeyFilter(params: URLSearchParams) {
  if (showRevokedAPIKeys(params) || !params.has(showRevokedParam)) return false;

  params.delete(showRevokedParam);
  return true;
}

export function updateRevokedAPIKeyFilter(params: URLSearchParams, checked: boolean) {
  const next = new URLSearchParams(params);
  next.delete("page");
  if (checked) next.set(showRevokedParam, "1");
  else next.delete(showRevokedParam);
  return next;
}

function formValue(formData: FormData, name: string) {
  const value = formData.get(name);

  return typeof value === "string" ? value.trim() : "";
}
