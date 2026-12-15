import type { Run, RunActivityFilter } from "~/api/generated";
import { gateWaitLabel } from "../gates/gate-presentation.ts";

export type RunLifecycleStage = Run["phase"] | "cancellation";

export function preparationNotice(
  run: Pick<Run, "phase" | "outcome" | "observationState" | "preparationDiagnostic">,
) {
  const diagnostic = run.preparationDiagnostic;
  if (!diagnostic) return;

  const preparing = run.phase === "preparing";
  const failed =
    run.phase === "finished" && (run.outcome === "timed-out" || run.outcome === "failed");
  if (!preparing && !failed) return;

  const title =
    preparing && run.observationState !== "unknown"
      ? "Preparation blocked"
      : "Last preparation issue";
  return { ...diagnostic, title };
}

function isAwaitingApproval(run: Pick<Run, "phase" | "review" | "schedulingState">) {
  return (
    run.phase === "queued" &&
    (run.schedulingState === "awaiting-review" ||
      (run.schedulingState === undefined && run.review.state === "pending"))
  );
}

export function lifecycleStageLabel(stage: RunLifecycleStage, run: Run) {
  if (stage === "queued" && isAwaitingApproval(run)) return "Awaiting Approval";
  return `${stage.slice(0, 1).toLocaleUpperCase()}${stage.slice(1)}`;
}

export const runActivityOptions = [
  { value: "queued", label: "Queued" },
  { value: "starting", label: "Starting" },
  { value: "running", label: "Running" },
  { value: "canceling", label: "Canceling" },
] satisfies { value: RunActivityFilter; label: string }[];

export function readRunActivityFilter(url: URL) {
  const values = url.searchParams.getAll("activity");
  const activity = runActivityOptions.find((option) => option.value === values[0])?.value;
  if (values.length === 0 || (values.length === 1 && activity)) return { activity };

  const canonical = new URL(url);
  if (activity) canonical.searchParams.set("activity", activity);
  else canonical.searchParams.delete("activity");
  canonical.searchParams.delete("page");
  return { activity, redirectTo: canonical.pathname + canonical.search };
}

export function runStatusColor(run: Run) {
  if (
    run.phase === "queued" &&
    (run.review.state === "pending" ||
      ["awaiting-review", "awaiting-gates", "cluster-unreachable", "cluster-capacity"].includes(
        run.schedulingState ?? "",
      ))
  )
    return "yellow";
  if (run.observationState === "unknown") return "yellow";

  switch (run.outcome ?? run.phase) {
    case "succeeded":
      return "green";
    case "failed":
      return "red";
    case "timed-out":
      return "orange";
    case "running":
      return "blue";
    case "preparing":
      return "cyan";
    case "assigned":
      return "indigo";
    default:
      return "gray";
  }
}

export function runStatusLabel(
  run: Pick<Run, "outcome" | "phase" | "review" | "schedulingState"> & Partial<Pick<Run, "gates">>,
) {
  if (isAwaitingApproval(run)) return "Awaiting review";
  if (run.phase === "queued") {
    switch (run.schedulingState) {
      case "awaiting-gates":
        return gateWaitLabel(run.gates?.requirements ?? []);
      case "target-busy":
        return "Target busy";
      case "cluster-unreachable":
        return "Cluster unreachable";
      case "cluster-capacity":
        return "Cluster at capacity";
      case "eligible":
        return "Eligible";
    }
  }

  return run.outcome ?? run.phase;
}
