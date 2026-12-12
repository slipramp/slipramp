package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/api"
	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/productidentity"
	"github.com/slipramp/slipramp/internal/run"
)

func TestCatalogTriggersResponseProjectsGitAndScheduleVariants(t *testing.T) {
	t.Parallel()

	response, err := catalogTriggersResponse([]catalog.Trigger{
		{Name: "on-change", Git: &catalog.GitTrigger{}},
		{
			Name:       "nightly-preview",
			Schedule:   &catalog.ScheduleTrigger{Cron: "0 3 * * *"},
			Parameters: map[string]any{"refresh": true},
		},
	})
	if err != nil {
		t.Fatalf("catalogTriggersResponse() error = %v", err)
	}
	if response == nil || len(*response) != 2 || (*response)[0].Git == nil ||
		(*response)[0].Schedule != nil || (*response)[1].Git != nil ||
		(*response)[1].Schedule == nil || (*response)[1].Schedule.Cron != "0 3 * * *" ||
		(*response)[1].Parameters == nil {
		t.Errorf("trigger response = %#v", response)
	}
}

func TestGetRepositoryCatalogReturnsActiveRevision(t *testing.T) {
	t.Parallel()

	repositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1200")
	revisionID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1201")
	createdAt := time.Date(2026, time.October, 16, 12, 0, 0, 0, time.UTC)
	commitSHA := "0123456789abcdef0123456789abcdef01234567"
	desiredCommitSHA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	catalogs := &recordingCatalogService{
		targetStates: map[string]catalog.TargetState{
			"network": {DesiredCommitSHA: desiredCommitSHA},
		},
		revision: catalog.Revision{
			ID:        revisionID,
			CommitSHA: commitSHA,
			CreatedAt: createdAt,
			Catalog: catalog.Catalog{
				Runtimes: []catalog.Runtime{{
					APIVersion: catalog.APIVersion,
					Kind:       catalog.RuntimeKind,
					Metadata: catalog.Metadata{
						Name:  "terraform",
						Title: "Terraform",
					},
					Spec: catalog.RuntimeSpec{
						Image: "hashicorp/terraform:1.14.3",
					},
					Source: catalog.Source{
						Path:     ".slipramp/catalog.yaml",
						Document: 1,
					},
				}},
				Targets: []catalog.Target{{
					APIVersion: catalog.APIVersion,
					Kind:       catalog.TargetKind,
					Metadata: catalog.Metadata{
						Name:  "network",
						Title: "Home network",
					},
					Spec: catalog.TargetSpec{
						Runtime:   "terraform",
						Placement: "infrastructure",
						Actions: map[string]catalog.Action{
							"deploy": {
								Intent:  "reconcile",
								Command: []string{"deploy"},
								Inputs: map[string]catalog.Input{
									"plan": {Artifact: &catalog.ArtifactReference{FromAction: "preview"}},
									"arn":  {TargetOutput: &catalog.TargetOutputReference{Target: "iam", Action: "apply"}},
								},
							},
							"preview": {
								Title:            "Preview changes",
								Description:      "Creates a Terraform plan.",
								DocumentationURL: "https://docs.example.com/actions/preview",
								Intent:           "preview",
								Command:          []string{"terraform", "plan"},
								Gates:            []string{"network-idle"},
								Parameters: map[string]catalog.Parameter{
									"workspace": {
										Title:       "Workspace",
										Description: "Terraform workspace to preview.",
										Type:        catalog.ParameterTypeString,
										Argument:    &catalog.ParameterArgument{},
									},
								},
								Artifacts: map[string]catalog.Artifact{
									"plan": {
										Description: "Binary Terraform execution plan.",
										Path:        "plan.tfplan",
									},
								},
							},
						},
					},
					Source: catalog.Source{
						Path:     ".slipramp/catalog.yaml",
						Document: 2,
					},
				}},
			},
		},
	}
	request := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodGet,
		"/api/v1/repositories/"+repositoryID.String()+"/catalog",
		nil,
	)
	response := httptest.NewRecorder()

	newAdminTestHandler(&recordingClusterService{}, nil, nil, catalogs, nil, nil, nil).ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}

	var body api.CatalogRevision
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if catalogs.repositoryID != repositoryID {
		t.Errorf("repository ID = %s, want %s", catalogs.repositoryID, repositoryID)
	}
	if body.ID != revisionID || body.Commit.Sha != commitSHA ||
		!body.CreatedAt.Equal(createdAt) {
		t.Errorf("catalog revision = %#v", body)
	}
	if len(body.Runtimes) != 1 ||
		body.Runtimes[0].Metadata.Name != "terraform" ||
		body.Runtimes[0].Spec.Image != "hashicorp/terraform:1.14.3" {
		t.Errorf("catalog runtimes = %#v", body.Runtimes)
	}
	if len(body.Targets) != 1 ||
		body.Targets[0].Metadata.Name != "network" ||
		body.Targets[0].Status.DesiredCommit.Sha != desiredCommitSHA ||
		len(*body.Targets[0].Spec.Actions["preview"].Command) != 2 ||
		body.Targets[0].Spec.Actions["preview"].Artifacts == nil {
		t.Errorf("catalog targets = %#v", body.Targets)
	}
	definition := body.Targets[0]
	if len(definition.Status.ManualInputs) != 1 || !slices.Equal(definition.Status.ManualInputs["deploy"], []string{"plan"}) {
		t.Errorf("manual inputs = %v", definition.Status.ManualInputs)
	}
	arn := (*definition.Spec.Actions["deploy"].Inputs)["arn"]
	if arn.MountPath != nil || arn.TargetOutput == nil || arn.TargetOutput.Name != nil {
		t.Errorf("authored input = %#v", arn)
	}
	preview := definition.Spec.Actions["preview"]
	if preview.Intent != api.ActionIntentPreview || preview.Title == nil || *preview.Title != "Preview changes" ||
		preview.Description == nil || *preview.Description != "Creates a Terraform plan." ||
		preview.DocumentationURL == nil ||
		*preview.DocumentationURL != "https://docs.example.com/actions/preview" ||
		preview.Parameters == nil || (*preview.Parameters)["workspace"].Title == nil ||
		*(*preview.Parameters)["workspace"].Title != "Workspace" ||
		preview.Artifacts == nil || (*preview.Artifacts)["plan"].Description == nil ||
		*(*preview.Artifacts)["plan"].Description != "Binary Terraform execution plan." ||
		preview.Gates == nil || len(*preview.Gates) != 1 || (*preview.Gates)[0] != "network-idle" {
		t.Errorf("catalog operator metadata = %#v", preview)
	}
}

