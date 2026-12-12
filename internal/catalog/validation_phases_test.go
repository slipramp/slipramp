package catalog_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/slipramp/slipramp/internal/catalog"
)

func TestPlanApplyCatalog(t *testing.T) {
	const document = `
apiVersion: slipramp.com/v1alpha1
kind: Runtime
metadata: {name: terraform}
spec: {image: terraform}
---
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata: {name: network}
spec:
  runtime: terraform
  placement: admin
  queue: strict-fifo
  watch: ["stack/**"]
  actions:
    sync:
      intent: reconcile
      triggers: [{name: changed, git: {delivery: per-commit}}]
      phases:
        plan:
          command: [terraform, plan]
          artifacts:
            saved: {path: /slipramp/artifacts/plan, sensitive: true}
        apply:
          command: [terraform, apply, /slipramp/inputs/plan]
          review: required
          inputs:
            approved: {fromPlan: saved, mountPath: /slipramp/inputs/plan}
`
	for _, tc := range []struct{ name, before, after, code string }{
		{name: "valid"},
		{"manual plan input", "      phases:", "      inputs: {file: {artifact: {fromAction: preview}}}\n      phases:", "catalog.phases.input-source"},
		{"shared input name", "      phases:", "      inputs: {approved: {targetOutput: {target: base, key: id}}}\n      phases:", "catalog.phases.input-conflict"},
		{"both forms", "      phases:", "      command: [terraform]\n      phases:", "catalog.phases.exclusive"},
		{"missing apply command", "          command: [terraform, apply, /slipramp/inputs/plan]", "", "catalog.command.invalid"},
		{"unknown binding", "fromPlan: saved", "fromPlan: elsewhere", "catalog.phases.output-missing"},
		{"relative destination", "mountPath: /slipramp/inputs/plan", "mountPath: inputs/plan", "catalog.input.mount-path-invalid"},
		{"shadowed input", "          inputs:", "          inputs:\n            another: {fromPlan: saved, mountPath: /slipramp/inputs/plan/nested}", "catalog.input.mount-path-conflict"},
		{"reserved output", "            saved:", "            plan-log:", "catalog.artifact.name-invalid"},
		{"invalid review", "review: required", "review: optional", "catalog.phases.review-invalid"},
		{"preview intent", "intent: reconcile", "intent: preview", "catalog.phases.intent-invalid"},
		{"latest-wins trigger", "git: {delivery: per-commit}", "git: {}", "catalog.phases.trigger-unsupported"},
		{"queue required", "queue: strict-fifo", "", "catalog.trigger.queue-required"},
		{"unknown queue", "strict-fifo", "other", "catalog.target.queue-invalid"},
		{"parallel capacity", "queue: strict-fifo", "queue: strict-fifo\n  maximumActiveRuns: 2", "catalog.target.queue-capacity"},
		{"unknown delivery", "per-commit", "other", "catalog.trigger.delivery-invalid"},
		{"trigger review", "name: changed,", "name: changed, review: required,", "catalog.phases.trigger-unsupported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := document
			if tc.before != "" {
				input = strings.Replace(input, tc.before, tc.after, 1)
			}
			result, err := catalog.Process(fstest.MapFS{".slipramp/stack.yaml": {Data: []byte(input)}}, catalog.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if tc.code != "" {
				findDiagnostic(t, result.Diagnostics, tc.code)
				return
			}
			if result.Diagnostics.HasErrors() {
				t.Fatal(result.Diagnostics.ErrorSummary())
			}
			if !result.Catalog.HasPerCommitDelivery() {
				t.Fatal("per-commit trigger missing from catalog")
			}
			action, _ := result.Catalog.Targets[0].EffectiveAction("sync")
			if action.Phases == nil || action.Phases.Apply.Inputs["approved"].FromPlan != "saved" {
				t.Fatalf("resolved phases = %+v", action.Phases)
			}
		})
	}
}
