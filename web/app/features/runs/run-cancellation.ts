import type { Problem, Run } from "~/api/generated";
import { problemDetail } from "../../shared/form-data.ts";
import { canCancelRun } from "./action-run.ts";

export function runCancellationSelection(
  runs: readonly Pick<Run, "id" | "phase" | "cancellation">[],
  checked: ReadonlySet<string>,
) {
  const eligible = new Set(runs.filter(canCancelRun).map((run) => run.id));
  const selected = new Set([...checked].filter((id) => eligible.has(id)));
  return { eligible, selected };
}

const runIDPattern = /^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i;
const cancellationBatchSize = 8;

export async function cancelSelectedRuns(
  form: FormData,
  cancel: (runId: string) => Promise<{ data?: Run; error?: Problem }>,
) {
  const ids = new Set<string>();
  for (const id of form.getAll("runId")) {
    if (typeof id !== "string" || !runIDPattern.test(id)) {
      return { error: "The selection contains an invalid Run ID." };
    }
    ids.add(id.toLowerCase());
  }
  if (form.get("intent") !== "cancel-selected" || ids.size === 0) {
    return { error: "Select at least one Run to cancel." };
  }

  // A Target overview can include the entire queue. Limit concurrent requests to the Server.
  const runIds = [...ids];
  const failures: { runId: string; message: string }[] = [];
  for (let start = 0; start < runIds.length; start += cancellationBatchSize) {
    const batch = runIds.slice(start, start + cancellationBatchSize);
    const results = await Promise.allSettled(batch.map(cancel));
    for (const [index, result] of results.entries()) {
      if (result.status === "fulfilled" && result.value.data) continue;
      const error = result.status === "fulfilled" ? result.value.error : undefined;
      failures.push({
        runId: batch[index]!,
        message: problemDetail(error, "The Run could not be canceled."),
      });
    }
  }
  return { requested: runIds.length - failures.length, failures };
}
