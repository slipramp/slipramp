package handler

import (
	"testing"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/api"
	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/run"
)

func TestRunResponseTimeout(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name      string
		action    string
		placement string
		want      string
	}{
		{name: "action overrides placement", action: "15m", placement: "1h", want: "15m"},
		{name: "placement default", placement: "1h", want: "1h"},
		{name: "no timeout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response, err := runResponse(run.Run{
				Phase: run.PhaseQueued,
				Snapshot: run.Snapshot{
					Action:    catalog.EffectiveAction{Timeout: tc.action},
					Placement: run.PlacementSnapshot{Timeout: tc.placement},
				},
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if response.Timeout == nil {
				if tc.want != "" {
					t.Errorf("timeout is missing, want %q", tc.want)
				}
			} else if tc.want == "" || *response.Timeout != tc.want {
				t.Errorf("unexpected timeout %q for %s", *response.Timeout, tc.name)
			}
		})
	}
}

func TestAPIRunSourceIncludesPromotionBacklink(t *testing.T) {
	t.Parallel()

	promotionID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1312")
	response := apiRunSource(run.Source{
		Type: run.SourceTypePromotion,
		Promotion: &run.PromotionRunSource{
			PromotionID: promotionID,
		},
	}, "")
	if response.Type != api.RunSourceTypePromotion || response.Promotion == nil ||
		response.Promotion.PromotionID != promotionID {
		t.Errorf("API Run source = %#v", response)
	}
}

func TestAPIRunSourceLinksPullRequest(t *testing.T) {
	t.Parallel()

	source := run.Source{Type: run.SourceTypePullRequest, PullRequest: &run.PullRequestRunSource{Number: 16}}
	for _, cloneURL := range []string{
		"https://github.com/example/infra.git",
		"git@github.com:example/infra.git",
		"ssh://git@github.com/example/infra.git",
	} {
		pr := apiRunSource(source, cloneURL).PullRequest
		if pr == nil || pr.URL == nil || *pr.URL != "https://github.com/example/infra/pull/16" {
			t.Errorf("PR source for %q = %#v", cloneURL, pr)
		}
	}
}

func TestAPIExecutionImagesIncludesRecordedProvenance(t *testing.T) {
	t.Parallel()

	action := "registry.example.com/tools@sha256:action"
	checkout := "registry.example.com/checkout@sha256:checkout"
	harness := "registry.example.com/harness@sha256:harness"
	response := apiExecutionImages(run.ExecutionImages{
		Action:   &action,
		Checkout: &checkout,
		Harness:  &harness,
	})
	if response == nil || response.Action == nil || *response.Action != action ||
		response.Checkout == nil || *response.Checkout != checkout ||
		response.Harness == nil || *response.Harness != harness {
		t.Errorf("API execution images = %#v", response)
	}
	if empty := apiExecutionImages(run.ExecutionImages{}); empty != nil {
		t.Errorf("empty API execution images = %#v, want nil", empty)
	}
}

func TestRunArtifactLinksUseFrozenDeclarations(t *testing.T) {
	t.Parallel()

	outputs := map[string]catalog.Artifact{"plan": {Path: "/saved", Description: "Binary execution plan."}}
	artifactID := uuid.New()
	for name, producer := range map[string]catalog.Action{
		"command": {Intent: catalog.ActionIntentPreview, Command: []string{"preview"}, Artifacts: outputs},
		"phased": {Intent: catalog.ActionIntentOperation, Phases: &catalog.ActionPhases{
			Plan:  catalog.PlanPhase{Command: []string{"plan"}, Artifacts: outputs},
			Apply: catalog.ApplyPhase{Command: []string{"apply"}},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			target := catalog.Target{Spec: catalog.TargetSpec{Actions: map[string]catalog.Action{
				"produce": producer,
				"apply": {
					Intent: "reconcile",
					Title:  "Apply approved plan",
					Inputs: map[string]catalog.Input{
						"arn":  {TargetOutput: &catalog.TargetOutputReference{Target: "iam", Action: "apply"}},
						"plan": {Artifact: &catalog.ArtifactReference{FromAction: "produce"}},
					},
				},
				"apply-with-approval": {
					Parameters: map[string]catalog.Parameter{
						"ticket": {Type: catalog.ParameterTypeString, Required: true},
					},
					Inputs: map[string]catalog.Input{
						"plan": {Artifact: &catalog.ArtifactReference{FromAction: "produce"}},
					},
				},
				"deploy": {
					Parameters: map[string]catalog.Parameter{
						"force": {Type: catalog.ParameterTypeBoolean},
					},
					Inputs: map[string]catalog.Input{
						"plan": {Artifact: &catalog.ArtifactReference{FromAction: "produce"}},
					},
				},
				"combine": {
					Inputs: map[string]catalog.Input{
						"plan":  {Artifact: &catalog.ArtifactReference{FromAction: "produce"}},
						"state": {Artifact: &catalog.ArtifactReference{FromAction: "inspect"}},
					},
				},
			}}}
			action, _ := target.EffectiveAction("produce")
			record := run.Run{CommitSHA: "base", Snapshot: run.Snapshot{Target: target, Action: action, CatalogCommitSHA: "base"}}
			consumers := runArtifactConsumers(record)
			record.CommitSHA = "pr-head"
			if advertised := runArtifactConsumers(record); len(advertised) > 0 {
				t.Fatal("off-branch plan advertised apply")
			}
			if len(consumers) != 1 || len(consumers["plan"]) != 2 {
				t.Fatalf("plan consumers = %#v", consumers)
			}
			first, second := consumers["plan"][0], consumers["plan"][1]
			if first.Action != "apply" || first.ActionTitle == nil || *first.ActionTitle != "Apply approved plan" ||
				second.Action != "deploy" {
				t.Errorf("plan consumers = %#v", consumers["plan"])
			}

			apply, _ := target.EffectiveAction("apply")
			inputs := runInputResponse(run.Snapshot{
				Target: target, Action: apply,
				Inputs: map[string]run.ArtifactInput{"plan": {ArtifactID: artifactID, Name: "plan"}, "arn": {Name: "arn"}},
			}, nil)
			input := inputs["plan"]
			if !input.RequiresSelection || input.ArtifactID != artifactID ||
				input.Description == nil || *input.Description != outputs["plan"].Description {
				t.Errorf("bound input = %#v", input)
			}
			published := inputs["arn"]
			if published.RequiresSelection || published.TargetOutput == nil || published.TargetOutput.Name == nil ||
				*published.TargetOutput.Name != "arn" {
				t.Errorf("published input = %#v", published)
			}
		})
	}
}
