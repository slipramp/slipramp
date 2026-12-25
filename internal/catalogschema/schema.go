// Package catalogschema generates the editor-facing JSON Schema for catalog documents.
package catalogschema

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/gate"
	"github.com/slipramp/slipramp/internal/prometheus"
)

const (
	ID    = "https://slipramp.com/schemas/catalog-v1alpha1.json"
	Draft = "https://json-schema.org/draft/2020-12/schema"
)

// Generate returns the deterministic, structural schema for one Runtime, Target, Gate, or Health document.
func Generate() ([]byte, error) {
	runtimeSchema, err := resourceSchema[catalog.Runtime](catalog.RuntimeKind)
	if err != nil {
		return nil, fmt.Errorf("infer Runtime schema: %w", err)
	}

	targetSchema, err := resourceSchema[catalog.Target](catalog.TargetKind)
	if err != nil {
		return nil, fmt.Errorf("infer Target schema: %w", err)
	}

	gateSchema, err := resourceSchema[catalog.Gate](catalog.GateKind)
	if err != nil {
		return nil, fmt.Errorf("infer Gate schema: %w", err)
	}

	healthSchema, err := resourceSchema[catalog.Health](catalog.HealthKind)
	if err != nil {
		return nil, fmt.Errorf("infer Health schema: %w", err)
	}

	document := jsonschema.Schema{
		ID:          ID,
		Schema:      Draft,
		Title:       "Slipramp catalog document",
		Description: "A slipramp.com/v1alpha1 Runtime, Target, Gate, or Health document.",
		OneOf:       []*jsonschema.Schema{runtimeSchema, targetSchema, gateSchema, healthSchema},
	}
	contents, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode catalog schema: %w", err)
	}

	return append(contents, '\n'), nil
}

func resourceSchema[T any](kind string) (*jsonschema.Schema, error) {
	resource, err := jsonschema.For[T](nil)
	if err != nil {
		return nil, err
	}

	// Source is catalog processing metadata, not part of the authored YAML document.
	delete(resource.Properties, "source")
	resource.Required = slices.DeleteFunc(resource.Required, func(name string) bool {
		return name == "source"
	})

	resource.Title = kind
	resource.Properties["apiVersion"].Const = constant(catalog.APIVersion)
	resource.Properties["kind"].Const = constant(kind)
	if kind == catalog.TargetKind {
		configurePresentationMetadata(resource)
		catalogName(resource.Properties["spec"].Properties["health"])
	}
	if kind == catalog.HealthKind {
		configureHealth(resource)
	}
	if kind == catalog.GateKind {
		configureGate(resource)
	}

	return resource, nil
}

