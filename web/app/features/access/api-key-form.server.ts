import { data } from "react-router";

import { retirePreviousApiKeyToken, rotateApiKey, updateApiKeyScopes } from "~/api/generated";
import type { Client } from "~/api/generated/client";
import { apiKeyScopesFromForm } from "~/features/access/api-key-form";
import { formValue, problemDetail } from "~/shared/form-data";

export type AccessActionData = { error?: string; message?: string; token?: string };

export type AccessActionResult = AccessActionData | ReturnType<typeof data<AccessActionData>>;

export async function saveAPIKeyScopes(
  client: Client,
  apiKeyId: string,
  formData: FormData,
): Promise<AccessActionResult> {
  const result = await updateApiKeyScopes({
    body: { scopes: apiKeyScopesFromForm(formData) },
    client,
    path: { apiKeyId },
  });
  if (result.data) return { message: "API key scopes updated." };

  return data<AccessActionData>(
    { error: problemDetail(result.error, "The API key scopes could not be updated.") },
    { status: result.response?.status ?? 502 },
  );
}

export async function rotateAPIKeyToken(
  client: Client,
  apiKeyId: string,
  formData: FormData,
): Promise<AccessActionResult> {
  const result = await rotateApiKey({
    body: {
      expiresAt: formValue(formData, "expiresAt") || undefined,
      immediate: formValue(formData, "immediate") === "true",
      tokenPrefix: formValue(formData, "tokenPrefix"),
    },
    client,
    path: { apiKeyId },
  });
  if (result.data) return { message: "The API key token was rotated.", token: result.data.token };

  return data<AccessActionData>(
    { error: problemDetail(result.error, "The API key token could not be rotated.") },
    { status: result.response?.status ?? 502 },
  );
}

export async function retirePreviousToken(
  client: Client,
  apiKeyId: string,
  formData: FormData,
): Promise<AccessActionResult> {
  const result = await retirePreviousApiKeyToken({
    client,
    path: { apiKeyId },
    query: { tokenPrefix: formValue(formData, "tokenPrefix") },
  });
  return result.response?.status === 204
    ? { message: "The previous token was retired." }
    : { error: problemDetail(result.error, "The previous token could not be retired.") };
}
