package catalog

import (
	"errors"
	"fmt"
	"math"

	"github.com/slipramp/slipramp/internal/gate"
	"github.com/slipramp/slipramp/internal/kubevalidate"
	"github.com/slipramp/slipramp/internal/prometheus"
)

func validateHealthPortable(input Catalog) Diagnostics {
	var diagnostics Diagnostics
	names := make(map[string]bool, len(input.Health))
	for _, definition := range input.Health {
		name := definition.Metadata.Name
		if names[name] {
			diagnostics = append(diagnostics, errorDiagnostic(input, HealthKind, name, definition.Source,
				"metadata.name", "catalog.resource.duplicate", fmt.Errorf("duplicate Health definition %q", name)))
		}
		names[name] = true
		diagnostics = append(diagnostics, validateHealthDefinition(input, definition)...)
	}

	for _, target := range input.Targets {
		name := target.Spec.Health
		_, declared := input.locations[resourceLocationKey(TargetKind, target.Metadata.Name)]["spec.health"]
		if name == "" && !declared {
			continue
		}
		err := kubevalidate.DNSLabel("target Health name", name)
		code := "catalog.target.health-invalid"
		if err == nil && !names[name] {
			err = fmt.Errorf("target references Health %q that is not defined in this catalog", name)
			code = "catalog.target.health-not-found"
		}
		if err != nil {
			diagnostics = append(diagnostics, errorDiagnostic(input, TargetKind, target.Metadata.Name, target.Source,
				"spec.health", code, err))
		}
	}

	return diagnostics
}

func validateHealthDefinition(input Catalog, definition Health) Diagnostics {
	var diagnostics Diagnostics
	add := func(path, code string, err error) {
		if err != nil {
			diagnostics = append(diagnostics, errorDiagnostic(input, HealthKind, definition.Metadata.Name,
				definition.Source, path, "catalog.health."+code, err))
		}
	}

	add("metadata.name", "name-invalid", kubevalidate.DNSLabel("Health metadata.name", definition.Metadata.Name))
	add("metadata.title", "title-invalid", validatePresentationTitle("Health metadata.title", definition.Metadata.Title))
	add("spec.source", "source-invalid", kubevalidate.DNSLabel("Health Prometheus source", definition.Spec.Source))
	metrics := definition.Spec.Metrics
	if len(metrics) == 0 || len(metrics) > MaximumHealthMetrics {
		add("spec.metrics", "metric-count", fmt.Errorf("expected between 1 and %d metrics", MaximumHealthMetrics))
	}

	locations := input.locations[resourceLocationKey(HealthKind, definition.Metadata.Name)]
	seen := make(map[string]bool, len(metrics))
	for index, metric := range metrics {
		field := fmt.Sprintf("spec.metrics.%d.", index)
		add(field+"name", "metric-name-invalid", kubevalidate.DNSLabel("metric name", metric.Name))
		if seen[metric.Name] {
			add(field+"name", "metric-duplicate", fmt.Errorf("duplicate metric name %q", metric.Name))
		}
		seen[metric.Name] = true
		add(field+"title", "metric-title-invalid", validatePresentationTitle("metric title", metric.Title))
		add(field+"query", "query-invalid", prometheus.ValidateQuery("Health Prometheus query", metric.Query))
		switch metric.Unit {
		case "number", "ratio", "seconds", "bytes":
		default:
			add(field+"unit", "unit-invalid", errors.New("metric unit must be number, ratio, seconds, or bytes"))
		}

		warning, critical := metric.Warning, metric.Critical
		warnErr := warning.validate(locations, field+"warning")
		critErr := critical.validate(locations, field+"critical")
		add(field+"warning", "threshold-invalid", warnErr)
		add(field+"critical", "threshold-invalid", critErr)
		if warning != nil && critical != nil && warnErr == nil && critErr == nil && !critical.moreExtremeThan(warning) {
			add(field+"critical", "threshold-order",
				errors.New("critical threshold must be more extreme in the same direction as warning"))
		}
	}

	return diagnostics
}

func (b *HealthThreshold) validate(locations map[string]SourceRange, field string) error {
	// YAML null and an omitted field both decode to nil.
	_, declared := locations[field]
	if b == nil && !declared {
		return nil
	}
	_, above := locations[field+".above"]
	_, below := locations[field+".below"]
	if b == nil || (above && below) || (b.Above == nil) == (b.Below == nil) {
		return errors.New("threshold requires exactly one of above or below")
	}
	value := b.Above
	if value == nil {
		value = b.Below
	}
	if math.IsNaN(*value) || math.IsInf(*value, 0) {
		return errors.New("threshold must be finite")
	}

	return nil
}

func (b *HealthThreshold) moreExtremeThan(other *HealthThreshold) bool {
	if b.Above != nil {
		return other.Above != nil && *b.Above > *other.Above
	}
	return other.Below != nil && *b.Below < *other.Below
}

func validateHealthDeployment(input Catalog, sources gate.SourceSet) Diagnostics {
	var diagnostics Diagnostics
	for _, definition := range input.Health {
		name := definition.Spec.Source
		source := sources[name]
		var code string
		var err error
		switch {
		case source == nil:
			code = "catalog.health.source-not-found"
			err = fmt.Errorf("referenced Health source %q is not configured", name)
		case source.Type() != gate.PrometheusType:
			code = "catalog.health.source-type-mismatch"
			err = fmt.Errorf("configured Health source %q must have type prometheus", name)
		default:
			continue
		}
		diagnostics = append(diagnostics, errorDiagnostic(input, HealthKind, definition.Metadata.Name,
			definition.Source, "spec.source", code, err))
	}

	return diagnostics
}
