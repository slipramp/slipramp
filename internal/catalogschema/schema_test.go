package catalogschema_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"go.yaml.in/yaml/v3"
)

func TestPublishedSchemaAcceptsCatalogExamples(t *testing.T) {
	t.Parallel()

	resolved := loadPublishedSchema(t)
	paths, err := filepath.Glob(filepath.Join("..", "..", "examples", "infrastructure-ops", ".slipramp", "*.yaml"))
	if err != nil {
		t.Fatalf("Glob() error = %v", err)
	}
	if len(paths) == 0 {
		t.Fatal("catalog example contains no YAML files")
	}

	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			t.Parallel()

			for index, document := range decodeYAMLDocuments(t, path) {
				if err := resolved.Validate(document); err != nil {
					t.Errorf("document %d does not match published schema: %v", index+1, err)
				}
			}
		})
	}
}

func TestPublishedSchemaAcceptsArtifactDefaults(t *testing.T) {
	t.Parallel()
	var document any
	if err := yaml.Unmarshal([]byte(`
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata: {name: hosts}
spec:
  actions:
    deploy:
      intent: reconcile
      command: [deploy]
      outputs: {}
      artifacts:
        report: {}
      inputs:
        user-arn: {targetOutput: {target: iam, action: apply}}
        subnets: {targetOutput: {target: network, key: subnet_ids}}
        plan: {artifact: {fromAction: preview}}
`), &document); err != nil {
		t.Fatal(err)
	}
	if err := loadPublishedSchema(t).Validate(document); err != nil {
		t.Fatal(err)
	}
}

func TestPublishedSchemaAcceptsScheduledTrigger(t *testing.T) {
	t.Parallel()

	resolved := loadPublishedSchema(t)
	var document any
	if err := yaml.Unmarshal([]byte(`
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata:
  name: operations
spec:
  actions:
    inspect:
      intent: preview
      command: [inspect]
      triggers:
        - name: nightly-inspect
          schedule:
            cron: "0 3 * * *"
          parameters:
            refresh: true
`), &document); err != nil {
		t.Fatalf("yaml.Unmarshal() error = %v", err)
	}
	if err := resolved.Validate(document); err != nil {
		t.Errorf("scheduled trigger does not match published schema: %v", err)
	}
}

func TestPublishedSchemaAcceptsGate(t *testing.T) {
	t.Parallel()

	resolved := loadPublishedSchema(t)
	var document any
	if err := yaml.Unmarshal([]byte(`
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
`), &document); err != nil {
		t.Fatalf("yaml.Unmarshal() error = %v", err)
	}
	if err := resolved.Validate(document); err != nil {
		t.Errorf("Gate does not match published schema: %v", err)
	}
}

