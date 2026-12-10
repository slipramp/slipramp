package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/slipramp/slipramp/internal/gate"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/api"
	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/cluster"
	"github.com/slipramp/slipramp/internal/productidentity"
	"github.com/slipramp/slipramp/internal/repository"
	"github.com/slipramp/slipramp/internal/run"
)

func TestCreateRunReturnsQueuedRun(t *testing.T) {
	t.Parallel()

	repositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1200")
	revisionID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1201")
	runID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1202")
	targetID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1203")
	principalID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1500")
	createdAt := time.Date(2026, time.October, 16, 12, 5, 0, 0, time.UTC)
	relevanceCommitSHA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	runs := &recordingRunService{
		created: run.Run{
			ID:                       runID,
			Phase:                    run.PhaseQueued,
			TargetID:                 targetID,
			RepositoryID:             repositoryID,
			CatalogRevisionID:        revisionID,
			CommitSHA:                "0123456789abcdef0123456789abcdef01234567",
			TargetRelevanceCommitSHA: &relevanceCommitSHA,
			TargetName:               "network",
			ActionName:               "preview",
			Parameters:               map[string]any{"mode": "safe", "refresh": true},
			PlacementName:            "infrastructure",
			ClusterName:              "colo",
			Snapshot: run.Snapshot{
				Action: catalog.EffectiveAction{
					Intent:           "preview",
					Title:            "Preview changes",
					Description:      "Creates a Terraform plan.",
					DocumentationURL: "https://docs.example.com/actions/preview",
				},
				Runtime: catalog.Runtime{Metadata: catalog.Metadata{Name: "terraform"}},
			},
			Source: run.Source{Type: run.SourceTypeAPI},
			CreatedBy: &productidentity.ActorSnapshot{
				PrincipalID: principalID,
				Kind:        productidentity.KindUser,
				DisplayName: "Ada Lovelace",
			},
			CreatedAt: createdAt,
		},
	}
	body := bytes.NewBufferString(`{
		"targetId":"018f90ff-9fd8-7b5f-b7e1-f32ff54c1203",
		"action":"preview",
		"parameters":{"mode":"safe","refresh":true}
	}`)
	request := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/v1/runs", body)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", "manual-network-preview")
	response := httptest.NewRecorder()

	newAdminTestHandler(&recordingClusterService{}, nil, nil, nil, runs, nil, nil).ServeHTTP(response, request)

	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusCreated, response.Body)
	}
	if runs.request.TargetID != targetID ||
		runs.request.ActionName != "preview" ||
		runs.request.Source.Type != run.SourceTypeAPI ||
		runs.request.IdempotencyKey == nil ||
		*runs.request.IdempotencyKey != "manual-network-preview" ||
		runs.request.Parameters["mode"] != "safe" ||
		runs.request.Parameters["refresh"] != true {
		t.Errorf("creation request = %#v", runs.request)
	}

	var result api.Run
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if result.ID != runID || result.Phase != api.RunPhaseQueued || result.TargetID != targetID ||
		result.CatalogRevisionID != revisionID || result.Runtime != "terraform" ||
		result.Placement != "infrastructure" || result.Cluster != "colo" ||
		!result.CreatedAt.Equal(createdAt) || result.CreatedBy == nil ||
		result.CreatedBy.PrincipalID != principalID ||
		result.CreatedBy.DisplayName != "Ada Lovelace" ||
		result.ActionTitle == nil || *result.ActionTitle != "Preview changes" ||
		result.ActionDescription == nil || *result.ActionDescription != "Creates a Terraform plan." ||
		result.ActionDocumentationURL == nil ||
		*result.ActionDocumentationURL != "https://docs.example.com/actions/preview" ||
		result.TargetRelevanceCommit == nil || result.TargetRelevanceCommit.Sha != relevanceCommitSHA {
		t.Errorf("Run response = %#v", result)
	}
	mode, err := result.Parameters["mode"].AsParameterValue0()
	if err != nil || mode != "safe" {
		t.Errorf("mode parameter = %q, error = %v", mode, err)
	}
}