func configurePresentationMetadata(resource *jsonschema.Schema) {
	minimumActiveRuns := 1.0
	maximumActiveRuns := resource.Properties["spec"].Properties["maximumActiveRuns"]
	maximumActiveRuns.Description =
		"Maximum active Runs admitted for this Target; omitted defaults to one."
	maximumActiveRuns.Minimum = &minimumActiveRuns

	action := resource.Properties["spec"].Properties["actions"].AdditionalProperties
	action.OneOf = []*jsonschema.Schema{
		{Required: []string{"command"}, Not: &jsonschema.Schema{Required: []string{"phases"}}},
		{Required: []string{"phases"}, Properties: map[string]*jsonschema.Schema{
			"intent": {Enum: []any{catalog.ActionIntentReconcile, catalog.ActionIntentOperation}},
			"inputs": {AdditionalProperties: &jsonschema.Schema{Required: []string{"targetOutput"}}},
			"triggers": {Items: &jsonschema.Schema{
				AnyOf: []*jsonschema.Schema{{Required: []string{"git"}}, {Required: []string{"dependency"}}}, Not: &jsonschema.Schema{Required: []string{"review"}},
				Properties: map[string]*jsonschema.Schema{"git": {Required: []string{"delivery"}}},
			}},
		}, Not: &jsonschema.Schema{AnyOf: []*jsonschema.Schema{
			{Required: []string{"command"}}, {Required: []string{"artifacts"}},
		}}},
	}
	action.If = &jsonschema.Schema{Required: []string{"triggers"}, Properties: map[string]*jsonschema.Schema{
		"triggers": {Contains: &jsonschema.Schema{Required: []string{"pullRequest"}}},
	}}
	action.Then = &jsonschema.Schema{Properties: map[string]*jsonschema.Schema{"intent": {Enum: []any{catalog.ActionIntentPreview}}}}
	outputs := action.Properties["outputs"]
	outputs.Type = "object"
	outputs.Types = nil
	outputs.Description = "Publish a Terraform-compatible JSON output set on successful command or apply."
	outputs.Properties["path"].Description = "Defaults to /slipramp/artifacts/outputs.json."
	phases := action.Properties["phases"]
	phases.Types = nil
	phases.Type = "object"
	phases.Properties["apply"].Properties["review"].Enum = []any{catalog.ReviewRequired}
	action.Properties["intent"].Enum = []any{
		catalog.ActionIntentPreview,
		catalog.ActionIntentReconcile,
		catalog.ActionIntentOperation,
	}
	action.Properties["title"].Description =
		"Operator-facing display title; the action map key remains the stable identity."
	action.Properties["description"].Description = "Operator-facing description of the action."
	action.Properties["documentationUrl"].Description =
		"Absolute HTTP or HTTPS operator documentation URL."
	boundedString(action.Properties["title"], catalog.PresentationTitleMaxLength)
	boundedString(action.Properties["description"], catalog.PresentationDescriptionMaxLength)
	documentationURL := action.Properties["documentationUrl"]
	boundedString(documentationURL, catalog.DocumentationURLMaxLength)
	documentationURL.Format = "uri"
	documentationURL.Pattern = `^https?://`

	parameter := action.Properties["parameters"].AdditionalProperties
	parameter.Properties["title"].Description =
		"Operator-facing form label; the parameter map key remains the stable identity."
	parameter.Properties["description"].Description = "Operator-facing parameter guidance."
	boundedString(parameter.Properties["title"], catalog.PresentationTitleMaxLength)
	boundedString(parameter.Properties["description"], catalog.PresentationDescriptionMaxLength)

	artifact := action.Properties["artifacts"].AdditionalProperties
	artifact.Properties["description"].Description = "Operator-facing description of the artifact contents."
	boundedString(artifact.Properties["description"], catalog.PresentationDescriptionMaxLength)

	input := action.Properties["inputs"].AdditionalProperties
	input.OneOf = []*jsonschema.Schema{{Required: []string{"artifact"}}, {Required: []string{"targetOutput"}}}
	for _, key := range []string{"artifact", "targetOutput"} {
		input.Properties[key].Type = "object"
		input.Properties[key].Types = nil
	}

	ref := input.Properties["targetOutput"]
	ref.Properties["key"].MinLength = new(1)
	ref.Properties["key"].MaxLength = new(256)
	ref.OneOf = []*jsonschema.Schema{
		{Required: []string{"action"}, Not: &jsonschema.Schema{Required: []string{"key"}}},
		{Required: []string{"key"}, Not: &jsonschema.Schema{AnyOf: []*jsonschema.Schema{
			{Required: []string{"action"}}, {Required: []string{"name"}},
		}}},
	}

	trigger := action.Properties["triggers"].Items
	spec := resource.Properties["spec"]
	spec.Properties["queue"].Enum = []any{catalog.QueueStrictFIFO}
	spec.If = &jsonschema.Schema{Required: []string{"queue"}}
	spec.Then = &jsonschema.Schema{Properties: map[string]*jsonschema.Schema{
		"maximumActiveRuns": {Enum: []any{1}},
	}}
	// An omitted queue policy permits only head-based Git delivery.
	defaultTrigger := &jsonschema.Schema{Properties: map[string]*jsonschema.Schema{
		"git": {Not: &jsonschema.Schema{Required: []string{"delivery"}}},
	}}
	spec.Else = &jsonschema.Schema{Properties: map[string]*jsonschema.Schema{
		"actions": {AdditionalProperties: &jsonschema.Schema{Properties: map[string]*jsonschema.Schema{
			"triggers": {Items: defaultTrigger},
		}}},
	}}
	trigger.Properties["pullRequest"].Types = nil
	trigger.Properties["pullRequest"].Type = "object"
	trigger.Properties["git"].Properties["delivery"].Enum = []any{catalog.DeliveryPerCommit}
	dependency := trigger.Properties["dependency"]
	dependency.Types = nil
	dependency.Type = "object"
	dependency.AnyOf = []*jsonschema.Schema{{Required: []string{"inputs"}}, {Required: []string{"targets"}}}
	for _, field := range []string{"inputs", "targets"} {
		dependency.Properties[field].MinItems = new(1)
		dependency.Properties[field].UniqueItems = true
	}
	trigger.OneOf = []*jsonschema.Schema{
		{Required: []string{"dependency"}},
		{Required: []string{"git"}},
		{Required: []string{"schedule"}},
		{Required: []string{"pullRequest"}},
	}
	trigger.If = &jsonschema.Schema{Required: []string{"review"}}
	trigger.Then = &jsonschema.Schema{AnyOf: []*jsonschema.Schema{{Required: []string{"git"}}, {Required: []string{"dependency"}}}}
	trigger.Properties["review"].Description =
		"Requires an operator decision before a Git or dependency Run becomes eligible for assignment."
	trigger.Properties["review"].Enum = []any{catalog.ReviewRequired}
	schedule := trigger.Properties["schedule"]
	schedule.Description = "Runs the Action on a five-field cron expression evaluated in UTC."
	schedule.Properties["cron"].Description = "Five-field UTC cron expression: minute hour day-of-month month day-of-week."
	schedule.Properties["cron"].Pattern = `^\S+(?:\s+\S+){4}$`

	catalogName(action.Properties["gates"].Items)
}

