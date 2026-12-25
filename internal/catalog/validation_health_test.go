package catalog_test

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/gate"
	"github.com/slipramp/slipramp/internal/prometheus"
)

const healthResource = `apiVersion: slipramp.com/v1alpha1
kind: Health
metadata: {name: api}
spec:
  source: metrics
  metrics:
    - name: latency
      query: p95_latency
      unit: seconds
      warning: {above: 0}
      critical: {above: 1}
    - {name: errors, title: Error rate, query: error_ratio, unit: ratio}
    - {name: free, query: disk_free, unit: bytes, warning: {below: 5}, critical: {below: 1}}
    - {name: traffic, query: requests, unit: number, critical: {above: 100}}
`

const healthTarget = `---
apiVersion: slipramp.com/v1alpha1
kind: Runtime
metadata: {name: tools}
spec: {image: "example.com/tools:1"}
---
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata: {name: api}
spec:
  health: api
  runtime: tools
  placement: local
  actions:
    inspect: {intent: preview, command: [inspect]}
`

func processHealth(t *testing.T, document string, sources *gate.SourceSet) catalog.Result {
	t.Helper()
	result, err := catalog.Process(fstest.MapFS{
		".slipramp/catalog.yaml": {Data: []byte(document)},
	}, catalog.Options{GateSources: sources})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestHealthCatalog(t *testing.T) {
	t.Parallel()

	sources := gate.SourceSet{"metrics": gate.PrometheusSource{BearerTokenFile: "/never-read"}}
	for _, config := range []*gate.SourceSet{nil, &sources} {
		result := processHealth(t, healthResource+healthTarget, config)
		if result.Diagnostics.HasErrors() || len(result.Catalog.Health) != 1 {
			t.Fatal(result.Diagnostics)
		}
		health := result.Catalog.Health[0]
		if health.Source.Document != 1 || len(health.Spec.Metrics) != 4 ||
			health.Spec.Metrics[0].Name != "latency" || *health.Spec.Metrics[0].Warning.Above != 0 ||
			health.Spec.Metrics[1].Name != "errors" || health.Spec.Metrics[1].Critical != nil {
			t.Fatalf("decoded Health = %#v", health)
		}
		explanation, err := result.Explain("api", "inspect", nil)
		if err != nil || explanation.Health == nil || explanation.Health.Value != "api" ||
			explanation.Health.Provenance[0].FieldPath != "spec.health" ||
			explanation.Health.Provenance[0].Location.Document != 3 || len(explanation.Gates.Value) != 0 {
			t.Fatalf("Health explanation = %#v, %v", explanation.Health, err)
		}
	}
	for _, tc := range []struct {
		sources gate.SourceSet
		code    string
	}{
		{gate.SourceSet{}, "catalog.health.source-not-found"},
		{gate.SourceSet{"metrics": gate.WebhookSource{}}, "catalog.health.source-type-mismatch"},
	} {
		result := processHealth(t, healthResource, &tc.sources)
		if len(result.Diagnostics) != 1 || result.Diagnostics[0].Code != tc.code ||
			result.Diagnostics[0].Location.FieldPath != "spec.source" {
			t.Fatalf("deployment diagnostics = %#v", result.Diagnostics)
		}
	}
}

func TestHealthValidation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, from, to, code string
	}{
		{"resource name", "name: api", "name: API", "catalog.health.name-invalid"},
		{"source", "source: metrics", "source: bad.name", "catalog.health.source-invalid"},
		{"bad name", "name: latency", "name: Bad", "catalog.health.metric-name-invalid"},
		{"duplicate name", "name: latency", "name: errors", "catalog.health.metric-duplicate"},
		{"missing query", "p95_latency", "''", "catalog.health.query-invalid"},
		{"oversize", "p95_latency", strings.Repeat("x", prometheus.MaximumQueryLength+1), "catalog.health.query-invalid"},
		{"unit", "seconds", "minutes", "catalog.health.unit-invalid"},
		{"non-finite", "above: 1", "above: .inf", "catalog.health.threshold-invalid"},
		{"nan", "above: 1", "above: .nan", "catalog.health.threshold-invalid"},
		{"null threshold", "warning: {above: 0}", "warning: null", "catalog.health.threshold-invalid"},
		{"null bound", "above: 1", "above: 1, below: null", "catalog.health.threshold-invalid"},
		{"empty threshold", "above: 1", "", "catalog.health.threshold-invalid"},
		{"two bounds", "above: 1", "above: 1, below: 0", "catalog.health.threshold-invalid"},
		{"direction", "above: 1", "below: 1", "catalog.health.threshold-order"},
		{"equal", "above: 1", "above: 0", "catalog.health.threshold-order"},
		{"reversed", "below: 1", "below: 6", "catalog.health.threshold-order"},
		{"unknown field", "unit: seconds", "units: seconds", "catalog.yaml.unknown-field"},
		{"missing reference", "health: api", "health: other", "catalog.target.health-not-found"},
		{"blank reference", "health: api", "health: ''", "catalog.target.health-invalid"},
		{"invalid reference", "health: api", "health: Invalid", "catalog.target.health-invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := processHealth(t, strings.Replace(healthResource+healthTarget, tc.from, tc.to, 1), nil)
			for _, diagnostic := range result.Diagnostics {
				if diagnostic.Code == tc.code && diagnostic.Location.Line > 0 {
					return
				}
			}
			t.Errorf("missing %s with source location in %#v", tc.code, result.Diagnostics)
		})
	}
}

func TestHealthMetricCountAndDuplicateDefinitions(t *testing.T) {
	t.Parallel()
	header, _, _ := strings.Cut(healthResource, "    - name:")
	for _, count := range []int{0, catalog.MaximumHealthMetrics, catalog.MaximumHealthMetrics + 1} {
		document := header
		for i := range count {
			document += fmt.Sprintf("    - {name: metric-%d, query: up, unit: number}\n", i)
		}
		result := processHealth(t, document, nil)
		if result.Diagnostics.HasErrors() != (count != catalog.MaximumHealthMetrics) {
			t.Errorf("%d metrics: %v", count, result.Diagnostics)
		}
	}
	result := processHealth(t, healthResource+"---\n"+healthResource, nil)
	if len(result.Diagnostics) != 1 || result.Diagnostics[0].Code != "catalog.resource.duplicate" ||
		result.Diagnostics[0].Related[0].Location.Document != 1 {
		t.Fatal(result.Diagnostics)
	}
}

func TestLocalHealthCatalog(t *testing.T) {
	t.Parallel()
	sources, err := gate.LoadSourceFile("../../deploy/local/gate-sources.yaml")
	if err != nil {
		t.Fatal(err)
	}
	result, err := catalog.Process(os.DirFS("../../deploy/local/health"), catalog.Options{GateSources: &sources})
	if err != nil || result.Diagnostics.HasErrors() || len(result.Catalog.Targets) != 1 || len(result.Catalog.Health) != 1 {
		t.Fatalf("local Health catalog = %#v, %v", result.Diagnostics, err)
	}
	target := result.Catalog.Targets[0]
	if _, sync := target.EffectiveAction("sync"); sync || target.Spec.Health != result.Catalog.Health[0].Metadata.Name {
		t.Fatalf("expected an attached Target without sync: %#v", target)
	}
}