func TestAPIRunSourceProjectsScheduledOccurrence(t *testing.T) {
	t.Parallel()

	scheduledAt := time.Date(2026, time.November, 3, 3, 0, 0, 0, time.UTC)
	projected := apiRunSource(run.Source{
		Type: run.SourceTypeSchedule,
		Schedule: &run.ScheduleRunSource{
			TriggerName: "nightly-preview",
			ScheduledAt: scheduledAt,
		},
	}, "")
	if projected.Type != api.RunSourceTypeSchedule || projected.Schedule == nil ||
		projected.Schedule.TriggerName != "nightly-preview" ||
		!projected.Schedule.ScheduledAt.Equal(scheduledAt) || projected.Git != nil ||
		projected.Promotion != nil {
		t.Errorf("scheduled Run source response = %#v", projected)
	}
}

func TestAuthenticatedRunOperationsRecordBrowserActor(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.October, 19, 12, 0, 0, 0, time.UTC)
	principal := productidentity.Principal{
		ID:          uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1500"),
		Kind:        productidentity.KindUser,
		DisplayName: "Ada Lovelace",
		Role:        productidentity.RoleOperator,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	authentication := productidentity.Authentication{
		Principal:    principal,
		Method:       productidentity.AuthenticationMethodWebSession,
		CredentialID: uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1501"),
	}
	authenticationService := &recordingProductAuthenticationService{
		authentication: authentication,
	}
	runID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1202")
	runs := &recordingRunService{
		created: run.Run{
			ID: runID, Phase: run.PhaseQueued, Parameters: map[string]any{},
			Source: run.Source{Type: run.SourceTypeManual}, CreatedAt: now,
		},
		canceled: run.Run{
			ID: runID, Phase: run.PhaseRunning, Parameters: map[string]any{},
		},
	}
	httpHandler := newHTTPHandler(
		&recordingClusterService{}, nil, nil, nil, runs, nil, nil, nil,
		authenticationService, nil,
	)

	body := bytes.NewBufferString(`{
		"repositoryId":"018f90ff-9fd8-7b5f-b7e1-f32ff54c1200",
		"target":"network",
		"action":"preview"
	}`)
	createRequest := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/v1/runs", body)
	createRequest.Header.Set("Content-Type", "application/json")
	createRequest.Header.Set(csrfProtectionHeaderName, csrfProtectionHeaderValue)
	createRequest.AddCookie(&http.Cookie{Name: "slipramp_session", Value: "session-token"})
	createResponse := httptest.NewRecorder()
	httpHandler.ServeHTTP(createResponse, createRequest)

	if createResponse.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want %d: %s", createResponse.Code, http.StatusCreated, createResponse.Body)
	}
	if runs.request.Source.Type != run.SourceTypeManual || runs.request.Actor == nil ||
		runs.request.Actor.ID != principal.ID {
		t.Errorf("authenticated creation request = %#v", runs.request)
	}

	cancelRequest := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/api/v1/runs/"+runID.String()+"/cancel",
		nil,
	)
	cancelRequest.Header.Set(csrfProtectionHeaderName, csrfProtectionHeaderValue)
	cancelRequest.AddCookie(&http.Cookie{Name: "slipramp_session", Value: "session-token"})
	cancelResponse := httptest.NewRecorder()
	httpHandler.ServeHTTP(cancelResponse, cancelRequest)

	if cancelResponse.Code != http.StatusOK {
		t.Fatalf("cancel status = %d, want %d: %s", cancelResponse.Code, http.StatusOK, cancelResponse.Body)
	}
	if runs.cancelRequest.Actor == nil || runs.cancelRequest.Actor.ID != principal.ID {
		t.Errorf("authenticated cancellation request = %#v", runs.cancelRequest)
	}
}

func TestAuthenticatedRunCreationDerivesAPISourceFromAPIKey(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.October, 20, 12, 0, 0, 0, time.UTC)
	principal := productidentity.Principal{
		ID:          uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1500"),
		Kind:        productidentity.KindServiceAccount,
		DisplayName: "Deployment automation",
		Role:        productidentity.RoleOperator,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	authentication := productidentity.Authentication{
		Principal:       principal,
		Method:          productidentity.AuthenticationMethodAPIKey,
		CredentialID:    uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1501"),
		CredentialLabel: "deployments",
		Scopes:          []productidentity.Scope{productidentity.ScopeRunsWrite},
	}
	authenticationService := &recordingProductAuthenticationService{
		authentication: authentication,
	}
	runID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1202")
	runs := &recordingRunService{
		created: run.Run{
			ID: runID, Phase: run.PhaseQueued, Parameters: map[string]any{},
			Source: run.Source{Type: run.SourceTypeAPI}, CreatedAt: now,
		},
	}
	httpHandler := newHTTPHandler(
		&recordingClusterService{}, nil, nil, nil, runs, nil, nil, nil,
		authenticationService, nil,
	)
	body := bytes.NewBufferString(`{
		"repositoryId":"018f90ff-9fd8-7b5f-b7e1-f32ff54c1200",
		"target":"network",
		"action":"preview"
	}`)
	request := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/v1/runs", body)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer slipramp_key_secret")
	response := httptest.NewRecorder()
	httpHandler.ServeHTTP(response, request)

	if response.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want %d: %s", response.Code, http.StatusCreated, response.Body)
	}
	if authenticationService.apiKeyToken != "slipramp_key_secret" ||
		runs.request.Source.Type != run.SourceTypeAPI || runs.request.Actor == nil ||
		runs.request.Actor.ID != principal.ID {
		t.Errorf("authenticated API creation request = %#v", runs.request)
	}
}