func TestExplainTargetActionReturnsAuthoritativeExplanation(t *testing.T) {
	t.Parallel()

	targetID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1202")
	catalogs := &recordingCatalogService{
		explanation: catalog.Explanation{
			SchemaVersion: 4,
			Level:         catalog.ValidationLevelDeployment,
			Intent:        catalog.ExplainedValue[string]{Value: "preview", Resolved: true},
			Process: catalog.ProcessExplanation{
				WorkingDirectory: catalog.ExplainedValue[string]{
					Value:    "/workspace/infrastructure/network",
					Resolved: true,
				},
			},
			Runtime: catalog.RuntimeExplanation{
				Image: catalog.ExplainedValue[string]{Value: "example.com/tools:1", Resolved: true},
			},
			Placement: catalog.PlacementExplanation{
				Cluster: catalog.ExplainedValue[string]{Value: "colo", Resolved: true},
			},
		},
	}
	request := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodGet,
		"/api/v1/targets/"+targetID.String()+"/actions/preview/explanation",
		nil,
	)
	response := httptest.NewRecorder()

	newAdminTestHandler(&recordingClusterService{}, nil, nil, catalogs, nil, nil, nil).
		ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusOK, response.Body.String())
	}
	if catalogs.explainCalls != 1 || catalogs.targetID != targetID || catalogs.actionName != "preview" {
		t.Errorf(
			"explanation request = (%d, %s, %q)",
			catalogs.explainCalls,
			catalogs.targetID,
			catalogs.actionName,
		)
	}

	var body catalog.Explanation
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Level != catalog.ValidationLevelDeployment || body.Intent.Value != "preview" ||
		body.Process.WorkingDirectory.Value != "/workspace/infrastructure/network" ||
		body.Runtime.Image.Value != "example.com/tools:1" ||
		body.Placement.Cluster.Value != "colo" {
		t.Errorf("explanation = %#v", body)
	}
}

