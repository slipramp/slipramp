import type { Artifact, Run, RunPhase } from "~/api/generated";
import type { ReportLoad } from "./run-reports";

export const runDetailSearchParamNames = {
  logQuery: "logQuery",
  output: "output",
  stage: "stage",
} as const;

export type RunDetailSearchParam =
  (typeof runDetailSearchParamNames)[keyof typeof runDetailSearchParamNames];

export function reportOutputValue(artifactId: string) {
  return `report:${artifactId}`;
}

export function runLogOutputs(execution: Run["executionKind"], artifacts: readonly Artifact[]) {
  const logs = artifacts.filter((artifact) => artifact.kind === "log");
  const value = execution === "command" ? "log" : `${execution}-log`;
  const current = {
    value,
    label: execution === "command" ? "Run log" : execution === "plan" ? "Plan log" : "Apply log",
    artifact: logs.find((artifact) => artifact.name === value),
  };
  const plan = logs.find((artifact) => artifact.name === "plan-log");
  if (execution !== "apply" || !plan)
    return { tabs: [current], latest: current, hasPreviousLog: false };

  const previous = { value: "plan-log", label: "Plan log", artifact: plan };
  const hasPreviousLog = plan.retentionState === "retained";
  return {
    tabs: [previous, current],
    latest: current.artifact?.retentionState !== "retained" && hasPreviousLog ? previous : current,
    hasPreviousLog,
  };
}

export function defaultRunOutput(
  phase: RunPhase,
  reports: readonly ReportLoad[],
  hasPreviousLog = false,
) {
  if (phase === "finished") {
    const report = reports.find((load) => load.state === "available");
    return report ? reportOutputValue(report.artifactId) : "log";
  }
  return phase === "running" || hasPreviousLog ? "log" : "details";
}

export function selectedRunDetailValue(
  searchParams: URLSearchParams,
  name: RunDetailSearchParam,
  validValues: readonly string[],
  fallback: string,
) {
  const value = searchParams.get(name);
  return value !== null && validValues.includes(value) ? value : fallback;
}

export function updateRunDetailSearchParams(
  searchParams: URLSearchParams,
  updates: Partial<Record<RunDetailSearchParam, string | undefined>>,
) {
  const next = new URLSearchParams(searchParams);
  for (const [name, value] of Object.entries(updates)) {
    if (value) next.set(name, value);
    else next.delete(name);
  }
  return next;
}