func TestPublishedSchemaRejectsStructuralErrors(t *testing.T) {
	t.Parallel()

	resolved := loadPublishedSchema(t)
	tests := map[string]string{
		"invalid Health reference": `
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata: {name: operations}
spec:
  health: Invalid
  actions:
    inspect: {intent: preview, command: [inspect]}
`,
		"ambiguous threshold": `
apiVersion: slipramp.com/v1alpha1
kind: Health
metadata: {name: api}
spec:
  source: demo
  metrics:
    - {name: requests, query: requests, unit: number, warning: {above: 3, below: 1}}
`,
		"missing metrics": `
apiVersion: slipramp.com/v1alpha1
kind: Health
metadata: {name: api}
spec: {source: demo, metrics: []}
`,
		"unknown field": `
apiVersion: slipramp.com/v1alpha1
kind: Runtime
metadata:
  name: tools
spec:
  image: example.com/tools:1
  typo: rejected
`,
		"missing action intent": `
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata: {name: operations}
spec:
  actions:
    inspect: {command: [inspect]}
`,
		"unknown action intent": `
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata: {name: operations}
spec:
  actions:
    inspect: {intent: inspect, command: [inspect]}
`,
		"wrong command type": `
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata:
  name: operations
spec:
  actions:
    inspect:
      intent: preview
      command: inspect
`,
		"unsupported kind": `
apiVersion: slipramp.com/v1alpha1
kind: Placement
metadata:
  name: test
spec: {}
`,
		"relative action documentation URL": `
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata:
  name: operations
spec:
  actions:
    inspect:
      documentationUrl: /docs/inspect
      intent: preview
      command: [inspect]
`,
		"oversized parameter title": `
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata:
  name: operations
spec:
  actions:
    inspect:
      intent: preview
      command: [inspect]
      parameters:
        environment:
          title: ` + strings.Repeat("x", 201) + `
          type: string
          argument: {}
`,
		"unsupported trigger review": `
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata:
  name: operations
spec:
  watch: [operations/**]
  actions:
    inspect:
      intent: preview
      command: [inspect]
      triggers:
        - name: inspect-on-change
          git: {}
          review: optional
`,
		"multiple trigger variants": `
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata:
  name: operations
spec:
  actions:
    inspect:
      intent: preview
      command: [inspect]
      triggers:
        - name: ambiguous
          git: {}
          schedule:
            cron: "0 3 * * *"
`,
		"scheduled review": `
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata:
  name: operations
spec:
  actions:
    inspect:
      intent: preview
      command: [inspect]
      triggers:
        - name: nightly
          schedule:
            cron: "0 3 * * *"
          review: required
`,
		"six-field schedule": `
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata:
  name: operations
spec:
  actions:
    inspect:
      intent: preview
      command: [inspect]
      triggers:
        - name: nightly
          schedule:
            cron: "0 0 3 * * *"
`,
		"unsupported Gate operator": `
apiVersion: slipramp.com/v1alpha1
kind: Gate
metadata:
  name: network-idle
spec:
  evaluator:
    type: prometheus
    source: homelab
    query: network_active_changes
    condition:
      operator: approximately
      value: 0
`,
	}

	for name, contents := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var document any
			if err := yaml.Unmarshal([]byte(contents), &document); err != nil {
				t.Fatalf("yaml.Unmarshal() error = %v", err)
			}
			if err := resolved.Validate(document); err == nil {
				t.Fatal("published schema accepted structurally invalid catalog document")
			}
		})
	}
}

func loadPublishedSchema(t *testing.T) *jsonschema.Resolved {
	t.Helper()

	contents, err := os.ReadFile(filepath.Join("..", "..", "schemas", "catalog-v1alpha1.json"))
	if err != nil {
		t.Fatalf("os.ReadFile() error = %v", err)
	}

	var document jsonschema.Schema
	if err := json.Unmarshal(contents, &document); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	resolved, err := document.Resolve(nil)
	if err != nil {
		t.Fatalf("Schema.Resolve() error = %v", err)
	}

	return resolved
}

func decodeYAMLDocuments(t *testing.T, path string) []any {
	t.Helper()

	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile() error = %v", err)
	}

	decoder := yaml.NewDecoder(bytes.NewReader(contents))
	documents := []any{}
	for {
		var document any
		err := decoder.Decode(&document)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("Decode() error = %v", err)
		}
		if document != nil {
			documents = append(documents, document)
		}
	}

	return documents
}

func TestPublishedSchemaPlanApplyForms(t *testing.T) {
	schema := loadPublishedSchema(t)
	phases := map[string]any{
		"plan":  map[string]any{"command": []any{"plan"}},
		"apply": map[string]any{"command": []any{"apply"}, "review": "required"},
	}
	action := map[string]any{"intent": "operation", "phases": phases}
	target := map[string]any{
		"apiVersion": "slipramp.com/v1alpha1", "kind": "Target",
		"metadata": map[string]any{"name": "infra"}, "spec": map[string]any{"actions": map[string]any{"deploy": action}},
	}
	if err := schema.Validate(target); err != nil {
		t.Fatal(err)
	}
	spec := target["spec"].(map[string]any)
	action["triggers"] = []any{map[string]any{"name": "changed", "git": map[string]any{"delivery": "per-commit"}}}
	if schema.Validate(target) == nil {
		t.Fatal("accepted per-commit trigger without strict FIFO")
	}
	spec["queue"] = "strict-fifo"
	if err := schema.Validate(target); err != nil {
		t.Fatal(err)
	}
	spec["maximumActiveRuns"] = 2
	if schema.Validate(target) == nil {
		t.Fatal("accepted strict FIFO with parallel capacity")
	}
	delete(spec, "maximumActiveRuns")
	action["command"] = []any{"deploy"}
	if schema.Validate(target) == nil {
		t.Fatal("accepted command together with phases")
	}
	delete(action, "command")
	delete(phases, "plan")
	if schema.Validate(target) == nil {
		t.Fatal("accepted phases with no plan")
	}
}
