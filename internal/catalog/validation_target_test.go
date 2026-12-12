package catalog_test

import (
	"strings"
	"testing"

	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/placement"
	"github.com/slipramp/slipramp/internal/runreport/infrastructure"
	"github.com/slipramp/slipramp/internal/testcheck"
)

func TestValidateExecutionDefaultsAndArtifacts(t *testing.T) {
	t.Parallel()

	tests := []validationTest{
		{
			name: "complete",
			configure: func(input *catalog.Catalog) {
				addPreviewAndApply(input)
				input.Targets[0].Spec.Path = "infrastructure/network"
				input.Targets[0].Spec.Watch = []string{"infrastructure/network/**"}
				input.Targets[0].Spec.Timeout = "30m"
				input.Targets[0].Spec.Resources = catalog.ResourceRequirements{
					Requests: map[string]string{"cpu": "100m", "memory": "128Mi"},
					Limits:   map[string]string{"memory": "1Gi"},
				}
			},
		},
		{
			name: "invalid target path",
			configure: func(input *catalog.Catalog) {
				input.Targets[0].Spec.Path = "../outside"
			},
			wantError: "repository-relative path",
		},
		{
			name: "invalid watch pattern",
			configure: func(input *catalog.Catalog) {
				input.Targets[0].Spec.Watch = []string{"infrastructure/["}
			},
			wantError: "syntax error in pattern",
		},
		{
			name: "invalid timeout",
			configure: func(input *catalog.Catalog) {
				input.Targets[0].Spec.Timeout = "forever"
			},
			wantError: "invalid duration",
		},
		{
			name: "request exceeds inherited limit",
			configure: func(input *catalog.Catalog) {
				input.Targets[0].Spec.Resources.Limits = map[string]string{"memory": "1Gi"}
				action := input.Targets[0].Spec.Actions["preview"]
				action.Resources.Requests = map[string]string{"memory": "2Gi"}
				input.Targets[0].Spec.Actions["preview"] = action
			},
			wantError: "must not exceed its limit",
		},
		{
			name: "invalid intent",
			configure: func(input *catalog.Catalog) {
				action := input.Targets[0].Spec.Actions["preview"]
				action.Intent = "workflow"
				input.Targets[0].Spec.Actions["preview"] = action
			},
			wantError: "intent must be",
		},
		{
			name: "invalid artifact path",
			configure: func(input *catalog.Catalog) {
				action := input.Targets[0].Spec.Actions["preview"]
				action.Artifacts = map[string]catalog.Artifact{"plan": {Path: "plan.tfplan"}}
				input.Targets[0].Spec.Actions["preview"] = action
			},
			wantError: "clean absolute path",
		},
		{
			name: "invalid media type",
			configure: func(input *catalog.Catalog) {
				action := input.Targets[0].Spec.Actions["preview"]
				action.Artifacts = map[string]catalog.Artifact{
					"plan": {Path: "/artifacts/plan", MediaType: "not a media type"},
				}
				input.Targets[0].Spec.Actions["preview"] = action
			},
			wantError: "mediaType",
		},
		{
			name: "Terraform report is sensitive",
			configure: func(input *catalog.Catalog) {
				action := input.Targets[0].Spec.Actions["preview"]
				action.Artifacts = map[string]catalog.Artifact{
					"plan-report": {
						Path:      "/artifacts/plan.json",
						MediaType: infrastructure.TerraformPlanMediaType,
					},
				}
				input.Targets[0].Spec.Actions["preview"] = action
			},
			wantError: "must set sensitive: true",
		},
		{
			name: "sensitive Terraform report",
			configure: func(input *catalog.Catalog) {
				action := input.Targets[0].Spec.Actions["preview"]
				action.Artifacts = map[string]catalog.Artifact{
					"plan-report": {
						Path:      "/artifacts/plan.json",
						MediaType: infrastructure.TerraformPlanMediaType + "; charset=utf-8",
						Sensitive: true,
					},
				}
				input.Targets[0].Spec.Actions["preview"] = action
			},
		},
		{
			name: "OpenTofu report is sensitive",
			configure: func(input *catalog.Catalog) {
				action := input.Targets[0].Spec.Actions["preview"]
				action.Artifacts = map[string]catalog.Artifact{
					"plan-report": {
						Path:      "/artifacts/plan.json",
						MediaType: infrastructure.OpenTofuPlanMediaType,
					},
				}
				input.Targets[0].Spec.Actions["preview"] = action
			},
			wantError: "must set sensitive: true",
		},
		{
			name: "sensitive OpenTofu report",
			configure: func(input *catalog.Catalog) {
				action := input.Targets[0].Spec.Actions["preview"]
				action.Artifacts = map[string]catalog.Artifact{
					"plan-report": {
						Path:      "/artifacts/plan.json",
						MediaType: infrastructure.OpenTofuPlanMediaType + "; charset=utf-8",
						Sensitive: true,
					},
				}
				input.Targets[0].Spec.Actions["preview"] = action
			},
		},
		{
			name: "undefined source action",
			configure: func(input *catalog.Catalog) {
				addPreviewAndApply(input)
				action := input.Targets[0].Spec.Actions["apply"]
				plan := action.Inputs["plan"]
				plan.Artifact.FromAction = "missing"
				action.Inputs["plan"] = plan
				input.Targets[0].Spec.Actions["apply"] = action
			},
			wantError: "references undefined action",
		},
		{
			name: "missing source artifact",
			configure: func(input *catalog.Catalog) {
				addPreviewAndApply(input)
				preview := input.Targets[0].Spec.Actions["preview"]
				preview.Artifacts = nil
				input.Targets[0].Spec.Actions["preview"] = preview
			},
			wantError: "references missing artifact",
		},
		{
			name: "invalid compatibility",
			configure: func(input *catalog.Catalog) {
				addPreviewAndApply(input)
				action := input.Targets[0].Spec.Actions["apply"]
				plan := action.Inputs["plan"]
				plan.Artifact.Compatibility = "latest"
				action.Inputs["plan"] = plan
				input.Targets[0].Spec.Actions["apply"] = action
			},
			wantError: "compatibility must be",
		},
		{
			name: "input and artifact path collision",
			configure: func(input *catalog.Catalog) {
				addPreviewAndApply(input)
				action := input.Targets[0].Spec.Actions["apply"]
				action.Artifacts = map[string]catalog.Artifact{
					"result": {Path: "/slipramp/inputs/plan.tfplan"},
				}
				input.Targets[0].Spec.Actions["apply"] = action
			},
			wantError: "mountPath conflicts with artifact",
		},
	}

	runValidationTests(t, tests)
}

