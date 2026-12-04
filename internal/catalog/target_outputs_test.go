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
				"user-arn": {Path: "/slipramp/artifacts/arn", Publish: true, Sensitive: true},
				"private":  {Path: "/slipramp/artifacts/private"},
			}},
			Apply: catalog.ApplyPhase{Command: []string{"./apply.sh"}},
		},
	}
	producer.Spec.Actions["apply"] = apply
	ref := catalog.TargetOutputReference{Target: producer.Metadata.Name, Action: "apply", Name: "user-arn"}
	binding := catalog.Input{TargetOutput: &ref, MountPath: "/slipramp/inputs/arn"}
	consumer := producer
	consumer.Metadata.Name = "hosts"
	consumer.Spec.Watch = []string{"hosts/**"}
	consumer.Spec.Actions = map[string]catalog.Action{"deploy": {
		Intent: "reconcile", Command: []string{"./deploy.sh"}, Inputs: map[string]catalog.Input{"identity": binding},
		Triggers: []catalog.Trigger{{Name: "on-change", Git: &catalog.GitTrigger{}},
			{Name: "nightly", Schedule: &catalog.ScheduleTrigger{Cron: "0 0 * * *"}}},
	}}
	definitions.Targets = append(definitions.Targets, consumer)
	if diagnostics := catalog.ValidatePortable(definitions); diagnostics.HasErrors() {
		t.Fatal(diagnostics.ErrorSummary())
	}
	result := catalog.Result{Catalog: definitions}
	explanation, err := result.Explain("hosts", "deploy", nil)
	if err != nil || len(explanation.Inputs) != 1 {
		t.Fatalf("consumer explanation = %+v, %v", explanation.Inputs, err)
	}
	input := explanation.Inputs[0]
	if input.Name != "identity" || !input.Producer.Value.Publish || !input.Producer.Value.Sensitive ||
		input.Producer.Provenance[0].Name != "network/apply" ||
		input.Producer.Provenance[0].FieldPath != "spec.actions.apply.phases.plan.artifacts.user-arn" ||
		input.Compatibility.Value != "published-at-run-creation" {
		t.Fatalf("input = %+v", input)
	}
	explanation, err = result.Explain("network", "apply", nil)
	index := slices.IndexFunc(explanation.Outputs, func(output catalog.OutputExplanation) bool { return output.Name == "user-arn" })
	if err != nil || index < 0 || len(explanation.Outputs[index].Consumers) != 1 ||
		explanation.Outputs[index].Consumers[0].Target != "hosts" {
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
