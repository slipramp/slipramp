package catalog

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/slipramp/slipramp/internal/cronexpr"
	"github.com/slipramp/slipramp/internal/kubevalidate"
	"github.com/slipramp/slipramp/internal/placement"
)

func validateTargetPortable(
	input Catalog,
	target Target,
	runtimes map[string]Runtime,
	gates map[string]Gate,
) Diagnostics {
	diagnostics := Diagnostics{}
	add := func(fieldPath, code string, err error) {
		if err != nil {
			diagnostics = append(diagnostics, errorDiagnostic(
				input,
				TargetKind,
				target.Metadata.Name,
				target.Source,
				fieldPath,
				code,
				err,
			))
		}
	}

	add(
		"metadata.name",
		"catalog.target.name-invalid",
		kubevalidate.DNSLabel("target metadata.name", target.Metadata.Name),
	)

	if target.Spec.Path != "" {
		add("spec.path", "catalog.target.path-invalid", validateRepositoryPath("target path", target.Spec.Path))
	}

	seenWatchPatterns := map[string]int{}
	for index, pattern := range target.Spec.Watch {
		fieldPath := fmt.Sprintf("spec.watch.%d", index)
		subject := fmt.Sprintf("target watch pattern %d", index+1)
		if err := validateRepositoryPattern(subject, pattern); err != nil {
			add(fieldPath, "catalog.watch.invalid", err)
			continue
		}
		if previous, found := seenWatchPatterns[pattern]; found {
			item := diagnostic(
				input,
				TargetKind,
				target.Metadata.Name,
				target.Source,
				fieldPath,
				"catalog.watch.duplicate",
				SeverityWarning,
				fmt.Errorf("target watch pattern %q is duplicated", pattern),
			)
			item.Hint = "Remove the duplicate pattern; it does not expand the Target's watched paths."
			item.Related = []RelatedLocation{{
				Message: "The first equivalent pattern is here.",
				Location: input.location(
					TargetKind,
					target.Metadata.Name,
					fmt.Sprintf("spec.watch.%d", previous),
					target.Source,
				),
			}}
			diagnostics = append(diagnostics, item)
			continue
		}
		seenWatchPatterns[pattern] = index
	}
	for index, pattern := range target.Spec.Watch {
		if validateRepositoryPattern("target watch pattern", pattern) != nil {
			continue
		}
		for broaderIndex, broader := range target.Spec.Watch {
			if broaderIndex == index ||
				validateRepositoryPattern("target watch pattern", broader) != nil ||
				!recursivePatternSubsumes(broader, pattern) {
				continue
			}

			fieldPath := fmt.Sprintf("spec.watch.%d", index)
			item := diagnostic(
				input,
				TargetKind,
				target.Metadata.Name,
				target.Source,
				fieldPath,
				"catalog.watch.subsumed",
				SeverityWarning,
				fmt.Errorf("target watch pattern %q is completely covered by %q", pattern, broader),
			)
			item.Hint = "Remove the narrower pattern; it does not expand the Target's watched paths."
			item.Related = []RelatedLocation{{
				Message: "The broader pattern is here.",
				Location: input.location(
					TargetKind,
					target.Metadata.Name,
					fmt.Sprintf("spec.watch.%d", broaderIndex),
					target.Source,
				),
			}}
			diagnostics = append(diagnostics, item)

			break
		}
	}

	if target.Spec.Runtime != "" {
		if _, found := runtimes[target.Spec.Runtime]; !found {
			add(
				"spec.runtime",
				"catalog.runtime.not-found",
				fmt.Errorf("runtime %q is not defined", target.Spec.Runtime),
			)
		}
	}

	if target.Spec.Placement != "" {
		add(
			"spec.placement",
			"catalog.placement.name-invalid",
			kubevalidate.DNSLabel("target placement", target.Spec.Placement),
		)
	}
	if target.Spec.Queue != "" && target.Spec.Queue != QueueStrictFIFO {
		add("spec.queue", "catalog.target.queue-invalid", fmt.Errorf("unknown Target queue policy %q", target.Spec.Queue))
	}
	if target.Spec.Queue == QueueStrictFIFO && target.Spec.EffectiveMaximumActiveRuns() != 1 {
		add("spec.maximumActiveRuns", "catalog.target.queue-capacity", errors.New("strict-fifo requires maximumActiveRuns of one"))
	}
	if target.Spec.MaximumActiveRuns != nil && *target.Spec.MaximumActiveRuns < 1 {
		add(
			"spec.maximumActiveRuns",
			"catalog.target.maximum-active-runs-invalid",
			errors.New("target maximum active Runs must be positive"),
		)
	}

	add(
		"spec.credentials",
		"catalog.credential.binding-invalid",
		validateCredentialBindings("target", target.Spec.Credentials),
	)
	add("spec.timeout", "catalog.timeout.invalid", validateTimeout("target timeout", target.Spec.Timeout))
	add("spec.resources", "catalog.resource.invalid", validateResourceValues("target", target.Spec.Resources))

	if len(target.Spec.Actions) == 0 {
		add("spec.actions", "catalog.action.required", errors.New("target must define at least one action"))
	}

	for _, name := range slices.Sorted(maps.Keys(target.Spec.Actions)) {
		diagnostics = append(diagnostics, validateActionPortable(input, target, name, runtimes, gates)...)
	}
	if err := validateTargetCredentialUsage(target, runtimes); err != nil {
		add("spec.credentials", "catalog.credential.unused", err)
	}

	diagnostics = append(diagnostics, validateInputReferences(input, target)...)

	return diagnostics
}

