package run

import "github.com/slipramp/slipramp/internal/catalog"

type ExecutionKind string

const (
	ExecutionCommand ExecutionKind = "command"
	ExecutionPlan    ExecutionKind = "plan"
	ExecutionApply   ExecutionKind = "apply"
)

// ExecutionSpec contains the parts of a frozen Action that vary between Jobs.
type ExecutionSpec struct {
	Intent      catalog.ActionIntent
	Gates       []string
	Command     []string
	Artifacts   map[string]catalog.Artifact
	InputMounts map[string]string
}

func (kind ExecutionKind) Spec(action catalog.EffectiveAction) ExecutionSpec {
	if kind == ExecutionApply {
		apply := action.Phases.Apply
		mounts := make(map[string]string, len(apply.Inputs))
		for name, input := range apply.Inputs {
			mounts[name] = input.MountPath
		}
		return ExecutionSpec{
			Intent: action.Intent, Gates: action.Gates, Command: apply.Command, InputMounts: mounts,
			Artifacts: action.WithTargetOutputs(nil),
		}
	}
	mounts := make(map[string]string, len(action.Inputs))
	for name, input := range action.Inputs {
		mounts[name] = input.MountPath
	}
	if kind == ExecutionPlan {
		plan := action.Phases.Plan
		return ExecutionSpec{
			Intent: catalog.ActionIntentPreview, Command: plan.Command,
			Artifacts: plan.Artifacts, InputMounts: mounts,
		}
	}
	return ExecutionSpec{
		Intent: action.Intent, Gates: action.Gates, Command: action.Command,
		Artifacts: action.WithTargetOutputs(action.Artifacts), InputMounts: mounts,
	}
}

func (r Run) ExecutionSpec() ExecutionSpec {
	return r.ExecutionKind.Spec(r.Snapshot.Action)
}