func TestValidateOperatorFacingMetadata(t *testing.T) {
	t.Parallel()

	tests := []validationTest{
		{
			name: "complete",
			configure: func(input *catalog.Catalog) {
				action := input.Targets[0].Spec.Actions["preview"]
				action.Title = "Preview infrastructure"
				action.Description = "Shows the proposed infrastructure changes."
				action.DocumentationURL = "https://docs.example.com/actions/preview"
				action.Parameters = map[string]catalog.Parameter{
					"environment": {
						Title:       "Environment",
						Description: "Environment to inspect.",
						Type:        catalog.ParameterTypeString,
						Argument:    &catalog.ParameterArgument{},
					},
				}
				action.Artifacts = map[string]catalog.Artifact{
					"plan": {Description: "Portable execution plan.", Path: "/artifacts/plan"},
				}
				input.Targets[0].Spec.Actions["preview"] = action
			},
		},
		{
			name: "multiline action title",
			configure: func(input *catalog.Catalog) {
				action := input.Targets[0].Spec.Actions["preview"]
				action.Title = "Preview\nchanges"
				input.Targets[0].Spec.Actions["preview"] = action
			},
			wantError: "must be a single line",
		},
		{
			name: "action description too long",
			configure: func(input *catalog.Catalog) {
				action := input.Targets[0].Spec.Actions["preview"]
				action.Description = strings.Repeat("x", catalog.PresentationDescriptionMaxLength+1)
				input.Targets[0].Spec.Actions["preview"] = action
			},
			wantError: "must not exceed 2000 characters",
		},
		{
			name: "relative documentation URL",
			configure: func(input *catalog.Catalog) {
				action := input.Targets[0].Spec.Actions["preview"]
				action.DocumentationURL = "/docs/preview"
				input.Targets[0].Spec.Actions["preview"] = action
			},
			wantError: "must be an absolute HTTP or HTTPS URL",
		},
		{
			name: "parameter title too long",
			configure: func(input *catalog.Catalog) {
				action := input.Targets[0].Spec.Actions["preview"]
				action.Parameters = map[string]catalog.Parameter{
					"environment": {
						Title:    strings.Repeat("x", catalog.PresentationTitleMaxLength+1),
						Type:     catalog.ParameterTypeString,
						Argument: &catalog.ParameterArgument{},
					},
				}
				input.Targets[0].Spec.Actions["preview"] = action
			},
			wantError: "must not exceed 200 characters",
		},
		{
			name: "artifact description whitespace",
			configure: func(input *catalog.Catalog) {
				action := input.Targets[0].Spec.Actions["preview"]
				action.Artifacts = map[string]catalog.Artifact{
					"plan": {Description: " plan output", Path: "/artifacts/plan"},
				}
				input.Targets[0].Spec.Actions["preview"] = action
			},
			wantError: "must not have leading or trailing whitespace",
		},
	}

	runValidationTests(t, tests)
}

