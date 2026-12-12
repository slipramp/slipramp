import type {
  Action,
  Artifact,
  Parameter,
  ParameterValue,
  ResourceRequirements,
  Run,
  RunArtifactConsumer,
  TargetDefinition,
  TargetOutputReference,
} from "~/api/generated";

export type ArtifactConsumerSelection = {
  artifact: Artifact;
  consumer: RunArtifactConsumer;
};

export type RunCreationActionResult = {
  error?: string;
  runId?: string;
  values?: Record<string, string>;
};

export type RunCreationURLSelection = {
  actionName: string;
  targetId: string;
};

export const runCreationSearchParamNames = {
  action: "runAction",
  target: "runTarget",
} as const;

export function targetOutputLabel(ref: TargetOutputReference) {
  return ref.key ? `${ref.target}/${ref.key}` : [ref.target, ref.action, ref.name].join("/");
}

export function actionRunPath(targetId: string, actionName: string) {
  return `/targets/${targetId}/actions/${encodeURIComponent(actionName)}/run`;
}

export function actionRunDialogDataPath(targetId: string, actionName: string) {
  return `${actionRunPath(targetId, actionName)}?display=dialog`;
}

export function runCreationURLSelection(
  searchParams: URLSearchParams,
): RunCreationURLSelection | undefined {
  const actionName = searchParams.get(runCreationSearchParamNames.action);
  const targetId = searchParams.get(runCreationSearchParamNames.target);
  return actionName && targetId ? { actionName, targetId } : undefined;
}

export function updateRunCreationSearchParams(
  searchParams: URLSearchParams,
  selection?: RunCreationURLSelection,
) {
  const next = new URLSearchParams(searchParams);
  next.delete(runCreationSearchParamNames.action);
  next.delete(runCreationSearchParamNames.target);
  if (!selection) return next;

  next.set(runCreationSearchParamNames.action, selection.actionName);
  next.set(runCreationSearchParamNames.target, selection.targetId);
  return next;
}

export function otherTargetActions(
  actions: Record<string, Action> | undefined,
  currentAction: string,
) {
  return sortedEntries(actions)
    .filter(([name]) => name !== currentAction)
    .map(([name, action]) => ({ name, title: action.title }));
}

export function applicablePlan(
  run: Pick<Run, "outcome" | "artifactConsumers">,
  artifacts: Artifact[],
): ArtifactConsumerSelection | undefined {
  if (run.outcome !== "succeeded") return undefined;
  for (const artifact of artifacts) {
    if (artifact.state !== "sealed" || artifact.retentionState !== "retained") continue;
    const consumer = run.artifactConsumers[artifact.name]?.find(
      (candidate) => candidate.action === "apply",
    );
    if (consumer) return { artifact, consumer };
  }

  return undefined;
}

export function canCancelRun(run: Pick<Run, "phase" | "cancellation">) {
  return run.phase !== "finished" && run.cancellation.state === "not-requested";
}

export function decodeActionParameters(
  formData: FormData,
  declarations: Record<string, Parameter> | undefined,
) {
  const parameters: Record<string, ParameterValue> = {};
  const values: Record<string, string> = {};

  for (const [name, declaration] of sortedEntries(declarations)) {
    const value = stringFormValue(formData, parameterFieldName(name));
    values[name] = value;

    if (value === "") {
      if (declaration.required) {
        return {
          error: `Parameter “${name}” is required.`,
          parameters,
          values,
        };
      }
      continue;
    }

    switch (declaration.type) {
      case "boolean":
        if (value !== "true" && value !== "false") {
          return {
            error: `Parameter “${name}” must be true or false.`,
            parameters,
            values,
          };
        }
        parameters[name] = value === "true";
        break;
      case "enum":
        if (!declaration.values?.includes(value)) {
          return {
            error: `Parameter “${name}” must be one of its allowed values.`,
            parameters,
            values,
          };
        }
        parameters[name] = value;
        break;
      case "number": {
        const number = Number(value);
        if (!Number.isFinite(number)) {
          return {
            error: `Parameter “${name}” must be a number.`,
            parameters,
            values,
          };
        }
        parameters[name] = number;
        break;
      }
      case "string":
        parameters[name] = value;
        break;
    }
  }

  return { error: undefined, parameters, values };
}

export function effectiveAction(target: TargetDefinition, action: Action) {
  return {
    credentials: {
      ...target.spec.credentials,
      ...action.credentials,
    },
    placement: action.placement ?? target.spec.placement,
    resources: {
      limits: {
        ...target.spec.resources?.limits,
        ...action.resources?.limits,
      },
      requests: {
        ...target.spec.resources?.requests,
        ...action.resources?.requests,
      },
    } satisfies ResourceRequirements,
    runtime: action.runtime ?? target.spec.runtime,
    timeout: action.timeout ?? target.spec.timeout,
  };
}

export function parameterDelivery(parameter: Parameter) {
  if (parameter.environment) return `Environment ${parameter.environment}`;
  if (parameter.argument?.name) return `Argument ${parameter.argument.name}`;
  if (parameter.argument) return "Positional argument";
  return "Not mapped";
}

export function parameterFieldName(name: string) {
  return `parameter:${name}`;
}

export function sortedEntries<T>(values: Record<string, T> | undefined) {
  return Object.entries(values ?? {}).toSorted(([left], [right]) => left.localeCompare(right));
}

function stringFormValue(formData: FormData, name: string) {
  const value = formData.get(name);
  return typeof value === "string" ? value : "";
}
