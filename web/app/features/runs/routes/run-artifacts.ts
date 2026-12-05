import { data } from "react-router";
import { createServerAPIClient } from "~/api/client.server";
import { listRunArtifacts } from "~/api/generated";
import type { Route } from "./+types/run-artifacts";

// Reopening the menu refreshes artifact retention independently of history polling.
export const shouldRevalidate = () => false;

export async function loader({ context, params, request }: Route.LoaderArgs) {
  const result = await listRunArtifacts({
    client: createServerAPIClient(request, context),
    path: { runId: params.runId },
    signal: request.signal,
  });
  return data(result.data?.items ?? null, {
    headers: { "Cache-Control": "private, no-store" },
    status: result.response?.status ?? 503,
  });
}