func validateActionPortable(
	input Catalog,
	target Target,
	actionName string,
	runtimes map[string]Runtime,
	gates map[string]Gate,
) Diagnostics {
	diagnostics := Diagnostics{}
	action := target.Spec.Actions[actionName]
	effective, _ := target.EffectiveAction(actionName)
	basePath := "spec.actions." + actionName
	add := func(fieldPath, code string, err error) {
		if err != nil {
			diagnostics = append(diagnostics, errorDiagnostic(
				input,
				TargetKind,
				target.Metadata.Name,
				target.Source,
				basePath+fieldPath,
				code,
				err,
			))
		}
	}
	addFindings := func(findings []validationFinding) {
		for _, finding := range findings {
			add(finding.fieldPath, finding.code, finding.err)
		}
	}

	add("", "catalog.action.name-invalid", kubevalidate.DNSLabel("action name", actionName))
	add(
		".title",
		"catalog.action.title-invalid",
		validatePresentationTitle(fmt.Sprintf("action %q title", actionName), action.Title),
	)
	add(
		".description",
		"catalog.action.description-invalid",
		validatePresentationDescription(fmt.Sprintf("action %q description", actionName), action.Description),
	)
	add(
		".documentationUrl",
		"catalog.action.documentation-url-invalid",
		validateDocumentationURL(fmt.Sprintf("action %q documentationUrl", actionName), action.DocumentationURL),
	)
	addFindings(validateTriggers(target, actionName, action))
	seenGates := make(map[string]int, len(action.Gates))
	for index, gateName := range action.Gates {
		fieldPath := fmt.Sprintf(".gates.%d", index)
		if err := kubevalidate.DNSLabel(fmt.Sprintf("action %q Gate name", actionName), gateName); err != nil {
			add(fieldPath, "catalog.gate.name-invalid", err)
			continue
		}
		if _, found := gates[gateName]; !found {
			add(
				fieldPath,
				"catalog.gate.not-found",
				fmt.Errorf("action %q references Gate %q that is not defined", actionName, gateName),
			)
		}
		if previous, found := seenGates[gateName]; found {
			item := errorDiagnostic(
				input,
				TargetKind,
				target.Metadata.Name,
				target.Source,
				basePath+fieldPath,
				"catalog.gate.duplicate",
				fmt.Errorf("action %q Gate %q is duplicated", actionName, gateName),
			)
			item.Related = []RelatedLocation{{
				Message: "The first reference is here.",
				Location: input.location(
					TargetKind,
					target.Metadata.Name,
					fmt.Sprintf("%s.gates.%d", basePath, previous),
					target.Source,
				),
			}}
			diagnostics = append(diagnostics, item)
		} else {
			seenGates[gateName] = index
		}
	}
	add(".intent", "catalog.intent.invalid", action.Intent.Validate(actionName))
	if action.Phases == nil {
		add(".command", "catalog.command.invalid", validateCommand(actionName, action.Command))
	} else {
		addFindings(validateActionPhases(actionName, action, effective.Phases))
	}

	var runtime Runtime
	runtimeFound := false
	if effective.Runtime == "" {
		add(".runtime", "catalog.runtime.required", fmt.Errorf("action %q must select a runtime", actionName))
	} else {
		runtime, runtimeFound = runtimes[effective.Runtime]
		if !runtimeFound && action.Runtime != "" {
			fieldPath := basePath + ".runtime"
			diagnostics = append(diagnostics, errorDiagnostic(
				input,
				TargetKind,
				target.Metadata.Name,
				target.Source,
				fieldPath,
				"catalog.runtime.not-found",
				fmt.Errorf("runtime %q is not defined", effective.Runtime),
			))
		}
	}

	if effective.Placement == "" {
		add(".placement", "catalog.placement.required", fmt.Errorf("action %q must select a placement", actionName))
	} else if action.Placement != "" {
		fieldPath := basePath + ".placement"
		if err := kubevalidate.DNSLabel(fmt.Sprintf("action %q placement", actionName), effective.Placement); err != nil {
			diagnostics = append(diagnostics, errorDiagnostic(
				input,
				TargetKind,
				target.Metadata.Name,
				target.Source,
				fieldPath,
				"catalog.placement.name-invalid",
				err,
			))
		}
	}

	add(
		".credentials",
		"catalog.credential.binding-invalid",
		validateCredentialBindings(fmt.Sprintf("action %q", actionName), action.Credentials),
	)
	if runtimeFound {
		for _, credentialName := range slices.Sorted(maps.Keys(action.Credentials)) {
			if _, found := runtime.Spec.Credentials[credentialName]; !found {
				add(
					".credentials."+credentialName,
					"catalog.credential.runtime-undeclared",
					fmt.Errorf(
						"action %q binds credential %q not declared by runtime %q",
						actionName,
						credentialName,
						effective.Runtime,
					),
				)
			}
		}
		for _, credentialName := range slices.Sorted(maps.Keys(runtime.Spec.Credentials)) {
			if effective.Credentials[credentialName] == "" {
				add(
					".credentials",
					"catalog.credential.binding-missing",
					fmt.Errorf("action %q must bind runtime credential %q", actionName, credentialName),
				)
			}
		}
	}

	add(".timeout", "catalog.timeout.invalid", validateTimeout(fmt.Sprintf("action %q timeout", actionName), action.Timeout))
	add(".resources", "catalog.resource.invalid", validateResourceValues(fmt.Sprintf("action %q", actionName), action.Resources))
	add(
		".resources",
		"catalog.resource.request-exceeds-limit",
		validateResources(fmt.Sprintf("action %q effective", actionName), effective.Resources),
	)

	if runtimeFound {
		addFindings(validateParameters(actionName, action.Parameters, runtime))
	}
	add(".outputs", "catalog.outputs.invalid", validateActionOutputs(effective))
	addFindings(validateArtifacts(actionName, effective.Artifacts))
	addFindings(validateInputs(actionName, effective.Inputs))
	outputs := outputArtifacts(effective.Artifacts, effective.Phases)
	for _, inputName := range slices.Sorted(maps.Keys(effective.Inputs)) {
		item := effective.Inputs[inputName]
		for _, artifactName := range slices.Sorted(maps.Keys(outputs)) {
			artifact := outputs[artifactName]
			if item.MountPath == artifact.Path &&
				validateContainerPath("input mountPath", item.MountPath) == nil &&
				validateContainerPath("artifact path", artifact.Path) == nil {
				add(
					".inputs."+inputName+".mountPath",
					"catalog.artifact.mount-conflict",
					fmt.Errorf(
						"action %q input %q mountPath conflicts with artifact %q path",
						actionName,
						inputName,
						artifactName,
					),
				)
			}
		}
	}

	return diagnostics
}

