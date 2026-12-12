package catalog_test

import (
	"slices"
	"testing"

	"github.com/slipramp/slipramp/internal/catalog"
)

func TestPublishedTargetOutputReferences(t *testing.T) {
	t.Parallel()
	definitions := validCatalog()
	producer := definitions.Targets[0]
	apply := catalog.Action{
		Intent: "reconcile",
		Phases: &catalog.ActionPhases{
			Plan: catalog.PlanPhase{Command: []string{"./plan.sh"}, Artifacts: map[string]catalog.Artifact{
				"user-arn": {Publish: true, Sensitive: true},
				"private":  {Path: "/slipramp/artifacts/private"},
			}},
			Apply: catalog.ApplyPhase{Command: []string{"./apply.sh"}, Inputs: map[string]catalog.ApplyInput{
				"saved": {FromPlan: "private"},
			}},
		},
	}
	producer.Spec.Actions["apply"] = apply
	ref := catalog.TargetOutputReference{Target: producer.Metadata.Name, Action: "apply", Name: "user-arn"}
	binding := catalog.Input{TargetOutput: &ref, MountPath: "/slipramp/inputs/arn"}
	consumer := producer
	consumer.Metadata.Name = "hosts"
	consumer.Spec.Watch = []string{"hosts/**"}
	consumer.Spec.Actions = map[string]catalog.Action{"deploy": {
		Intent: "reconcile", Command: []string{"./deploy.sh"}, Inputs: map[string]catalog.Input{
			"identity": binding,
			"user-arn": {TargetOutput: &catalog.TargetOutputReference{Target: producer.Metadata.Name, Action: "apply"}},
		},
		Triggers: []catalog.Trigger{{Name: "on-change", Git: &catalog.GitTrigger{}},
			{Name: "nightly", Schedule: &catalog.ScheduleTrigger{Cron: "0 0 * * *"}}},
	}}
	definitions.Targets = append(definitions.Targets, consumer)
	if diagnostics := catalog.ValidatePortable(definitions); diagnostics.HasErrors() {
		t.Fatal(diagnostics.ErrorSummary())
	}
	result := catalog.Result{Catalog: definitions}
	explanation, err := result.Explain("hosts", "deploy", nil)
	if err != nil || len(explanation.Inputs) != 2 {
		t.Fatalf("consumer explanation = %+v, %v", explanation.Inputs, err)
	}
	input := explanation.Inputs[0]
	if input.RequiresSelection || input.Input.Value.MountPath != binding.MountPath || input.Name != "identity" ||
		!input.Producer.Value.Publish || !input.Producer.Value.Sensitive ||
		input.Producer.Provenance[0].Name != "network/apply" ||
		input.Producer.Provenance[0].FieldPath != "spec.actions.apply.phases.plan.artifacts.user-arn" ||
		input.Compatibility.Value != "published-at-run-creation" {
		t.Fatalf("input = %+v", input)
	}
	defaulted := explanation.Inputs[1]
	if defaulted.Name != "user-arn" || defaulted.RequiresSelection || defaulted.Input.Value.TargetOutput.Name != "user-arn" ||
		defaulted.Input.Value.MountPath != "/slipramp/inputs/user-arn" ||
		defaulted.Producer.Value.Path != "/slipramp/artifacts/user-arn" {
		t.Fatalf("defaulted input = %+v", defaulted)
	}
	raw := consumer.Spec.Actions["deploy"].Inputs["user-arn"]
	if raw.MountPath != "" || raw.TargetOutput.Name != "" || apply.Phases.Plan.Artifacts["user-arn"].Path != "" {
		t.Fatal("resolution modified the authored declarations")
	}
	explanation, err = result.Explain("network", "apply", nil)
	index := slices.IndexFunc(explanation.Outputs, func(output catalog.OutputExplanation) bool { return output.Name == "user-arn" })
	if err != nil || index < 0 || len(explanation.Outputs[index].Consumers) != 2 ||
		explanation.Outputs[index].Consumers[0].MountPath != binding.MountPath ||
		explanation.Outputs[index].Consumers[1].MountPath != "/slipramp/inputs/user-arn" ||
		explanation.Process.Apply.Inputs["saved"].MountPath != "/slipramp/inputs/saved" {
		t.Fatalf("producer explanation = %+v, %v", explanation.Outputs, err)
	}
	t.Run("pull request preview rejects published inputs", func(t *testing.T) {
		preview := consumer.Spec.Actions["deploy"]
		preview.Intent = catalog.ActionIntentPreview
		preview.Triggers = []catalog.Trigger{{Name: "on-pr", PullRequest: &catalog.PullRequestTrigger{}}}
		consumer.Spec.Actions["preview"] = preview
		defer delete(consumer.Spec.Actions, "preview")
		diagnostics := catalog.ValidatePortable(definitions)
		if !slices.ContainsFunc(diagnostics, func(d catalog.Diagnostic) bool {
			return d.Code == "catalog.trigger.artifact-inputs-unsupported"
		}) {
			t.Errorf("diagnostics = %+v", diagnostics)
		}
	})
	unknownTarget, privateArtifact := ref, ref
	unknownTarget.Target = "other"
	privateArtifact.Name = "private"
	both := binding
	both.Artifact = &catalog.ArtifactReference{FromAction: "apply"}
	for _, tc := range []struct {
		name, code string
		input      catalog.Input
	}{
		{"both sources", "catalog.input.source-invalid", both},
		{"no source", "catalog.input.source-invalid", catalog.Input{}},
		{"unknown target", "catalog.input.output-not-published", catalog.Input{TargetOutput: &unknownTarget}},
		{"private artifact", "catalog.input.output-not-published", catalog.Input{TargetOutput: &privateArtifact}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value := tc.input
			value.MountPath = binding.MountPath
			consumer.Spec.Actions["deploy"].Inputs["identity"] = value
			diagnostics := catalog.ValidatePortable(definitions)
			if !slices.ContainsFunc(diagnostics, func(d catalog.Diagnostic) bool { return d.Code == tc.code }) {
				t.Errorf("diagnostics = %+v", diagnostics)
			}
		})
	}
}

