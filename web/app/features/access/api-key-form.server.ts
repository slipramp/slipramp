import { data } from "react-router";

import { updateApiKeyScopes } from "~/api/generated";
import type { Client } from "~/api/generated/client";
import { apiKeyScopesFromForm } from "~/features/access/api-key-form";
import { formValue, problemDetail } from "~/shared/form-data";

type AccessActionData = { error?: string; message?: string; token?: string };

export type AccessActionResult = AccessActionData | ReturnType<typeof data<AccessActionData>>;

export async function saveAPIKeyScopes(
  client: Client,
  formData: FormData,
): Promise<AccessActionResult> {
  const result = await updateApiKeyScopes({
    body: { scopes: apiKeyScopesFromForm(formData) },
    client,
    path: { apiKeyId: formValue(formData, "apiKeyId") },
  });
  if (result.data) return { message: "API key scopes updated." };

  return data<AccessActionData>(
    { error: problemDetail(result.error, "The API key scopes could not be updated.") },
    { status: result.response?.status ?? 502 },
  );
}
