import type { RouterContextProvider } from "react-router";

import { createServerAPIClient } from "~/api/client.server";
import { updatePromotionStagePolicy } from "~/api/generated";
import { submitPromotionCreation } from "~/features/promotions/promotion-creation.server";
import { readStagePolicyUpdate } from "~/features/promotions/promotion-policy";
import { formValue, problemDetail } from "~/shared/form-data";

export async function submitPromotionProjectAction(
  request: Request,
  context: Pick<RouterContextProvider, "get">,
  submittedForm?: FormData,
) {
  const formData = submittedForm ?? (await request.formData());
  if (formData.has("mode")) return submitPromotionCreation(request, context, formData);

  const stageId = formValue(formData, "stageId");
  const body = readStagePolicyUpdate(formData);
  if ("error" in body) return body;

  const result = await updatePromotionStagePolicy({
    body,
    client: createServerAPIClient(request, context),
    path: { stageId },
  });

  return result.data
    ? { policy: result.data }
    : { error: problemDetail(result.error, "The Stage policy could not be updated.") };
}