func TestValidateTriggers(t *testing.T) {
	t.Parallel()

	addTrigger := func(input *catalog.Catalog, trigger catalog.Trigger) {
		input.Targets[0].Spec.Watch = []string{"infrastructure/network/**"}
		action := input.Targets[0].Spec.Actions["preview"]
		action.Triggers = append(action.Triggers, trigger)
		input.Targets[0].Spec.Actions["preview"] = action
	}

	tests := []validationTest{
		{
			name: "Git trigger",
			configure: func(input *catalog.Catalog) {
				addTrigger(input, catalog.Trigger{Name: "reconcile-on-change", Git: &catalog.GitTrigger{}})
			},
		},
		{
			name: "review required",
			configure: func(input *catalog.Catalog) {
				addTrigger(input, catalog.Trigger{
					Name:   "reconcile-on-change",
					Git:    &catalog.GitTrigger{},
					Review: catalog.ReviewRequired,
				})
			},
		},
		{
			name: "scheduled trigger",
			configure: func(input *catalog.Catalog) {
				addTrigger(input, catalog.Trigger{
					Name:     "nightly-preview",
					Schedule: &catalog.ScheduleTrigger{Cron: "0 3 * * *"},
				})
			},
		},
		{
			name: "invalid scheduled cron field count",
			configure: func(input *catalog.Catalog) {
				addTrigger(input, catalog.Trigger{
					Name:     "nightly-preview",
					Schedule: &catalog.ScheduleTrigger{Cron: "0 3 * * * *"},
				})
			},
			wantError: "invalid five-field cron expression",
		},
		{
			name: "scheduled cron timezone rejected",
			configure: func(input *catalog.Catalog) {
				addTrigger(input, catalog.Trigger{
					Name:     "nightly-preview",
					Schedule: &catalog.ScheduleTrigger{Cron: "CRON_TZ=America/Denver 0 3 * * *"},
				})
			},
			wantError: "expected exactly five fields",
		},
		{
			name: "invalid scheduled cron value",
			configure: func(input *catalog.Catalog) {
				addTrigger(input, catalog.Trigger{
					Name:     "nightly-preview",
					Schedule: &catalog.ScheduleTrigger{Cron: "60 3 * * *"},
				})
			},
			wantError: "end of range (60) above maximum (59)",
		},
		{
			name: "trigger variant exclusivity",
			configure: func(input *catalog.Catalog) {
				addTrigger(input, catalog.Trigger{
					Name:     "ambiguous",
					Git:      &catalog.GitTrigger{},
					Schedule: &catalog.ScheduleTrigger{Cron: "0 3 * * *"},
				})
			},
			wantError: "must declare exactly one of git, dependency, schedule, or pullRequest",
		},
		{
			name: "scheduled review rejected",
			configure: func(input *catalog.Catalog) {
				addTrigger(input, catalog.Trigger{
					Name:     "nightly-preview",
					Schedule: &catalog.ScheduleTrigger{Cron: "0 3 * * *"},
					Review:   catalog.ReviewRequired,
				})
			},
			wantError: "Review requires a Git or dependency trigger",
		},
		{
			name: "invalid review",
			configure: func(input *catalog.Catalog) {
				addTrigger(input, catalog.Trigger{
					Name:   "reconcile-on-change",
					Git:    &catalog.GitTrigger{},
					Review: "optional",
				})
			},
			wantError: `review must be "required" when set`,
		},
		{
			name: "invalid name",
			configure: func(input *catalog.Catalog) {
				addTrigger(input, catalog.Trigger{Name: "Not Valid", Git: &catalog.GitTrigger{}})
			},
			wantError: "trigger name",
		},
		{
			name: "duplicate name",
			configure: func(input *catalog.Catalog) {
				trigger := catalog.Trigger{Name: "reconcile", Git: &catalog.GitTrigger{}}
				addTrigger(input, trigger)
				addTrigger(input, trigger)
			},
			wantError: "is duplicated",
		},
		{
			name: "pull request preview",
			configure: func(input *catalog.Catalog) {
				addTrigger(input, catalog.Trigger{Name: "on-pr", PullRequest: &catalog.PullRequestTrigger{}})
			},
		},
		{
			name: "pull request reconcile rejected",
			configure: func(input *catalog.Catalog) {
				addTrigger(input, catalog.Trigger{Name: "on-pr", PullRequest: &catalog.PullRequestTrigger{}})
				a := input.Targets[0].Spec.Actions["preview"]
				a.Intent = catalog.ActionIntentReconcile
				input.Targets[0].Spec.Actions["preview"] = a
			},
			wantError: "requires a single-command preview Action",
		},
		{
			name: "missing source",
			configure: func(input *catalog.Catalog) {
				addTrigger(input, catalog.Trigger{Name: "reconcile"})
			},
			wantError: "must declare exactly one of git, dependency, schedule, or pullRequest",
		},
		{
			name: "empty watch",
			configure: func(input *catalog.Catalog) {
				addTrigger(input, catalog.Trigger{Name: "reconcile", Git: &catalog.GitTrigger{}})
				input.Targets[0].Spec.Watch = nil
			},
			wantError: "requires target watch patterns",
		},
		{
			name: "required parameter missing",
			configure: func(input *catalog.Catalog) {
				addTrigger(input, catalog.Trigger{Name: "reconcile", Git: &catalog.GitTrigger{}})
				action := input.Targets[0].Spec.Actions["preview"]
				action.Parameters = map[string]catalog.Parameter{
					"region": {
						Type:     catalog.ParameterTypeString,
						Required: true,
						Argument: &catalog.ParameterArgument{},
					},
				}
				input.Targets[0].Spec.Actions["preview"] = action
			},
			wantError: `required parameter "region" was not supplied`,
		},
		{
			name: "undeclared parameter",
			configure: func(input *catalog.Catalog) {
				addTrigger(input, catalog.Trigger{
					Name:       "reconcile",
					Git:        &catalog.GitTrigger{},
					Parameters: map[string]any{"region": "us-west-2"},
				})
			},
			wantError: `parameter "region" is not declared by the action`,
		},
		{
			name: "scheduled static parameters",
			configure: func(input *catalog.Catalog) {
				action := input.Targets[0].Spec.Actions["preview"]
				action.Parameters = map[string]catalog.Parameter{
					"refresh": {
						Type:        catalog.ParameterTypeBoolean,
						Environment: "TF_REFRESH",
					},
				}
				input.Targets[0].Spec.Actions["preview"] = action
				addTrigger(input, catalog.Trigger{
					Name:       "nightly-preview",
					Schedule:   &catalog.ScheduleTrigger{Cron: "0 3 * * *"},
					Parameters: map[string]any{"refresh": true},
				})
			},
		},
		{
			name: "artifact inputs",
			configure: func(input *catalog.Catalog) {
				addPreviewAndApply(input)
				input.Targets[0].Spec.Watch = []string{"infrastructure/network/**"}
				action := input.Targets[0].Spec.Actions["apply"]
				action.Triggers = []catalog.Trigger{{Name: "apply", Git: &catalog.GitTrigger{}}}
				input.Targets[0].Spec.Actions["apply"] = action
			},
			wantError: "cannot invoke an action with artifact inputs",
		},
		{
			name: "scheduled artifact inputs",
			configure: func(input *catalog.Catalog) {
				addPreviewAndApply(input)
				action := input.Targets[0].Spec.Actions["apply"]
				action.Triggers = []catalog.Trigger{{
					Name:     "nightly-apply",
					Schedule: &catalog.ScheduleTrigger{Cron: "0 3 * * *"},
				}}
				input.Targets[0].Spec.Actions["apply"] = action
			},
			wantError: "cannot invoke an action with artifact inputs",
		},
	}

	runValidationTests(t, tests)
}