func validateTargetDeployment(
	input Catalog,
	target Target,
	runtimes map[string]Runtime,
	placements placement.Set,
) Diagnostics {
	diagnostics := Diagnostics{}
	if target.Spec.Placement != "" {
		if _, found := placements.Lookup(target.Spec.Placement); !found {
			diagnostics = append(diagnostics, errorDiagnostic(
				input,
				TargetKind,
				target.Metadata.Name,
				target.Source,
				"spec.placement",
				"catalog.placement.not-found",
				fmt.Errorf("placement %q is not defined", target.Spec.Placement),
			))
		}
	}

	for _, actionName := range slices.Sorted(maps.Keys(target.Spec.Actions)) {
		action := target.Spec.Actions[actionName]
		effective, _ := target.EffectiveAction(actionName)
		if effective.Placement == "" {
			continue
		}
		placementConfig, found := placements.Lookup(effective.Placement)
		if !found {
			if action.Placement != "" || target.Spec.Placement == "" {
				diagnostics = append(diagnostics, errorDiagnostic(
					input,
					TargetKind,
					target.Metadata.Name,
					target.Source,
					"spec.actions."+actionName+".placement",
					"catalog.placement.not-found",
					fmt.Errorf("placement %q is not defined", effective.Placement),
				))
			}
			continue
		}

		runtime, runtimeFound := runtimes[effective.Runtime]
		if runtimeFound {
			for _, credentialName := range slices.Sorted(maps.Keys(runtime.Spec.Credentials)) {
				sourceName := effective.Credentials[credentialName]
				if sourceName == "" {
					continue
				}
				if _, offered := placementConfig.Credentials[sourceName]; !offered {
					diagnostics = append(diagnostics, errorDiagnostic(
						input,
						TargetKind,
						target.Metadata.Name,
						target.Source,
						effectiveCredentialFieldPath(target, actionName, credentialName),
						"catalog.credential.source-not-offered",
						fmt.Errorf(
							"action %q credential %q references source %q not offered by placement %q",
							actionName,
							credentialName,
							sourceName,
							effective.Placement,
						),
					))
				}
			}
		}

		if err := validateResources(
			fmt.Sprintf("action %q execution", actionName),
			mergePlacementResources(placementConfig.Resources, effective.Resources),
		); err != nil {
			diagnostics = append(diagnostics, errorDiagnostic(
				input,
				TargetKind,
				target.Metadata.Name,
				target.Source,
				"spec.actions."+actionName+".resources",
				"catalog.resource.request-exceeds-limit",
				err,
			))
		}
	}

	return diagnostics
}