func TestExplainTargetActionRequiresProductAuthentication(t *testing.T) {
	t.Parallel()

	targetID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1202")
	catalogs := &recordingCatalogService{}
	httpHandler := NewHTTP(
		Dependencies{
			Catalogs: catalogs,
			ProductAuthentication: &recordingProductAuthenticationService{
				authenticationErr: productidentity.ErrUnauthenticated,
			},
		},
		HTTPOptions{},
	)
	request := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodGet,
		"/api/v1/targets/"+targetID.String()+"/actions/preview/explanation",
		nil,
	)
	response := httptest.NewRecorder()

	httpHandler.ServeHTTP(response, request)

	assertProblem(t, response, http.StatusUnauthorized)
	if catalogs.explainCalls != 0 {
		t.Errorf("explanation calls = %d, want 0", catalogs.explainCalls)
	}
}

func TestExplainTargetActionMapsExpectedFailures(t *testing.T) {
	t.Parallel()

	targetID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1202")
	tests := []struct {
		name       string
		path       string
		err        error
		wantStatus int
		wantCalls  int
	}{
		{
			name:       "invalid target identity",
			path:       "/api/v1/targets/not-a-uuid/actions/preview/explanation",
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "invalid action name",
			path:       "/api/v1/targets/" + targetID.String() + "/actions/INVALID/explanation",
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "missing action",
			path:       "/api/v1/targets/" + targetID.String() + "/actions/missing/explanation",
			err:        catalog.ErrActionNotFound,
			wantStatus: http.StatusNotFound,
			wantCalls:  1,
		},
		{
			name:       "persistence failure",
			path:       "/api/v1/targets/" + targetID.String() + "/actions/preview/explanation",
			err:        errors.New("database unavailable"),
			wantStatus: http.StatusInternalServerError,
			wantCalls:  1,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			catalogs := &recordingCatalogService{explainErr: test.err}
			request := httptest.NewRequestWithContext(context.Background(), http.MethodGet, test.path, nil)
			response := httptest.NewRecorder()

			newAdminTestHandler(&recordingClusterService{}, nil, nil, catalogs, nil, nil, nil).
				ServeHTTP(response, request)

			assertProblem(t, response, test.wantStatus)
			if catalogs.explainCalls != test.wantCalls {
				t.Errorf("explanation calls = %d, want %d", catalogs.explainCalls, test.wantCalls)
			}
		})
	}
}

func TestListTargetsReturnsPaginatedSummaries(t *testing.T) {
	t.Parallel()

	repositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1200")
	revisionID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1201")
	targetID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1202")
	commitSHA := "0123456789abcdef0123456789abcdef01234567"
	catalogs := &recordingCatalogService{
		targets: catalog.TargetList{
			Total: 3,
			Items: []catalog.TargetSummary{{
				ID:                targetID,
				RepositoryID:      repositoryID,
				RepositoryName:    "infrastructure",
				CatalogRevisionID: revisionID,
				CatalogCommitSHA:  commitSHA,
				DesiredCommitSHA:  commitSHA,
				Target: catalog.Target{
					Metadata: catalog.Metadata{
						Name:  "network",
						Title: "Home network",
					},
					Spec: catalog.TargetSpec{
						Runtime:   "terraform",
						Placement: "infrastructure",
						Actions: map[string]catalog.Action{
							"sync":    {Intent: "reconcile"},
							"preview": {Intent: "preview"},
						},
					},
				},
			}},
		},
	}
	request := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodGet,
		"/api/v1/targets?repositoryId="+repositoryID.String()+
			"&runtime=terraform&placement=infrastructure&q=network&syncStatus=different-or-unknown&limit=1&offset=2",
		nil,
	)
	response := httptest.NewRecorder()

	newAdminTestHandler(&recordingClusterService{}, nil, nil, catalogs, nil, nil, nil).ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}

	var body api.TargetSummaryList
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if catalogs.listCalls != 1 || catalogs.filter.RepositoryID == nil ||
		*catalogs.filter.RepositoryID != repositoryID ||
		catalogs.filter.Query != "network" || catalogs.filter.Runtime != "terraform" ||
		catalogs.filter.Placement != "infrastructure" || catalogs.filter.SyncStatus != "different-or-unknown" ||
		catalogs.filter.Limit != 1 ||
		catalogs.filter.Offset != 2 {
		t.Errorf("target filter = %#v", catalogs.filter)
	}
	if body.Total != 3 || body.Limit != 1 || body.Offset != 2 || len(body.Items) != 1 {
		t.Fatalf("target list = %#v", body)
	}
	item := body.Items[0]
	if item.ID != targetID || item.Name != "network" || item.Title == nil || *item.Title != "Home network" ||
		item.RepositoryName != "infrastructure" ||
		!slices.Equal(item.Actions, []string{"preview", "sync"}) {
		t.Errorf("target summary = %#v", item)
	}
}