func catalogName(field *jsonschema.Schema) {
	field.MaxLength = new(63)
	field.Pattern = `^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`
}

func configureHealth(resource *jsonschema.Schema) {
	metadata := resource.Properties["metadata"]
	catalogName(metadata.Properties["name"])
	boundedString(metadata.Properties["title"], catalog.PresentationTitleMaxLength)

	spec := resource.Properties["spec"]
	catalogName(spec.Properties["source"])
	metrics := spec.Properties["metrics"]
	metrics.Type = "array"
	metrics.Types = nil
	metrics.MinItems = new(1)
	metrics.MaxItems = new(catalog.MaximumHealthMetrics)
	metric := metrics.Items.Properties
	catalogName(metric["name"])
	boundedString(metric["title"], catalog.PresentationTitleMaxLength)
	boundedString(metric["query"], prometheus.MaximumQueryLength)
	metric["unit"].Enum = []any{"number", "ratio", "seconds", "bytes"}
	for _, field := range []string{"warning", "critical"} {
		bound := metric[field]
		bound.Types = nil
		bound.Type = "object"
		bound.OneOf = []*jsonschema.Schema{{Required: []string{"above"}}, {Required: []string{"below"}}}
		for _, value := range bound.Properties {
			value.Types = nil
			value.Type = "number"
		}
	}
}

func configureGate(resource *jsonschema.Schema) {
	metadata := resource.Properties["metadata"]
	boundedString(metadata.Properties["title"], catalog.PresentationTitleMaxLength)

	spec := resource.Properties["spec"]
	spec.Properties = map[string]*jsonschema.Schema{"evaluator": gate.DefinitionSchema()}
	spec.Required = []string{"evaluator"}
}

func boundedString(schema *jsonschema.Schema, maximum int) {
	minimum := 1
	schema.MinLength = &minimum
	schema.MaxLength = &maximum
}

func constant(value string) *any {
	var result any = value

	return &result
}