func effectiveCredentialFieldPath(target Target, actionName, credentialName string) string {
	action := target.Spec.Actions[actionName]
	if _, found := action.Credentials[credentialName]; found {
		return "spec.actions." + actionName + ".credentials." + credentialName
	}

	return "spec.credentials." + credentialName
}

func validateTriggers(target Target, actionName string, action Action) []validationFinding {
	findings := []validationFinding{}
	seen := make(map[string]int, len(action.Triggers))
	hasManualInputs := len(ManualInputNames(action.Inputs)) > 0
	for index, trigger := range action.Triggers {
		basePath := fmt.Sprintf(".triggers.%d", index)
		if err := kubevalidate.DNSLabel(fmt.Sprintf("action %q trigger name", actionName), trigger.Name); err != nil {
			findings = append(findings, validationFinding{
				fieldPath: basePath + ".name",
				code:      "catalog.trigger.name-invalid",
				err:       err,
			})
		}
		if _, found := seen[trigger.Name]; found {
			findings = append(findings, validationFinding{
				fieldPath: basePath + ".name",
				code:      "catalog.trigger.name-duplicate",
				err:       fmt.Errorf("action %q trigger name %q is duplicated", actionName, trigger.Name),
			})
		} else {
			seen[trigger.Name] = index
		}

		variantCount := 0
		if trigger.Git != nil {
			if trigger.Git.Delivery != DeliveryLatestWins && trigger.Git.Delivery != DeliveryPerCommit {
				findings = append(findings, validationFinding{
					fieldPath: basePath + ".git.delivery", code: "catalog.trigger.delivery-invalid",
					err: fmt.Errorf("unknown Git delivery policy %q", trigger.Git.Delivery),
				})
			} else if trigger.Git.Delivery == DeliveryPerCommit && target.Spec.Queue != QueueStrictFIFO {
				findings = append(findings, validationFinding{
					fieldPath: basePath + ".git.delivery", code: "catalog.trigger.queue-required",
					err: errors.New("per-commit delivery requires a strict-fifo Target"),
				})
			}
			variantCount++
		}
		if trigger.Dependency != nil {
			variantCount++
			if err := validateDependencyTrigger(action, *trigger.Dependency); err != nil {
				findings = append(findings, validationFinding{fieldPath: basePath + ".dependency", code: "catalog.trigger.dependency-invalid", err: err})
			}
		}
		if trigger.Schedule != nil {
			variantCount++
		}
		if trigger.PullRequest != nil {
			variantCount++
			if action.Intent != ActionIntentPreview || action.Phases != nil || trigger.Review != "" || len(target.Spec.Watch) == 0 {
				findings = append(findings, validationFinding{
					fieldPath: basePath + ".pullRequest", code: "catalog.trigger.pull-request-invalid",
					err: errors.New("pullRequest requires a single-command preview Action, Target watch patterns, and no trigger review"),
				})
			}
		}
		if variantCount == 0 {
			findings = append(findings, validationFinding{
				fieldPath: basePath,
				code:      "catalog.trigger.source-required",
				err:       fmt.Errorf("action %q trigger %q must declare exactly one of git, dependency, schedule, or pullRequest", actionName, trigger.Name),
			})
		}
		if variantCount > 1 {
			findings = append(findings, validationFinding{
				fieldPath: basePath,
				code:      "catalog.trigger.source-exclusive",
				err:       fmt.Errorf("action %q trigger %q must declare exactly one of git, dependency, schedule, or pullRequest", actionName, trigger.Name),
			})
		}
		if trigger.Review != "" && trigger.Review != ReviewRequired {
			findings = append(findings, validationFinding{
				fieldPath: basePath + ".review",
				code:      "catalog.trigger.review-invalid",
				err: fmt.Errorf(
					"action %q trigger %q review must be %q when set",
					actionName,
					trigger.Name,
					ReviewRequired,
				),
			})
		}
		if trigger.Git != nil && len(target.Spec.Watch) == 0 {
			findings = append(findings, validationFinding{
				fieldPath: basePath + ".git",
				code:      "catalog.trigger.watch-required",
				err: fmt.Errorf(
					"action %q Git trigger %q requires target watch patterns",
					actionName,
					trigger.Name,
				),
			})
		}
		if trigger.Schedule != nil {
			if _, err := cronexpr.Parse(trigger.Schedule.Cron); err != nil {
				findings = append(findings, validationFinding{
					fieldPath: basePath + ".schedule.cron",
					code:      "catalog.trigger.schedule-cron-invalid",
					err: fmt.Errorf(
						"action %q scheduled trigger %q has invalid cron: %w",
						actionName,
						trigger.Name,
						err,
					),
				})
			}
			if trigger.Review != "" {
				findings = append(findings, validationFinding{
					fieldPath: basePath + ".review",
					code:      "catalog.trigger.review-unsupported",
					err: fmt.Errorf(
						"action %q scheduled trigger %q cannot require review. Review requires a Git or dependency trigger",
						actionName,
						trigger.Name,
					),
				})
			}
		}
		if _, err := NormalizeAndValidateParameterValues(action.Parameters, trigger.Parameters); err != nil {
			code := "catalog.trigger.parameters-invalid"
			if strings.Contains(err.Error(), "required parameter") {
				code = "catalog.parameter.required"
			}
			findings = append(findings, validationFinding{
				fieldPath: basePath + ".parameters",
				code:      code,
				err: fmt.Errorf(
					"action %q trigger %q has invalid parameters: %w",
					actionName,
					trigger.Name,
					err,
				),
			})
		}
		hasUnsupportedInputs := hasManualInputs || (trigger.PullRequest != nil && len(action.Inputs) > 0)
		if variantCount > 0 && hasUnsupportedInputs {
			findings = append(findings, validationFinding{
				fieldPath: basePath,
				code:      "catalog.trigger.artifact-inputs-unsupported",
				err: fmt.Errorf(
					"action %q trigger %q cannot invoke an action with artifact inputs",
					actionName,
					trigger.Name,
				),
			})
		}
	}

	return findings
}

