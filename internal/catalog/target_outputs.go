package catalog

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const TargetOutputsArtifact = "target-outputs"

type ActionOutputs struct {
	Path string `json:"path,omitempty" yaml:"path,omitempty"`
}

func (o ActionOutputs) Artifact() Artifact {
	path := o.Path
	if path == "" {
		path = "/slipramp/artifacts/outputs.json"
	}
	return Artifact{
		Path: path, MediaType: "application/json", Sensitive: true,
		Description: "Structured Target outputs",
	}
}

func (t Target) PublishesOutputs() bool {
	for _, action := range t.Spec.Actions {
		if action.Outputs != nil {
			return true
		}
	}
	return false
}

// Output keys are JSON properties, never filenames or Kubernetes resource names.
func ValidOutputKey(key string) bool {
	return key != "" && utf8.RuneCountInString(key) <= 256 && strings.TrimSpace(key) == key &&
		strings.IndexFunc(key, unicode.IsControl) < 0
}

func validateActionOutputs(action EffectiveAction) error {
	if action.Outputs == nil {
		return nil
	}
	path := action.Outputs.Artifact().Path
	if err := validateContainerPath("outputs path", path); err != nil {
		return err
	}
	artifacts := action.Artifacts
	if action.Phases != nil {
		artifacts = action.Phases.Plan.Artifacts
	}
	if _, found := artifacts[TargetOutputsArtifact]; found {
		return fmt.Errorf("artifact %q is reserved when outputs are declared", TargetOutputsArtifact)
	}
	conflicts := func(other string) bool {
		return path == other || pathWithin(path, other) || pathWithin(other, path)
	}
	if action.Phases != nil {
		for _, name := range slices.Sorted(maps.Keys(action.Phases.Apply.Inputs)) {
			if conflicts(action.Phases.Apply.Inputs[name].MountPath) {
				return fmt.Errorf("outputs path conflicts with apply input %q", name)
			}
		}
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(action.Inputs)) {
		if conflicts(action.Inputs[name].MountPath) {
			return fmt.Errorf("outputs path conflicts with input %q", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(action.Artifacts)) {
		if conflicts(action.Artifacts[name].Path) {
			return fmt.Errorf("outputs path conflicts with artifact %q", name)
		}
	}
	return nil
}