func TestConfiguredProductAuthenticationRejectsMissingSession(t *testing.T) {
	t.Parallel()

	httpHandler := newHTTPHandler(
		&recordingClusterService{}, nil, nil, nil, &recordingRunService{}, nil, nil, nil,
		&recordingProductAuthenticationService{}, nil,
	)
	request := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/runs", nil)
	response := httptest.NewRecorder()
	httpHandler.ServeHTTP(response, request)

	assertProblem(t, response, http.StatusUnauthorized)
}

func TestCreateRunMapsExpectedFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		err           error
		wantStatus    int
		privateDetail string
	}{
		{
			name:       "invalid parameters",
			err:        run.ErrInvalidParameters,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "missing action",
			err:        run.ErrActionNotFound,
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "idempotency conflict",
			err:        run.ErrIdempotencyConflict,
			wantStatus: http.StatusConflict,
		},
		{
			name:          "persistence failure",
			err:           errors.New("database unavailable"),
			wantStatus:    http.StatusInternalServerError,
			privateDetail: "database unavailable",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			body := bytes.NewBufferString(`{
				"targetId":"018f90ff-9fd8-7b5f-b7e1-f32ff54c1203",
				"action":"preview"
			}`)
			request := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/v1/runs", body)
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			newAdminTestHandler(
				&recordingClusterService{},
				nil,
				nil,
				nil,
				&recordingRunService{err: test.err},
				nil,
				nil,
			).ServeHTTP(response, request)

			assertProblem(t, response, test.wantStatus)
			if test.privateDetail != "" &&
				strings.Contains(response.Body.String(), test.privateDetail) {
				t.Error("internal error details were exposed in the problem response")
			}
		})
	}
}

func TestListTargetRunCommits(t *testing.T) {
	t.Parallel()

	targetID := uuid.New()
	key := repository.CommitKey{RepositoryID: uuid.New(), SHA: strings.Repeat("a", 40)}
	at := time.Now().UTC()
	runs := &recordingRunService{commitGroups: run.CommitGroupList{
		Items: []run.CommitGroup{{Key: key, RunCount: 3, LatestRunAt: at}}, Total: 2,
	}}
	handler := newAdminTestHandler(&recordingClusterService{}, nil, nil, nil, runs, nil, nil)
	path := "/api/v1/targets/" + targetID.String() + "/run-commits"
	response := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path+"?limit=1&offset=1", nil)
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body)
	}
	var result api.TargetRunCommitList
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.Total != 2 || result.Limit != 1 || result.Offset != 1 || len(result.Items) != 1 {
		t.Fatalf("commit page = %+v", result)
	}
	item := result.Items[0]
	if item.RepositoryID != key.RepositoryID || item.Commit.Sha != key.SHA ||
		item.RunCount != 3 || !item.LatestRunAt.Equal(at) {
		t.Errorf("commit group = %+v", item)
	}
	filter := runs.listFilter
	if filter.TargetID == nil || *filter.TargetID != targetID || filter.Limit != 1 || filter.Offset != 1 {
		t.Errorf("history filter = %+v", filter)
	}
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path+"?limit=0", nil))
	assertProblem(t, response, http.StatusBadRequest)
}