func recursivePatternSubsumes(broader, narrower string) bool {
	if broader == narrower {
		return false
	}
	if broader == "**" {
		return true
	}
	if !strings.HasSuffix(broader, "/**") {
		return false
	}

	prefix := strings.TrimSuffix(broader, "/**")
	if strings.ContainsAny(prefix, "*?[\\") {
		return false
	}

	return narrower == prefix || strings.HasPrefix(narrower, prefix+"/")
}

func mergePlacementResources(
	placementResources placement.ResourceRequirements,
	actionResources ResourceRequirements,
) ResourceRequirements {
	return MergeResources(ResourceRequirements{
		Requests: placementResources.Requests,
		Limits:   placementResources.Limits,
	}, actionResources)
}

var ErrInvalidActionIntent = errors.New("intent must be reconcile, preview, or operation")

func (intent ActionIntent) Validate(actionName string) error {
	switch intent {
	case ActionIntentPreview, ActionIntentReconcile, ActionIntentOperation:
		return nil
	default:
		return fmt.Errorf("action %q %w", actionName, ErrInvalidActionIntent)
	}
}

func validateCommand(actionName string, command []string) error {
	if len(command) == 0 || strings.TrimSpace(command[0]) == "" {
		return fmt.Errorf("action %q command is required", actionName)
	}
	for index, argument := range command {
		if strings.ContainsRune(argument, '\x00') {
			return fmt.Errorf("action %q command argument %d contains a null byte", actionName, index+1)
		}
	}

	return nil
}