func TestGetTargetReturnsArchivedDefinition(t *testing.T) {
	t.Parallel()

	repositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1200")
	revisionID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1201")
	targetID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1202")
	archivedAt := time.Date(2026, time.October, 24, 12, 0, 0, 0, time.UTC)
	commitSHA := "0123456789abcdef0123456789abcdef01234567"
	catalogs := &recordingCatalogService{target: catalog.TargetSummary{
		ID:                targetID,
		RepositoryID:      repositoryID,
		RepositoryName:    "infrastructure",
		CatalogRevisionID: revisionID,
		CatalogCommitSHA:  commitSHA,
		DesiredCommitSHA:  commitSHA,
		ArchivedAt:        &archivedAt,
		Target: catalog.Target{
			APIVersion: catalog.APIVersion,
			Kind:       catalog.TargetKind,
			Metadata:   catalog.Metadata{Name: "network", Title: "Home network"},
			Spec: catalog.TargetSpec{Actions: map[string]catalog.Action{
				"preview": {Intent: "preview", Command: []string{"terraform", "plan"}},
			}},
		},
	}}
	request := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodGet,
		"/api/v1/targets/"+targetID.String(),
		nil,
	)
	response := httptest.NewRecorder()

	newAdminTestHandler(&recordingClusterService{}, nil, nil, catalogs, nil, nil, nil).
		ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusOK, response.Body.String())
	}
	if catalogs.targetID != targetID {
		t.Errorf("Target ID = %s, want %s", catalogs.targetID, targetID)
	}
	var body api.Target
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.ID != targetID || body.RepositoryID != repositoryID ||
		body.RepositoryName != "infrastructure" || body.CatalogRevisionID != revisionID ||
		body.ArchivedAt == nil || !body.ArchivedAt.Equal(archivedAt) || body.HasDependencies ||
		body.Definition.Metadata.Name != "network" || body.CatalogCommit.Sha != commitSHA {
		t.Errorf("Target response = %#v", body)
	}
}

func TestCatalogReadsReportUnclassifiedStoredActions(t *testing.T) {
	t.Parallel()

	targetID, repositoryID := uuid.New(), uuid.New()
	target := catalog.Target{
		Metadata: catalog.Metadata{Name: "network"},
		Spec: catalog.TargetSpec{Actions: map[string]catalog.Action{
			"plan": {Command: []string{"terraform", "plan"}},
		}},
	}
	catalogs := &recordingCatalogService{
		target:     catalog.TargetSummary{ID: targetID, RepositoryID: repositoryID, Target: target},
		revision:   catalog.Revision{Catalog: catalog.Catalog{Targets: []catalog.Target{target}}},
		explainErr: catalog.ErrInvalidActionIntent,
	}
	handler := newAdminTestHandler(&recordingClusterService{}, nil, nil, catalogs, nil, nil, nil)
	for _, path := range []string{
		"/api/v1/targets/" + targetID.String(),
		"/api/v1/targets/" + targetID.String() + "/actions/plan/explanation",
		"/api/v1/repositories/" + repositoryID.String() + "/catalog",
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
		assertProblem(t, response, http.StatusConflict)
	}
}