func TestListRunsReturnsFilteredHistory(t *testing.T) {
	t.Parallel()

	repositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1200")
	targetID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1204")
	inputArtifactID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1210")
	newestID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1202")
	olderID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1203")
	observedAt := time.Now().UTC()
	succeeded := run.OutcomeSucceeded
	runs := &recordingRunService{
		listed: []run.Run{
			{
				ID: newestID, Phase: run.PhaseRunning, TargetID: targetID, RepositoryID: repositoryID,
				TargetName: "network", ActionName: "apply", ClusterName: "colo",
				Parameters: map[string]any{}, LastObservedAt: &observedAt,
			},
			{
				ID: olderID, Phase: run.PhaseFinished, Outcome: &succeeded,
				TargetID: targetID, RepositoryID: repositoryID, TargetName: "network", ActionName: "preview",
				ClusterName: "colo", Parameters: map[string]any{},
			},
		},
	}
	clusterStatus := cluster.Status{
		Name:            "colo",
		ConnectionState: cluster.ConnectionStateConnected,
	}
	clusters := &recordingClusterService{clusters: []cluster.Status{clusterStatus}}
	request := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodGet,
		"/api/v1/runs?repositoryId="+repositoryID.String()+
			"&commitSha=0123456789abcdef0123456789abcdef01234567"+
			"&inputArtifactId="+inputArtifactID.String()+
			"&targetId="+targetID.String()+
			"&action=apply&source=schedule&triggerName=nightly-apply"+
			"&cluster=colo&placement=infrastructure"+
			"&phase=running&activity=canceling&reviewState=pending&limit=12&offset=4",
		nil,
	)
	response := httptest.NewRecorder()

	newAdminTestHandler(clusters, nil, nil, nil, runs, nil, nil).ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusOK, response.Body)
	}
	if runs.listFilter.RepositoryID == nil ||
		*runs.listFilter.RepositoryID != repositoryID ||
		runs.listFilter.CommitSHA != "0123456789abcdef0123456789abcdef01234567" ||
		runs.listFilter.InputArtifactID == nil ||
		*runs.listFilter.InputArtifactID != inputArtifactID ||
		runs.listFilter.TargetID == nil || *runs.listFilter.TargetID != targetID ||
		runs.listFilter.ActionName != "apply" ||
		runs.listFilter.SourceType != run.SourceTypeSchedule ||
		runs.listFilter.TriggerName != "nightly-apply" ||
		runs.listFilter.ClusterName != "colo" ||
		runs.listFilter.PlacementName != "infrastructure" ||
		runs.listFilter.Phase != run.PhaseRunning ||
		runs.listFilter.Activity != "canceling" ||
		runs.listFilter.ReviewState != run.ReviewStatePending ||
		runs.listFilter.Limit != 12 ||
		runs.listFilter.Offset != 4 {
		t.Errorf("list filter = %#v", runs.listFilter)
	}

	var result api.RunList
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(result.Items) != 2 || result.Items[0].ID != newestID || result.Items[1].ID != olderID {
		t.Fatalf("Run list = %#v", result.Items)
	}
	if result.Limit != 12 || result.Offset != 4 || result.Total != 2 {
		t.Errorf("Run list page = limit %d, offset %d, total %d", result.Limit, result.Offset, result.Total)
	}
	if result.Items[0].ObservationState == nil ||
		*result.Items[0].ObservationState != api.RunObservationStateCurrent {
		t.Errorf("newest observation state = %v", result.Items[0].ObservationState)
	}
	if result.Items[1].Outcome == nil ||
		*result.Items[1].Outcome != api.RunOutcomeSucceeded {
		t.Errorf("older outcome = %v", result.Items[1].Outcome)
	}
}

func TestListRunsRejectsTriggerWithoutNamedAutomaticSource(t *testing.T) {
	t.Parallel()

	runs := &recordingRunService{listError: run.ErrInvalidRequest}
	request := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodGet,
		"/api/v1/runs?source=manual&triggerName=nightly-apply",
		nil,
	)
	response := httptest.NewRecorder()

	newAdminTestHandler(
		&recordingClusterService{}, nil, nil, nil, runs, nil, nil,
	).ServeHTTP(response, request)

	assertProblem(t, response, http.StatusBadRequest)
	if runs.listFilter.SourceType != run.SourceTypeManual ||
		runs.listFilter.TriggerName != "nightly-apply" {
		t.Errorf("list filter = %#v", runs.listFilter)
	}
}

func TestListRunsRejectsInvalidLimit(t *testing.T) {
	t.Parallel()

	request := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/runs?limit=101", nil)
	response := httptest.NewRecorder()

	newAdminTestHandler(
		&recordingClusterService{},
		nil,
		nil,
		nil,
		&recordingRunService{},
		nil,
		nil,
	).ServeHTTP(response, request)

	assertProblem(t, response, http.StatusBadRequest)
}