func validateCredentialBindings(subject string, bindings map[string]string) error {
	for _, name := range slices.Sorted(maps.Keys(bindings)) {
		if err := kubevalidate.DNSLabel(subject+" credential name", name); err != nil {
			return err
		}
		if err := kubevalidate.DNSLabel(subject+" credential source", bindings[name]); err != nil {
			return err
		}
	}

	return nil
}

func validateTargetCredentialUsage(target Target, runtimes map[string]Runtime) error {
	used := map[string]struct{}{}
	for actionName := range target.Spec.Actions {
		effective, _ := target.EffectiveAction(actionName)
		runtime, found := runtimes[effective.Runtime]
		if !found {
			continue
		}
		for credentialName := range runtime.Spec.Credentials {
			used[credentialName] = struct{}{}
		}
	}

	for _, credentialName := range slices.Sorted(maps.Keys(target.Spec.Credentials)) {
		if _, found := used[credentialName]; !found {
			return fmt.Errorf("target binds credential %q not declared by any selected runtime", credentialName)
		}
	}

	return nil
}

func validateInputReferences(input Catalog, target Target) Diagnostics {
	diagnostics := Diagnostics{}
	for _, actionName := range slices.Sorted(maps.Keys(target.Spec.Actions)) {
		action := target.Spec.Actions[actionName]
		for _, inputName := range slices.Sorted(maps.Keys(action.Inputs)) {
			item := action.Inputs[inputName]
			base := "spec.actions." + actionName + ".inputs." + inputName
			ref := item.Producer(target.Metadata.Name, inputName)
			if !item.RequiresSelection() {
				producer, _ := input.targetNamed(ref.Target)
				if ref.Key != "" {
					if !producer.PublishesOutputs() {
						diagnostics = append(diagnostics, errorDiagnostic(input, TargetKind, target.Metadata.Name, target.Source,
							base+".targetOutput", "catalog.input.output-not-published",
							fmt.Errorf("input %q requires Target %q to declare outputs", inputName, ref.Target)))
					}
					continue
				}
				output := producer.Spec.Actions[ref.Action].OutputArtifacts()[ref.Name]
				if !output.Publish {
					diagnostics = append(diagnostics, errorDiagnostic(input, TargetKind, target.Metadata.Name, target.Source,
						base+".targetOutput", "catalog.input.output-not-published",
						fmt.Errorf("input %q references undeclared publication %s/%s/%s", inputName, ref.Target, ref.Action, ref.Name)))
				}
				continue
			}
			fieldPath := base + ".artifact.fromAction"
			if kubevalidate.DNSLabel("source action", ref.Action) != nil {
				continue
			}
			sourceAction, found := target.Spec.Actions[ref.Action]
			if !found {
				diagnostics = append(diagnostics, errorDiagnostic(
					input,
					TargetKind,
					target.Metadata.Name,
					target.Source,
					fieldPath,
					"catalog.artifact.source-action-missing",
					fmt.Errorf(
						"action %q input %q references undefined action %q",
						actionName,
						inputName,
						ref.Action,
					),
				))
				continue
			}
			outputs := sourceAction.OutputArtifacts()
			if _, found := outputs[ref.Name]; !found {
				diagnostic := errorDiagnostic(
					input,
					TargetKind,
					target.Metadata.Name,
					target.Source,
					fieldPath,
					"catalog.artifact.source-missing",
					fmt.Errorf(
						"action %q input %q references missing artifact %q on action %q",
						actionName,
						inputName,
						ref.Name,
						ref.Action,
					),
				)
				diagnostic.Related = []RelatedLocation{{
					Message: "The producing Action is defined here.",
					Location: input.location(
						TargetKind,
						target.Metadata.Name,
						"spec.actions."+ref.Action,
						target.Source,
					),
				}}
				diagnostics = append(diagnostics, diagnostic)
			}
		}
	}

	return diagnostics
}