func TestGetTargetExposesLatestSyncFailureAndMatchingSuccess(t *testing.T) {
	t.Parallel()

	repositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1200")
	revisionID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1201")
	targetID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1202")
	attemptedRunID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1203")
	successfulRunID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1204")
	commitSHA := "0123456789abcdef0123456789abcdef01234567"
	failed := string(run.OutcomeFailed)
	succeeded := string(run.OutcomeSucceeded)
	finished := string(run.PhaseFinished)
	createdAt := time.Date(2026, time.October, 25, 12, 0, 0, 0, time.UTC)
	assignedAt := createdAt.Add(time.Minute)
	finishedAt := assignedAt.Add(time.Minute)
	successfulFinishedAt := finishedAt.Add(-time.Hour)
	catalogs := &recordingCatalogService{target: catalog.TargetSummary{
		ID:                targetID,
		RepositoryID:      repositoryID,
		RepositoryName:    "infrastructure",
		CatalogRevisionID: revisionID,
		CatalogCommitSHA:  commitSHA,
		DesiredCommitSHA:  commitSHA,
		HasDependencies:   true,
		LastAttemptedSync: &catalog.SyncRunCheckpoint{
			RunID:              attemptedRunID,
			RelevanceCommitSHA: &commitSHA,
			Phase:              finished,
			Outcome:            &failed,
			CreatedAt:          createdAt,
			AssignedAt:         assignedAt,
			FinishedAt:         &finishedAt,
		},
		LastSuccessfulSync: &catalog.SyncRunCheckpoint{
			RunID:              successfulRunID,
			RelevanceCommitSHA: &commitSHA,
			Phase:              finished,
			Outcome:            &succeeded,
			CreatedAt:          createdAt.Add(-time.Hour),
			AssignedAt:         assignedAt.Add(-time.Hour),
			FinishedAt:         &successfulFinishedAt,
		},
		Target: catalog.Target{
			APIVersion: catalog.APIVersion,
			Kind:       catalog.TargetKind,
			Metadata:   catalog.Metadata{Name: "network"},
			Spec: catalog.TargetSpec{Actions: map[string]catalog.Action{
				"sync": {Intent: "reconcile", Command: []string{"terraform", "apply"}},
			}},
		},
	}}
	request := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodGet,
		"/api/v1/targets/"+targetID.String(),
		nil,
	)
	response := httptest.NewRecorder()

	newAdminTestHandler(&recordingClusterService{}, nil, nil, catalogs, nil, nil, nil).
		ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusOK, response.Body.String())
	}
	var body api.Target
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !body.HasDependencies {
		t.Error("expected the Target to report dependencies")
	}
	status := body.Definition.Status.Reconciliation
	if status.Comparison != api.TargetReconciliationStatusComparisonMatched ||
		status.LastAttemptedSync == nil || status.LastAttemptedSync.RunID != attemptedRunID ||
		status.LastAttemptedSync.Outcome == nil || *status.LastAttemptedSync.Outcome != api.RunOutcomeFailed ||
		status.LastSuccessfulSync == nil || status.LastSuccessfulSync.RunID != successfulRunID ||
		status.LastSuccessfulSync.Outcome == nil || *status.LastSuccessfulSync.Outcome != api.RunOutcomeSucceeded ||
		status.LastSuccessfulSync.RelevanceCommit == nil ||
		status.LastSuccessfulSync.RelevanceCommit.Sha != commitSHA {
		t.Errorf("Target reconciliation response = %#v", status)
	}
}

func TestGetTargetMapsMissingTarget(t *testing.T) {
	t.Parallel()

	targetID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1202")
	catalogs := &recordingCatalogService{targetErr: catalog.ErrTargetNotFound}
	request := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodGet,
		"/api/v1/targets/"+targetID.String(),
		nil,
	)
	response := httptest.NewRecorder()

	newAdminTestHandler(&recordingClusterService{}, nil, nil, catalogs, nil, nil, nil).
		ServeHTTP(response, request)

	assertProblem(t, response, http.StatusNotFound)
}