func TestListRunsRejectsNegativeOffset(t *testing.T) {
	t.Parallel()

	request := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/runs?offset=-1", nil)
	response := httptest.NewRecorder()

	newAdminTestHandler(
		&recordingClusterService{},
		nil,
		nil,
		nil,
		&recordingRunService{},
		nil,
		nil,
	).ServeHTTP(response, request)

	assertProblem(t, response, http.StatusBadRequest)
}

func TestCancelRun(t *testing.T) {
	t.Parallel()

	runID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1202")
	requestedAt := time.Date(2026, time.October, 17, 18, 0, 0, 0, time.UTC)
	runs := &recordingRunService{
		canceled: run.Run{
			ID:                      runID,
			Phase:                   run.PhaseRunning,
			CancellationRequestedAt: &requestedAt,
			Parameters:              map[string]any{},
		},
	}
	request := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/api/v1/runs/"+runID.String()+"/cancel",
		nil,
	)
	response := httptest.NewRecorder()

	newAdminTestHandler(&recordingClusterService{}, nil, nil, nil, runs, nil, nil).ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusOK, response.Body)
	}
	if runs.cancelID != runID || runs.cancelCalls != 1 {
		t.Errorf("cancel request = %s (%d calls)", runs.cancelID, runs.cancelCalls)
	}

	var result api.Run
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if result.ID != runID || result.Phase != api.RunPhaseRunning ||
		result.Cancellation.State != api.CancellationStateRequested ||
		result.Cancellation.RequestedAt == nil ||
		!result.Cancellation.RequestedAt.Equal(requestedAt) {
		t.Errorf("Run response = %#v", result)
	}
}

func TestRerunRun(t *testing.T) {
	t.Parallel()

	originalID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1202")
	rerunID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1203")
	mode := run.RerunModeExact
	runs := &recordingRunService{
		rerun: run.Run{
			ID:           rerunID,
			Phase:        run.PhaseQueued,
			Parameters:   map[string]any{},
			RerunOfRunID: &originalID,
			RerunMode:    &mode,
		},
	}
	request := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/api/v1/runs/"+originalID.String()+"/rerun",
		bytes.NewBufferString(`{"mode":"exact"}`),
	)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", "exact-rerun")
	response := httptest.NewRecorder()

	newAdminTestHandler(&recordingClusterService{}, nil, nil, nil, runs, nil, nil).ServeHTTP(response, request)

	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusCreated, response.Body)
	}
	if runs.rerunRequest.RunID != originalID || runs.rerunRequest.Mode != run.RerunModeExact ||
		runs.rerunRequest.Source.Type != run.SourceTypeAPI || runs.rerunRequest.IdempotencyKey == nil ||
		*runs.rerunRequest.IdempotencyKey != "exact-rerun" {
		t.Errorf("rerun request = %#v", runs.rerunRequest)
	}

	var result api.Run
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if result.ID != rerunID || result.RerunOfRunID == nil || *result.RerunOfRunID != originalID ||
		result.RerunMode == nil || *result.RerunMode != api.RunRerunModeExact {
		t.Errorf("Run response = %#v", result)
	}
}

func TestDecideRunReview(t *testing.T) {
	t.Parallel()

	runID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1202")
	principalID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1500")
	decidedAt := time.Date(2026, time.October, 25, 12, 0, 0, 0, time.UTC)
	comment := "Reviewed against change request 42."
	runs := &recordingRunService{
		reviewed: run.Run{
			ID:         runID,
			Phase:      run.PhaseQueued,
			Parameters: map[string]any{},
			Review: run.Review{
				State: run.ReviewStateApproved,
				DecidedBy: &productidentity.ActorSnapshot{
					PrincipalID: principalID,
					Kind:        productidentity.KindUser,
					DisplayName: "Test administrator",
				},
				DecidedAt: &decidedAt,
				Comment:   &comment,
			},
		},
	}
	request := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/api/v1/runs/"+runID.String()+"/review",
		bytes.NewBufferString(`{"decision":"approved","comment":"Reviewed against change request 42."}`),
	)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()

	newAdminTestHandler(&recordingClusterService{}, nil, nil, nil, runs, nil, nil).ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusOK, response.Body)
	}
	if runs.reviewRequest.RunID != runID ||
		runs.reviewRequest.Decision != run.ReviewDecisionApproved ||
		runs.reviewRequest.Comment == nil || *runs.reviewRequest.Comment != comment ||
		runs.reviewRequest.Actor == nil {
		t.Errorf("review request = %#v", runs.reviewRequest)
	}

	var result api.Run
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if result.Review.State != api.RunReviewStateApproved ||
		result.Review.DecidedBy == nil || result.Review.DecidedBy.PrincipalID != principalID ||
		result.Review.DecidedAt == nil || !result.Review.DecidedAt.Equal(decidedAt) ||
		result.Review.Comment == nil || *result.Review.Comment != comment {
		t.Errorf("review response = %#v", result.Review)
	}
}

func TestDecideRunReviewMapsExpectedFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		err        error
		wantStatus int
	}{
		{name: "invalid decision", err: run.ErrInvalidRequest, wantStatus: http.StatusBadRequest},
		{name: "missing Run", err: run.ErrRunNotFound, wantStatus: http.StatusNotFound},
		{name: "transition conflict", err: run.ErrReviewConflict, wantStatus: http.StatusConflict},
		{name: "persistence failure", err: errors.New("database unavailable"), wantStatus: http.StatusInternalServerError},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			request := httptest.NewRequestWithContext(
				context.Background(),
				http.MethodPost,
				"/api/v1/runs/018f90ff-9fd8-7b5f-b7e1-f32ff54c1202/review",
				bytes.NewBufferString(`{"decision":"rejected"}`),
			)
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			newAdminTestHandler(
				&recordingClusterService{}, nil, nil, nil,
				&recordingRunService{reviewError: test.err}, nil, nil,
			).ServeHTTP(response, request)

			assertProblem(t, response, test.wantStatus)
			if strings.Contains(response.Body.String(), "database unavailable") {
				t.Error("internal error details were exposed in the problem response")
			}
		})
	}
}

func TestRerunRunMapsExpectedFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		err        error
		wantStatus int
	}{
		{name: "missing Run", err: run.ErrRunNotFound, wantStatus: http.StatusNotFound},
		{name: "unfinished Run", err: run.ErrRunNotFinished, wantStatus: http.StatusConflict},
		{name: "latest artifact inputs", err: run.ErrLatestRerunInputs, wantStatus: http.StatusConflict},
		{name: "expired artifact inputs", err: run.ErrRerunInputsMissing, wantStatus: http.StatusConflict},
		{name: "invalid latest parameters", err: run.ErrInvalidParameters, wantStatus: http.StatusBadRequest},
		{name: "missing latest action", err: run.ErrActionNotFound, wantStatus: http.StatusNotFound},
		{name: "persistence failure", err: errors.New("database unavailable"), wantStatus: http.StatusInternalServerError},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			request := httptest.NewRequestWithContext(
				context.Background(),
				http.MethodPost,
				"/api/v1/runs/018f90ff-9fd8-7b5f-b7e1-f32ff54c1202/rerun",
				bytes.NewBufferString(`{"mode":"latest"}`),
			)
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			newAdminTestHandler(
				&recordingClusterService{},
				nil,
				nil,
				nil,
				&recordingRunService{rerunError: test.err},
				nil,
				nil,
			).ServeHTTP(response, request)

			assertProblem(t, response, test.wantStatus)
			if strings.Contains(response.Body.String(), "database unavailable") {
				t.Error("internal error details were exposed in the problem response")
			}
		})
	}
}

func TestGetRunReportsDerivedObservationState(t *testing.T) {
	t.Parallel()

	runID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1202")
	observedAt := time.Now().UTC()
	actionImageID := "registry.example.com/tools@sha256:action"
	checkoutImageID := "registry.example.com/checkout@sha256:checkout"
	harnessImageID := "registry.example.com/harness@sha256:harness"
	runs := &recordingRunService{
		loaded: run.Run{
			ID:             runID,
			Phase:          run.PhaseRunning,
			ClusterName:    "colo",
			Parameters:     map[string]any{},
			LastObservedAt: &observedAt,
			Images: run.ExecutionImages{
				Action:   &actionImageID,
				Checkout: &checkoutImageID,
				Harness:  &harnessImageID,
			},
		},
	}
	clusterObservation := cluster.Observation{Name: "colo"}
	connectedCluster := cluster.Status{
		Observation:     clusterObservation,
		ConnectionState: cluster.ConnectionStateConnected,
	}
	clusters := &recordingClusterService{
		clusters: []cluster.Status{connectedCluster},
	}
	request := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodGet,
		"/api/v1/runs/"+runID.String(),
		nil,
	)
	response := httptest.NewRecorder()

	newAdminTestHandler(clusters, nil, nil, nil, runs, nil, nil).ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusOK, response.Body)
	}

	var result api.Run
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if result.ObservationState == nil ||
		*result.ObservationState != api.RunObservationStateCurrent {
		t.Errorf("observation state = %v, want %q", result.ObservationState, api.RunObservationStateCurrent)
	}
	if result.Images == nil || result.Images.Action == nil || *result.Images.Action != actionImageID ||
		result.Images.Checkout == nil || *result.Images.Checkout != checkoutImageID ||
		result.Images.Harness == nil || *result.Images.Harness != harnessImageID {
		t.Errorf("execution images = %#v", result.Images)
	}
}