func TestDefaultArtifactPathsParticipateInValidation(t *testing.T) {
	t.Parallel()
	definitions := validCatalog()
	target := definitions.Targets[0]
	target.Spec.Actions["produce"] = catalog.Action{
		Intent: catalog.ActionIntentOperation, Command: []string{"produce"},
		Artifacts: map[string]catalog.Artifact{"one": {}, "two": {}},
	}
	fromProducer := &catalog.ArtifactReference{FromAction: "produce"}
	target.Spec.Actions["consume"] = catalog.Action{
		Intent: catalog.ActionIntentOperation, Command: []string{"consume"},
		Artifacts: map[string]catalog.Artifact{
			"out": {}, "alias": {Path: "/slipramp/artifacts/out"}, "overlap": {Path: "/slipramp/inputs/one"},
		},
		Inputs: map[string]catalog.Input{
			"one": {Artifact: fromProducer}, "two": {Artifact: fromProducer, MountPath: "/slipramp/inputs/one"},
		},
	}

	diagnostics := catalog.ValidatePortable(definitions)
	for _, code := range []string{
		"catalog.artifact.path-conflict",
		"catalog.input.mount-path-conflict",
		"catalog.artifact.mount-conflict",
	} {
		if !slices.ContainsFunc(diagnostics, func(d catalog.Diagnostic) bool { return d.Code == code }) {
			t.Errorf("missing %s in %v", code, diagnostics)
		}
	}
}

func TestStructuredTargetOutputReferences(t *testing.T) {
	t.Parallel()
	definitions := validCatalog()
	producer := definitions.Targets[0]
	publish := catalog.Action{
		Intent: "reconcile", Command: []string{"./apply"}, Outputs: &catalog.ActionOutputs{},
	}
	producer.Spec.Actions["apply"] = publish
	ref := catalog.TargetOutputReference{Target: producer.Metadata.Name, Key: "subnet_ids"}
	consumer := producer
	consumer.Metadata.Name = "hosts"
	consumer.Spec.Actions = map[string]catalog.Action{
		"deploy": {
			Intent: "reconcile", Command: []string{"deploy"},
			Inputs: map[string]catalog.Input{"subnets": {TargetOutput: &ref}},
		},
	}
	definitions.Targets = append(definitions.Targets, consumer)
	if diagnostics := catalog.ValidatePortable(definitions); diagnostics.HasErrors() {
		t.Fatal(diagnostics.ErrorSummary())
	}
	result := catalog.Result{Catalog: definitions}
	source, err := result.Explain(producer.Metadata.Name, "apply", nil)
	if err != nil || len(source.Outputs) != 1 || !source.Outputs[0].Artifact.Value.Sensitive ||
		source.Outputs[0].Artifact.Value.Path != "/slipramp/artifacts/outputs.json" ||
		len(source.Outputs[0].Consumers) != 1 || publish.Outputs.Path != "" {
		t.Fatalf("publisher explanation = %+v, %v", source.Outputs, err)
	}
	sink, err := result.Explain("hosts", "deploy", nil)
	if err != nil || len(sink.Inputs) != 1 || sink.Inputs[0].RequiresSelection ||
		*sink.Inputs[0].Input.Value.TargetOutput != ref || sink.Inputs[0].Input.Value.MountPath != "/slipramp/inputs/subnets" {
		t.Fatalf("consumer explanation = %+v, %v", sink.Inputs, err)
	}

	assertDiagnostic := func(code string) {
		t.Helper()
		diagnostics := catalog.ValidatePortable(definitions)
		if !slices.ContainsFunc(diagnostics, func(d catalog.Diagnostic) bool { return d.Code == code }) {
			t.Errorf("expected %s, got %+v", code, diagnostics)
		}
	}
	ref.Action = "apply"
	assertDiagnostic("catalog.input.reference-invalid")
	ref.Action, ref.Name = "", "file"
	assertDiagnostic("catalog.input.reference-invalid")
	ref.Name, ref.Key = "", " "
	assertDiagnostic("catalog.input.reference-invalid")
	ref.Key = "subnet_ids"
	publish.Outputs.Path = "relative"
	assertDiagnostic("catalog.outputs.invalid")
	publish.Outputs.Path = ""
	publish.Artifacts = map[string]catalog.Artifact{"file": {Path: "/slipramp/artifacts/outputs.json"}}
	producer.Spec.Actions["apply"] = publish
	assertDiagnostic("catalog.outputs.invalid")
	publish.Artifacts = map[string]catalog.Artifact{catalog.TargetOutputsArtifact: {}}
	producer.Spec.Actions["apply"] = publish
	assertDiagnostic("catalog.outputs.invalid")
	delete(producer.Spec.Actions, "apply")
	assertDiagnostic("catalog.input.output-not-published")
}
