package catalog

import (
	"maps"
	"slices"
)

// EffectiveAction is an action with its target-level execution defaults
// applied. Maps and slices are copied so callers can safely freeze or modify a
// resolved action without changing the loaded catalog.
type EffectiveAction struct {
	Name             string
	Title            string
	Description      string
	DocumentationURL string
	Intent           ActionIntent
	Phases           *ActionPhases `json:",omitempty"`
	Command          []string
	Runtime          string
	Placement        string
	Credentials      map[string]string
	Timeout          string
	Resources        ResourceRequirements
	Parameters       map[string]Parameter
	Outputs          *ActionOutputs `json:",omitempty"`
	Artifacts        map[string]Artifact
	Inputs           map[string]Input
	DependsOn        []ActionDependency `json:",omitempty"`
	Triggers         []Trigger
	Gates            []string
}

func (a EffectiveAction) OutputArtifacts() map[string]Artifact {
	return a.WithTargetOutputs(outputArtifacts(a.Artifacts, a.Phases))
}

// WithTargetOutputs includes the output set alongside the files of the final execution.
func (a EffectiveAction) WithTargetOutputs(artifacts map[string]Artifact) map[string]Artifact {
	if a.Outputs == nil {
		return artifacts
	}
	result := make(map[string]Artifact, len(artifacts)+1)
	maps.Copy(result, artifacts)
	result[TargetOutputsArtifact] = a.Outputs.Artifact()
	return result
}

func (t Target) EffectiveAction(name string) (EffectiveAction, bool) {
	action, found := t.Spec.Actions[name]
	if !found {
		return EffectiveAction{}, false
	}

	runtimeName := action.Runtime
	if runtimeName == "" {
		runtimeName = t.Spec.Runtime
	}

	placementName := action.Placement
	if placementName == "" {
		placementName = t.Spec.Placement
	}

	timeout := action.Timeout
	if timeout == "" {
		timeout = t.Spec.Timeout
	}

	credentials := maps.Clone(t.Spec.Credentials)
	if credentials == nil && action.Credentials != nil {
		credentials = make(map[string]string, len(action.Credentials))
	}
	maps.Copy(credentials, action.Credentials)

	var outputs *ActionOutputs
	if action.Outputs != nil {
		outputs = &ActionOutputs{Path: action.Outputs.Artifact().Path}
	}

	return EffectiveAction{
		Name:             name,
		Title:            action.Title,
		Description:      action.Description,
		DocumentationURL: action.DocumentationURL,
		Intent:           action.Intent,
		Phases:           resolveActionPhases(action.Phases),
		Command:          append([]string(nil), action.Command...),
		Runtime:          runtimeName,
		Placement:        placementName,
		Credentials:      credentials,
		Timeout:          timeout,
		Resources:        MergeResources(t.Spec.Resources, action.Resources),
		Parameters:       cloneParameters(action.Parameters),
		Outputs:          outputs,
		Artifacts:        resolveArtifacts(action.Artifacts),
		Inputs:           resolveInputs(t.Metadata.Name, action.Inputs),
		DependsOn:        slices.Clone(action.DependsOn),
		Triggers:         cloneTriggers(action.Triggers),
		Gates:            append([]string(nil), action.Gates...),
	}, true
}

func cloneTriggers(input []Trigger) []Trigger {
	if input == nil {
		return nil
	}

	cloned := make([]Trigger, len(input))
	for index, trigger := range input {
		cloned[index] = trigger
		cloned[index].Parameters = maps.Clone(trigger.Parameters)
		if trigger.Git != nil {
			git := *trigger.Git
			cloned[index].Git = &git
		}
		if d := trigger.Dependency; d != nil {
			cloned[index].Dependency = &DependencyTrigger{Inputs: slices.Clone(d.Inputs), Targets: slices.Clone(d.Targets), Always: d.Always}
		}
		if trigger.Schedule != nil {
			schedule := *trigger.Schedule
			cloned[index].Schedule = &schedule
		}
	}

	return cloned
}

func cloneParameters(input map[string]Parameter) map[string]Parameter {
	if input == nil {
		return nil
	}

	cloned := make(map[string]Parameter, len(input))
	for name, parameter := range input {
		parameter.Values = append([]string(nil), parameter.Values...)
		if parameter.Argument != nil {
			argument := *parameter.Argument
			parameter.Argument = &argument
		}
		cloned[name] = parameter
	}

	return cloned
}

func (a Artifact) withDefaultPath(name string) Artifact {
	if a.Path == "" {
		a.Path = "/slipramp/artifacts/" + name
	}
	return a
}

func resolveArtifacts(artifacts map[string]Artifact) map[string]Artifact {
	resolved := maps.Clone(artifacts)
	for name, artifact := range resolved {
		resolved[name] = artifact.withDefaultPath(name)
	}
	return resolved
}

func inputMountPath(name, path string) string {
	if path == "" {
		return "/slipramp/inputs/" + name
	}
	return path
}

func resolveInputs(targetName string, input map[string]Input) map[string]Input {
	if input == nil {
		return nil
	}

	cloned := make(map[string]Input, len(input))
	for name, item := range input {
		item.MountPath = inputMountPath(name, item.MountPath)
		if item.TargetOutput != nil {
			ref := item.Producer(targetName, name)
			item.TargetOutput = &ref
		}
		if item.Artifact != nil {
			ref := *item.Artifact
			if ref.Compatibility == "" {
				ref.Compatibility = ArtifactCompatibilityExactCatalogRevision
			}
			item.Artifact = &ref
		}
		cloned[name] = item
	}

	return cloned
}

func resolveActionPhases(phases *ActionPhases) *ActionPhases {
	if phases == nil {
		return nil
	}
	result := *phases
	result.Plan.Command = slices.Clone(phases.Plan.Command)
	result.Plan.Artifacts = resolveArtifacts(phases.Plan.Artifacts)
	result.Apply.Command = slices.Clone(phases.Apply.Command)
	result.Apply.Inputs = maps.Clone(phases.Apply.Inputs)
	for name, input := range result.Apply.Inputs {
		input.MountPath = inputMountPath(name, input.MountPath)
		result.Apply.Inputs[name] = input
	}
	return &result
}