func TestGetRunReportsSchedulingSnapshot(t *testing.T) {
	t.Parallel()

	runID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1202")
	blockingRunID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1203")
	snapshotAt := time.Date(2026, time.October, 27, 12, 0, 0, 0, time.UTC)
	repositoryID := uuid.New()
	validUntil := snapshotAt.Add(time.Minute)
	observedValue := 1.0
	operator := "equal"
	threshold := 0.0
	runs := &recordingRunService{
		loaded: run.Run{
			ID: runID, RepositoryID: repositoryID, Phase: run.PhaseQueued, ClusterName: "colo",
			Review: run.Review{State: run.ReviewStateNotRequired}, Parameters: map[string]any{},
		},
		scheduling: map[uuid.UUID]run.Scheduling{
			runID: {
				State: run.SchedulingStateTargetBusy, BlockingRunID: &blockingRunID,
				QueueAge: 90 * time.Second, SnapshotAt: snapshotAt,
			},
		},
		gates: map[uuid.UUID]gate.Summary{
			runID: {
				{
					Name: "network-idle", Title: "Network idle",
					Key: "repository/network-idle", Version: "current",
					Origin: gate.RepositoryOrigin, Type: gate.PrometheusType,
					Scope: gate.Scope{Kind: gate.RepositoryScope, ID: repositoryID}, ValidUntil: &validUntil,
					State: gate.RequirementBlocking, Evidence: gate.PrometheusSample(observedValue),
					Policy: &gate.PrometheusDefinition{
						Source: "prod", Query: "up", Condition: gate.Condition{Operator: operator, Value: threshold},
					},
					EvaluatedAt: &snapshotAt,
				},
			},
		},
	}
	request := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodGet,
		"/api/v1/runs/"+runID.String(),
		nil,
	)
	response := httptest.NewRecorder()

	newAdminTestHandler(&recordingClusterService{}, nil, nil, nil, runs, nil, nil).
		ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusOK, response.Body)
	}

	var result api.Run
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if result.SchedulingState == nil ||
		*result.SchedulingState != api.RunSchedulingStateTargetBusy ||
		result.BlockingRunID == nil || *result.BlockingRunID != blockingRunID ||
		result.QueueAgeSeconds == nil || *result.QueueAgeSeconds != 90 ||
		result.SchedulingSnapshotAt == nil || !result.SchedulingSnapshotAt.Equal(snapshotAt) {
		t.Errorf("scheduling response = %#v", result)
	}
	if result.Gates.State != api.GateSummaryStateWaiting || len(result.Gates.Requirements) != 1 {
		t.Fatalf("Gate summary = %#v", result.Gates)
	}
	requirement := result.Gates.Requirements[0]
	if requirement.Key != "repository/network-idle" || requirement.Version == nil || *requirement.Version != "current" ||
		requirement.Scope.ID != repositoryID || requirement.Origin != api.GateOriginRepository ||
		requirement.Scope.Kind != api.GateScopeRepository || requirement.Type == nil || *requirement.Type != gate.PrometheusType ||
		requirement.ValidUntil == nil || !requirement.ValidUntil.Equal(validUntil) ||
		requirement.Name != "network-idle" || requirement.Title == nil ||
		*requirement.Title != "Network idle" || requirement.State != api.GateRequirementStateBlocking ||
		requirement.Evidence.PrometheusValue() == nil || *requirement.Evidence.PrometheusValue() != observedValue ||
		requirement.Operator == nil || *requirement.Operator != api.GateOperatorEqual ||
		requirement.Threshold == nil || *requirement.Threshold != threshold ||
		requirement.EvaluatedAt == nil || !requirement.EvaluatedAt.Equal(snapshotAt) {
		t.Errorf("Gate requirement = %#v", requirement)
	}
}

func TestCancelRunMapsExpectedFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		err        error
		wantStatus int
	}{
		{name: "missing Run", err: run.ErrRunNotFound, wantStatus: http.StatusNotFound},
		{name: "finished Run", err: run.ErrRunFinished, wantStatus: http.StatusConflict},
		{name: "persistence failure", err: errors.New("database unavailable"), wantStatus: http.StatusInternalServerError},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			request := httptest.NewRequestWithContext(
				context.Background(),
				http.MethodPost,
				"/api/v1/runs/018f90ff-9fd8-7b5f-b7e1-f32ff54c1202/cancel",
				nil,
			)
			response := httptest.NewRecorder()
			newAdminTestHandler(
				&recordingClusterService{},
				nil,
				nil,
				nil,
				&recordingRunService{cancelError: test.err},
				nil,
				nil,
			).ServeHTTP(response, request)

			assertProblem(t, response, test.wantStatus)
			if strings.Contains(response.Body.String(), "database unavailable") {
				t.Error("internal error details were exposed in the problem response")
			}
		})
	}
}

type recordingRunService struct {
	request       run.CreateRequest
	created       run.Run
	err           error
	rerunRequest  run.RerunRequest
	rerun         run.Run
	rerunError    error
	loaded        run.Run
	loadError     error
	observation   run.Observation
	reportError   error
	reportCalls   int
	cancelID      uuid.UUID
	cancelRequest run.CancelRequest
	canceled      run.Run
	cancelError   error
	cancelCalls   int
	commitGroups  run.CommitGroupList
	listFilter    run.RunListFilter
	listed        []run.Run
	listError     error
	reviewRequest run.ReviewDecisionRequest
	reviewed      run.Run
	reviewError   error
	scheduling    map[uuid.UUID]run.Scheduling
	gates         map[uuid.UUID]gate.Summary

	clusterScheduling run.ClusterScheduling
	schedulingCluster string
}

func (s *recordingRunService) ClusterScheduling(_ context.Context, name string) (run.ClusterScheduling, error) {
	s.schedulingCluster = name
	return s.clusterScheduling, s.loadError
}

func (s *recordingRunService) DecideRunReview(
	_ context.Context,
	request run.ReviewDecisionRequest,
) (run.Run, error) {
	s.reviewRequest = request

	return s.reviewed, s.reviewError
}

func (s *recordingRunService) ListTargetRunCommits(
	_ context.Context, targetID uuid.UUID, limit, offset int32,
) (run.CommitGroupList, error) {
	s.listFilter = run.RunListFilter{TargetID: &targetID, Limit: limit, Offset: offset}
	return s.commitGroups, s.listError
}

func (s *recordingRunService) ListRuns(_ context.Context, filter run.RunListFilter) (run.RunList, error) {
	s.listFilter = filter

	return run.RunList{Items: s.listed, Total: int64(len(s.listed))}, s.listError
}

func (s *recordingRunService) GetRun(_ context.Context, _ uuid.UUID) (run.Run, error) {
	return s.loaded, s.loadError
}

func (s *recordingRunService) CancelRun(_ context.Context, request run.CancelRequest) (run.Run, error) {
	s.cancelCalls++
	s.cancelID = request.RunID
	s.cancelRequest = request

	return s.canceled, s.cancelError
}

func (s *recordingRunService) CreateRun(_ context.Context, request run.CreateRequest) (run.Run, error) {
	s.request = request

	return s.created, s.err
}

func (s *recordingRunService) RerunRun(_ context.Context, request run.RerunRequest) (run.Run, error) {
	s.rerunRequest = request

	return s.rerun, s.rerunError
}

func (s *recordingRunService) ReportObservation(_ context.Context, observation run.Observation) error {
	s.reportCalls++
	s.observation = observation

	return s.reportError
}

func (s *recordingRunService) Scheduling(
	context.Context,
	[]run.Run,
	map[string]bool,
	time.Time,
) (map[uuid.UUID]run.Scheduling, error) {
	return s.scheduling, nil
}

func (s *recordingRunService) GateSummaries(
	_ context.Context,
	_ []run.Run,
	_ time.Time,
) (map[uuid.UUID]gate.Summary, error) {
	return s.gates, nil
}