func TestValidateRejectsActionRequestAbovePlacementLimit(t *testing.T) {
	t.Parallel()

	input := validCatalog()
	action := input.Targets[0].Spec.Actions["preview"]
	action.Resources.Requests = map[string]string{"memory": "2Gi"}
	input.Targets[0].Spec.Actions["preview"] = action

	placements, err := placement.NewSet(map[string]placement.Config{
		"infrastructure-admin": {
			ClusterName:  "colo",
			JobNamespace: "slipramp-runs",
			Resources: placement.ResourceRequirements{
				Limits: map[string]string{"memory": "1Gi"},
			},
		},
	})
	if err != nil {
		t.Fatalf("placement.NewSet() error = %v", err)
	}

	testcheck.ErrorContains(
		t,
		catalogValidationError(input, placements),
		"action \"preview\" execution resource request \"memory\" must not exceed its limit",
	)
}

func addPreviewAndApply(input *catalog.Catalog) {
	preview := input.Targets[0].Spec.Actions["preview"]
	preview.Artifacts = map[string]catalog.Artifact{
		"plan": {
			Path:      "/slipramp/artifacts/plan.tfplan",
			MediaType: "application/vnd.hashicorp.terraform.plan",
			Sensitive: true,
		},
	}
	input.Targets[0].Spec.Actions["preview"] = preview
	input.Targets[0].Spec.Actions["apply"] = catalog.Action{
		Intent:  "reconcile",
		Command: []string{"terraform", "apply", "/slipramp/inputs/plan.tfplan"},
		Inputs: map[string]catalog.Input{
			"plan": {
				Artifact: &catalog.ArtifactReference{
					FromAction: "preview",
				},
				MountPath: "/slipramp/inputs/plan.tfplan",
			},
		},
	}
}
