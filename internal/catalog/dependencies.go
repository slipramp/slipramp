package catalog

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// ActionDependency requires a successful producer even when no value is consumed.
type ActionDependency struct {
	Target string `json:"target" yaml:"target"`
	Action string `json:"action" yaml:"action"`
}

type DependencyTrigger struct {
	Inputs  []string `json:"inputs,omitempty" yaml:"inputs,omitempty"`
	Targets []string `json:"targets,omitempty" yaml:"targets,omitempty"`
	Always  bool     `json:"always,omitempty" yaml:"always,omitempty"`
}

func validateDependencyTrigger(action Action, trigger DependencyTrigger) error {
	if len(trigger.Inputs)+len(trigger.Targets) == 0 {
		return fmt.Errorf("dependency trigger requires published inputs or ordering targets")
	}
	seen := map[string]bool{}
	for _, name := range trigger.Inputs {
		if seen[name] || action.Inputs[name].TargetOutput == nil {
			return fmt.Errorf("dependency input %q must name a distinct published input", name)
		}
		seen[name] = true
	}
	clear(seen)
	for _, name := range trigger.Targets {
		declared := slices.ContainsFunc(action.DependsOn, func(d ActionDependency) bool { return d.Target == name })
		if seen[name] || !declared {
			return fmt.Errorf("dependency target %q must name a distinct dependsOn entry", name)
		}
		seen[name] = true
	}
	return nil
}

func validateTargetDependencies(input Catalog) Diagnostics {
	var diagnostics Diagnostics
	targets := make(map[string]Target, len(input.Targets))
	for _, target := range input.Targets {
		targets[target.Metadata.Name] = target
	}
	// Collapse all Actions to their Target so that alternate publishers cannot
	// introduce cycles through a Target-wide output set.
	visited := map[string]bool{}
	var path []string
	var visit func(string)
	visit = func(name string) {
		if visited[name] {
			return
		}
		visited[name] = true
		target := targets[name]
		path = append(path, name)
		for _, actionName := range slices.Sorted(maps.Keys(target.Spec.Actions)) {
			action := target.Spec.Actions[actionName]
			report := func(field, code string, err error) {
				diagnostics = append(diagnostics, errorDiagnostic(input, TargetKind, name, target.Source,
					"spec.actions."+actionName+"."+field, "catalog.dependency."+code, err))
			}
			follow := func(field, producer string) {
				if i := slices.Index(path, producer); i >= 0 {
					cycle := strings.Join(path[i:], " -> ") + " -> " + producer
					report(field, "cycle", fmt.Errorf("Target dependency cycle: %s", cycle))
					return
				}
				visit(producer)
			}
			for _, key := range slices.Sorted(maps.Keys(action.Inputs)) {
				if ref := action.Inputs[key].TargetOutput; ref != nil {
					follow("inputs."+key+".targetOutput", ref.Target)
				}
			}
			seen := map[string]bool{}
			for i, dep := range action.DependsOn {
				field := fmt.Sprintf("dependsOn.%d", i)
				if _, ok := targets[dep.Target].Spec.Actions[dep.Action]; !ok {
					report(field, "missing", fmt.Errorf("unknown upstream Action %s/%s", dep.Target, dep.Action))
				} else if seen[dep.Target] {
					report(field, "duplicate", fmt.Errorf("duplicate ordering Target %q", dep.Target))
				} else {
					follow(field, dep.Target)
				}
				seen[dep.Target] = true
			}
		}
		path = path[:len(path)-1]
	}
	for _, name := range slices.Sorted(maps.Keys(targets)) {
		visit(name)
	}
	return diagnostics
}

// DependencyStatus describes one direct edge in the active Repository catalog.
type DependencyStatus struct {
	ProducerID     uuid.UUID
	Producer       string
	ProducerAction string
	ProducerRunID  *uuid.UUID
	ConsumerID     uuid.UUID
	Consumer       string
	Action         string
	ConsumerRunID  *uuid.UUID
	Input          string
	Key            string
	File           string
	Status         string
}

func (s *Service) GetTargetDependencies(ctx context.Context, id uuid.UUID) ([]DependencyStatus, error) {
	if _, err := s.GetTarget(ctx, id); err != nil {
		return nil, err
	}
	return s.catalogs.GetTargetDependencies(ctx, id)
}
