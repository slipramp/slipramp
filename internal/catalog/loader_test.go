package catalog_test

import (
	"testing"
	"testing/fstest"

	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/gate"
	"github.com/slipramp/slipramp/internal/testcheck"
)

func TestLoad(t *testing.T) {
	t.Parallel()

	files := fstest.MapFS{
		".slipramp/catalog.yaml": {Data: []byte(`
apiVersion: slipramp.com/v1alpha1
kind: Runtime
metadata:
  name: terraform
spec:
  image: hashicorp/terraform:1.14.3
  environment:
    TF_IN_AUTOMATION: "true"
  credentials:
    backend:
      inject:
        files:
          - key: config
            path: /var/run/terraform/config
            mode: 0400
---
apiVersion: slipramp.com/v1alpha1
kind: Gate
metadata:
  name: network-idle
  title: Network has no active changes
spec:
  evaluator:
    type: prometheus
    source: homelab
    query: max_over_time(network_active_changes[1m])
    condition:
      operator: equal
      value: 0
---
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata:
  name: network
  title: Home network
spec:
  path: infrastructure/network
  watch: [infrastructure/network/**]
  runtime: terraform
  placement: infrastructure-admin
  maximumActiveRuns: 3
  credentials:
    backend: terraform-backend
  actions:
    preview:
      title: Preview network changes
      description: Creates a Terraform plan for operator review.
      documentationUrl: https://developer.hashicorp.com/terraform/cli/commands/plan
      intent: preview
      command: [terraform, plan]
      gates: [network-idle]
      parameters:
        environment:
          title: Environment
          description: Deployment environment to preview.
          type: enum
          values: [staging, production]
          required: true
          argument:
            name: --environment
        auto-approve:
          type: boolean
          argument:
            name: --auto-approve
        retries:
          type: number
          argument:
            name: --retries
        message:
          type: string
          argument:
            name: --message
      triggers:
        - name: reconcile-on-change
          git: {}
          review: required
          parameters:
            environment: production
            auto-approve: true
            retries: 3
            message: reconcile
        - name: nightly-preview
          schedule:
            cron: "0 3 * * *"
          parameters:
            environment: production
      artifacts:
        plan:
          description: Binary Terraform execution plan.
          path: /slipramp/artifacts/plan.tfplan
          sensitive: true
`)},
		"deployment/values.yaml": {Data: []byte("not: a catalog resource\n")},
	}

	placements := testPlacements(t)
	result, err := catalog.Process(files, catalog.Options{Placements: &placements})
	if err != nil {
		t.Fatalf("Process() error = %v", err)
	}
	if result.Diagnostics.HasErrors() {
		t.Fatalf("Process() diagnostics = %s", result.Diagnostics.ErrorSummary())
	}
	loaded := result.Catalog

	if len(loaded.Runtimes) != 1 {
		t.Fatalf("len(Runtimes) = %d, want 1", len(loaded.Runtimes))
	}

	runtime := loaded.Runtimes[0]
	backendFile := runtime.Spec.Credentials["backend"].Inject.Files[0]
	if runtime.Metadata.Name != "terraform" ||
		runtime.Spec.Image != "hashicorp/terraform:1.14.3" ||
		runtime.Spec.Environment["TF_IN_AUTOMATION"] != "true" ||
		backendFile.Mode != 0o400 {
		t.Errorf("Runtime = %#v", runtime)
	}

	if len(loaded.Targets) != 1 {
		t.Fatalf("len(Targets) = %d, want 1", len(loaded.Targets))
	}
	if len(loaded.Gates) != 1 ||
		loaded.Gates[0].Metadata.Name != "network-idle" ||
		loaded.Gates[0].Spec.Evaluator.(*gate.PrometheusDefinition).Source != "homelab" ||
		loaded.Gates[0].Spec.Evaluator.(*gate.PrometheusDefinition).Condition.Operator != gate.OperatorEqual {
		t.Errorf("Gates = %#v", loaded.Gates)
	}

	target := loaded.Targets[0]
	preview := target.Spec.Actions["preview"]
	environment := preview.Parameters["environment"]
	plan := preview.Artifacts["plan"]
	if target.Metadata.Title != "Home network" ||
		target.Spec.Runtime != "terraform" ||
		target.Spec.MaximumActiveRuns == nil || *target.Spec.MaximumActiveRuns != 3 ||
		preview.Title != "Preview network changes" ||
		preview.Description != "Creates a Terraform plan for operator review." ||
		preview.DocumentationURL != "https://developer.hashicorp.com/terraform/cli/commands/plan" ||
		environment.Title != "Environment" ||
		environment.Description != "Deployment environment to preview." ||
		len(preview.Command) != 2 ||
		len(preview.Gates) != 1 || preview.Gates[0] != "network-idle" ||
		plan.Description != "Binary Terraform execution plan." ||
		plan.Path != "/slipramp/artifacts/plan.tfplan" ||
		!plan.Sensitive {
		t.Errorf("Target = %#v", target)
	}
	if len(preview.Triggers) != 2 ||
		preview.Triggers[0].Name != "reconcile-on-change" ||
		preview.Triggers[0].Git == nil ||
		preview.Triggers[0].Review != catalog.ReviewRequired {
		t.Errorf("Action triggers = %#v", preview.Triggers)
	}
	if preview.Triggers[1].Name != "nightly-preview" ||
		preview.Triggers[1].Schedule == nil ||
		preview.Triggers[1].Schedule.Cron != "0 3 * * *" {
		t.Errorf("scheduled Action trigger = %#v", preview.Triggers[1])
	}
	triggerParameters := preview.Triggers[0].Parameters
	if triggerParameters["environment"] != "production" ||
		triggerParameters["auto-approve"] != true ||
		triggerParameters["retries"] != 3 ||
		triggerParameters["message"] != "reconcile" {
		t.Errorf("trigger parameters = %#v", triggerParameters)
	}

	wantSource := catalog.Source{
		Path:     ".slipramp/catalog.yaml",
		Document: 3,
	}
	if target.Source != wantSource {
		t.Errorf("Target.Source = %#v, want %#v", target.Source, wantSource)
	}
}