func TestListTargetsRejectsInvalidFilters(t *testing.T) {
	t.Parallel()

	tests := []string{
		"/api/v1/targets?limit=0",
		"/api/v1/targets?limit=101",
		"/api/v1/targets?offset=-1",
		"/api/v1/targets?q=%20%20",
		"/api/v1/targets?runtime=%20%20",
		"/api/v1/targets?placement=INVALID_NAME",
		"/api/v1/targets?syncStatus=archived",
	}
	for _, path := range tests {
		request := httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil)
		response := httptest.NewRecorder()
		catalogs := &recordingCatalogService{}

		newAdminTestHandler(&recordingClusterService{}, nil, nil, catalogs, nil, nil, nil).ServeHTTP(response, request)

		assertProblem(t, response, http.StatusBadRequest)
		if catalogs.listCalls != 0 {
			t.Errorf("catalog service calls = %d, want 0", catalogs.listCalls)
		}
	}
}

func TestGetRepositoryCatalogMapsExpectedFailures(t *testing.T) {
	t.Parallel()

	repositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1200")
	tests := []struct {
		name          string
		path          string
		err           error
		wantStatus    int
		wantCalls     int
		privateDetail string
	}{
		{
			name:       "invalid repository identity",
			path:       "/api/v1/repositories/not-a-uuid/catalog",
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "active catalog not found",
			path:       "/api/v1/repositories/" + repositoryID.String() + "/catalog",
			err:        catalog.ErrNotFound,
			wantStatus: http.StatusNotFound,
			wantCalls:  1,
		},
		{
			name:          "persistence failure",
			path:          "/api/v1/repositories/" + repositoryID.String() + "/catalog",
			err:           errors.New("database unavailable"),
			wantStatus:    http.StatusInternalServerError,
			wantCalls:     1,
			privateDetail: "database unavailable",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			catalogs := &recordingCatalogService{err: test.err}
			request := httptest.NewRequestWithContext(context.Background(), http.MethodGet, test.path, nil)
			response := httptest.NewRecorder()

			newAdminTestHandler(
				&recordingClusterService{},
				nil,
				nil,
				catalogs,
				nil,
				nil,
				nil,
			).ServeHTTP(response, request)

			assertProblem(t, response, test.wantStatus)
			if catalogs.calls != test.wantCalls {
				t.Errorf("catalog service calls = %d, want %d", catalogs.calls, test.wantCalls)
			}
			if test.privateDetail != "" &&
				strings.Contains(response.Body.String(), test.privateDetail) {
				t.Errorf("internal error details were exposed in the problem response")
			}
		})
	}
}

type recordingCatalogService struct {
	dependencies []catalog.DependencyStatus
	calls        int
	explainCalls int
	repositoryID uuid.UUID
	targetID     uuid.UUID
	actionName   string
	revision     catalog.Revision
	targetStates map[string]catalog.TargetState
	err          error
	explanation  catalog.Explanation
	explainErr   error
	listCalls    int
	filter       catalog.TargetListFilter
	targets      catalog.TargetList
	target       catalog.TargetSummary
	targetErr    error
}

func (s *recordingCatalogService) ExplainAction(
	_ context.Context,
	targetID uuid.UUID,
	actionName string,
) (catalog.Explanation, error) {
	s.explainCalls++
	s.targetID = targetID
	s.actionName = actionName

	return s.explanation, s.explainErr
}

func (s *recordingCatalogService) GetTarget(
	_ context.Context,
	targetID uuid.UUID,
) (catalog.TargetSummary, error) {
	s.targetID = targetID

	return s.target, s.targetErr
}

func (s *recordingCatalogService) GetActive(
	_ context.Context,
	repositoryID uuid.UUID,
) (catalog.ActiveCatalog, error) {
	s.calls++
	s.repositoryID = repositoryID

	return catalog.ActiveCatalog{Revision: s.revision, TargetStates: s.targetStates}, s.err
}

func (s *recordingCatalogService) ListTargets(
	_ context.Context,
	filter catalog.TargetListFilter,
) (catalog.TargetList, error) {
	s.listCalls++
	s.filter = filter

	return s.targets, s.err
}

func (s *recordingCatalogService) GetTargetDependencies(_ context.Context, id uuid.UUID) ([]catalog.DependencyStatus, error) {
	s.targetID = id
	return s.dependencies, s.targetErr
}
