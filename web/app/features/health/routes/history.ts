import { data } from "react-router";
import { createServerAPIClient } from "~/api/client.server";
import { getTargetHealthHistory, getPromotionStageHealthHistory } from "~/api/generated";
import { healthRange } from "../health";
import type { Route } from "./+types/history";

export const shouldRevalidate = () => false;

export async function loader({ context, request, url, params }: Route.LoaderArgs) {
  const { kind, id } = params;
  if (kind !== "target" && kind !== "stage") throw new Response(null, { status: 404 });
  const range = healthRange(url.searchParams);
  const options = {
    client: createServerAPIClient(request, context),
    signal: request.signal,
    query: { range },
  };
  const result =
    kind === "target"
      ? await getTargetHealthHistory({ ...options, path: { targetId: id } })
      : await getPromotionStageHealthHistory({ ...options, path: { stageId: id } });
  return data(
    { history: result.data, range, id, kind },
    { headers: { "Cache-Control": "private, no-store" } },
  );
}