func TestLoadRejectsInvalidDocuments(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		contents  string
		wantError string
	}{
		{
			name:      "malformed YAML",
			contents:  "apiVersion: [",
			wantError: ".slipramp/catalog.yaml document 1",
		},
		{
			name: "unsupported resource",
			contents: `
apiVersion: slipramp.com/v1alpha1
kind: Placement
metadata:
  name: infrastructure
`,
			wantError: `kind must be "Runtime", "Target", "Gate", or "Health"`,
		},
		{
			name: "missing name",
			contents: `
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata: {}
spec: {}
`,
			wantError: "metadata.name is required",
		},
		{
			name: "duplicate resource",
			contents: `
apiVersion: slipramp.com/v1alpha1
kind: Runtime
metadata:
  name: terraform
spec: {}
---
apiVersion: slipramp.com/v1alpha1
kind: Runtime
metadata:
  name: terraform
spec: {}
`,
			wantError: `Runtime "terraform" is already defined`,
		},
		{
			name: "unknown field",
			contents: `
apiVersion: slipramp.com/v1alpha1
kind: Runtime
metadata:
  name: terraform
spec:
  image: hashicorp/terraform:1.14.3
  typo: rejected
`,
			wantError: `field typo not found`,
		},
		{
			name: "duplicate field",
			contents: `
apiVersion: slipramp.com/v1alpha1
kind: Runtime
metadata:
  name: terraform
spec:
  image: hashicorp/terraform:1.14.3
  image: hashicorp/terraform:1.14.4
`,
			wantError: `mapping key "image" already defined`,
		},
		{
			name: "unsupported trigger source",
			contents: `
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata:
  name: network
spec:
  actions:
    sync:
      intent: reconcile
      command: [sync]
      triggers:
        - name: external
          webhook: {}
`,
			wantError: `field webhook not found`,
		},
		{
			name: "unsupported Git trigger filter",
			contents: `
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata:
  name: network
spec:
  actions:
    sync:
      intent: reconcile
      command: [sync]
      triggers:
        - name: reconcile
          git:
            branch: main
`,
			wantError: `field branch not found`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			files := fstest.MapFS{
				".slipramp/catalog.yaml": {
					Data: []byte(test.contents),
				},
			}

			placements := testPlacements(t)
			result, err := catalog.Process(files, catalog.Options{Placements: &placements})
			if err != nil {
				t.Fatalf("Process() error = %v", err)
			}
			testcheck.ErrorContains(t, diagnosticsAsError(result.Diagnostics), test.wantError)
		})
	}
}
