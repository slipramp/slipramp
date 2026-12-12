package catalog

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/slipramp/slipramp/internal/kubevalidate"
)

func validateActionPhases(name string, action Action, phases *ActionPhases) []validationFinding {
	var findings []validationFinding
	add := func(field, code string, err error) {
		if err != nil {
			findings = append(findings, validationFinding{fieldPath: field, code: code, err: err})
		}
	}
	if action.Command != nil || action.Artifacts != nil {
		err := fmt.Errorf("action %q must declare its commands and artifacts within phases", name)
		add(".phases", "catalog.phases.exclusive", err)
	}
	if action.Intent == ActionIntentPreview {
		err := fmt.Errorf("action %q apply requires reconcile or operation intent", name)
		add(".intent", "catalog.phases.intent-invalid", err)
	}
	for _, input := range slices.Sorted(maps.Keys(action.Inputs)) {
		field := ".inputs." + input
		if action.Inputs[input].RequiresSelection() {
			add(field, "catalog.phases.input-source", fmt.Errorf("plan input %q requires a published Target output", input))
		}
		if _, exists := phases.Apply.Inputs[input]; exists {
			add(field, "catalog.phases.input-conflict", fmt.Errorf("input %q is already bound in apply", input))
		}
	}
	for i, trigger := range action.Triggers {
		if (trigger.Dependency == nil && !trigger.UsesGitDelivery(DeliveryPerCommit)) || trigger.Review != "" {
			field := fmt.Sprintf(".triggers.%d", i)
			err := fmt.Errorf("phased action %q requires dependency or per-commit Git delivery with review configured on apply", name)
			add(field, "catalog.phases.trigger-unsupported", err)
		}
	}
	add(".phases.plan.command", "catalog.command.invalid", validateCommand(name, phases.Plan.Command))
	add(".phases.apply.command", "catalog.command.invalid", validateCommand(name, phases.Apply.Command))
	if phases.Apply.Review != "" && phases.Apply.Review != ReviewRequired {
		err := fmt.Errorf("apply review must be %q when set", ReviewRequired)
		add(".phases.apply.review", "catalog.phases.review-invalid", err)
	}
	for _, finding := range validateArtifacts(name, phases.Plan.Artifacts) {
		add(".phases.plan"+finding.fieldPath, finding.code, finding.err)
	}
	for _, reserved := range []string{"plan-log", "apply-log"} {
		if _, found := phases.Plan.Artifacts[reserved]; found {
			field := ".phases.plan.artifacts." + reserved
			add(field, "catalog.artifact.name-invalid", fmt.Errorf("%q is reserved for execution logs", reserved))
		}
	}
	mounts := map[string]string{}
	for _, key := range slices.Sorted(maps.Keys(phases.Apply.Inputs)) {
		binding := phases.Apply.Inputs[key]
		field := ".phases.apply.inputs." + key
		add(field, "catalog.input.name-invalid", kubevalidate.DNSLabel("input name", key))
		if _, found := phases.Plan.Artifacts[binding.FromPlan]; !found || binding.FromPlan == "" {
			err := fmt.Errorf("input %q references undeclared plan artifact %q", key, binding.FromPlan)
			add(field+".fromPlan", "catalog.phases.output-missing", err)
		}
		mount := binding.MountPath
		if err := validateContainerPath("apply input mountPath", mount); err != nil {
			add(field+".mountPath", "catalog.input.mount-path-invalid", err)
			continue
		}
		for _, other := range slices.Sorted(maps.Keys(mounts)) {
			if mount == other || strings.HasPrefix(mount, other+"/") || strings.HasPrefix(other, mount+"/") {
				err := fmt.Errorf("input %q mountPath conflicts with input %q", key, mounts[other])
				add(field+".mountPath", "catalog.input.mount-path-conflict", err)
			}
		}
		mounts[mount] = key
	}
	return findings
}
