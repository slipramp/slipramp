package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/api"
	"github.com/slipramp/slipramp/internal/repository"
)

func TestCreateRepositoryReturnsRegistration(t *testing.T) {
	t.Parallel()

	repositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1200")
	createdAt := time.Date(2026, time.October, 16, 12, 0, 0, 0, time.UTC)
	repositories := &recordingRepositoryService{
		created: repository.Repository{
			ID:        repositoryID,
			CreatedAt: createdAt,
			Refresh: repository.RefreshState{
				Status: repository.RefreshStatusPending,
			},
		},
	}
	body := bytes.NewBufferString(`{
		"name":"infrastructure",
		"cloneUrl":"https://github.com/example/infrastructure.git",
		"branch":"main",
		"commitIndexing":"trackedBranchHistory",
		"commitUrlTemplate":"https://github.com/example/infrastructure/commit/{sha}",
		"refreshCredentialName":"github-server",
		"checkoutCredentialName":"github-readonly"
	}`)
	request := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/v1/repositories", body)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()

	newAdminTestHandler(&recordingClusterService{}, nil, repositories, nil, nil, nil, nil).ServeHTTP(response, request)

	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusCreated)
	}

	wantLocation := "/api/v1/repositories/" + repositoryID.String()
	if location := response.Header().Get("Location"); location != wantLocation {
		t.Errorf("Location = %q, want %q", location, wantLocation)
	}

	if repositories.cfg.Name != "infrastructure" ||
		repositories.cfg.CommitIndexing != repository.CommitIndexingTrackedBranchHistory ||
		repositories.cfg.CommitURLTemplate == nil ||
		*repositories.cfg.CommitURLTemplate != "https://github.com/example/infrastructure/commit/{sha}" ||
		repositories.cfg.RefreshCredentialName == nil ||
		*repositories.cfg.RefreshCredentialName != "github-server" ||
		repositories.cfg.CheckoutCredentialName == nil ||
		*repositories.cfg.CheckoutCredentialName != "github-readonly" {
		t.Errorf("cfg = %#v", repositories.cfg)
	}

	var result api.Repository
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if result.ID != repositoryID ||
		result.CloneURL != "https://github.com/example/infrastructure.git" ||
		result.CommitIndexing != api.RepositoryCommitIndexingTrackedBranchHistory ||
		result.CommitURLTemplate == nil ||
		*result.CommitURLTemplate != "https://github.com/example/infrastructure/commit/{sha}" ||
		result.RefreshCredentialName == nil ||
		*result.RefreshCredentialName != "github-server" ||
		result.CreatedAt != createdAt ||
		result.Refresh.Status != api.RepositoryRefreshStatusPending {
		t.Errorf("repository response = %#v", result)
	}
}

func TestRepositoryConnectionTestReturnsSafeResultWithoutCreatingRepository(t *testing.T) {
	t.Parallel()

	commitSHA := strings.Repeat("a", 40)
	repositories := &recordingRepositoryService{
		connectionResult: repository.ConnectionTestResult{
			Status:    repository.ConnectionTestSucceeded,
			Duration:  1250 * time.Millisecond,
			CommitSHA: &commitSHA,
		},
	}
	body := bytes.NewBufferString(`{
		"cloneUrl":"https://github.com/example/infrastructure.git",
		"branch":"main",
		"refreshCredentialName":"github-server"
	}`)
	request := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/api/v1/repository-connection-tests",
		body,
	)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()

	newAdminTestHandler(&recordingClusterService{}, nil, repositories, nil, nil, nil, nil).
		ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusOK, response.Body)
	}
	if repositories.connectionConfig.CloneURL != "https://github.com/example/infrastructure.git" ||
		repositories.connectionConfig.RefreshCredentialName == nil ||
		*repositories.connectionConfig.RefreshCredentialName != "github-server" || repositories.cfg.Name != "" {
		t.Errorf("connection config = %#v, created config = %#v", repositories.connectionConfig, repositories.cfg)
	}

	var result api.RepositoryConnectionTestResult
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if result.Status != api.RepositoryConnectionTestSucceeded ||
		result.DurationMilliseconds != 1250 || result.CommitSha == nil || *result.CommitSha != commitSHA ||
		result.Diagnostic != nil {
		t.Errorf("connection result = %#v", result)
	}
}

func TestRepositoryHandlersMapExpectedFailures(t *testing.T) {
	t.Parallel()

	repositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1200")
	validBody := `{
		"name":"infrastructure",
		"cloneUrl":"https://github.com/example/infrastructure.git",
		"branch":"main",
		"commitIndexing":"observedHeads"
	}`
	tests := []struct {
		name          string
		method        string
		path          string
		body          string
		repositories  *recordingRepositoryService
		wantStatus    int
		wantDetail    string
		privateDetail string
	}{
		{
			name:   "invalid create configuration",
			method: http.MethodPost,
			path:   "/api/v1/repositories",
			body:   validBody,
			repositories: &recordingRepositoryService{
				createError: fmt.Errorf(
					"%w: %w: %q",
					repository.ErrInvalidConfig,
					repository.ErrUnknownRefreshCredential,
					"missing",
				),
			},
			wantStatus: http.StatusBadRequest,
			wantDetail: `invalid repository configuration: unknown refresh credential: "missing"`,
		},
		{
			name:   "create name conflict",
			method: http.MethodPost,
			path:   "/api/v1/repositories",
			body:   validBody,
			repositories: &recordingRepositoryService{
				createError: repository.ErrNameConflict,
			},
			wantStatus: http.StatusConflict,
		},
		{
			name:   "invalid connection test configuration",
			method: http.MethodPost,
			path:   "/api/v1/repository-connection-tests",
			body: `{
				"cloneUrl":"https://github.com/example/infrastructure.git",
				"branch":"main",
				"refreshCredentialName":"missing"
			}`,
			repositories: &recordingRepositoryService{
				connectionError: fmt.Errorf(
					"%w: %w: %q",
					repository.ErrInvalidConfig,
					repository.ErrUnknownRefreshCredential,
					"missing",
				),
			},
			wantStatus: http.StatusBadRequest,
			wantDetail: `invalid repository configuration: unknown refresh credential: "missing"`,
		},
		{
			name:   "remove missing repository",
			method: http.MethodDelete,
			path:   "/api/v1/repositories/" + repositoryID.String(),
			repositories: &recordingRepositoryService{
				removeError: repository.ErrNotFound,
			},
			wantStatus: http.StatusNotFound,
		},
		{
			name:   "refresh missing repository",
			method: http.MethodPost,
			path:   "/api/v1/repositories/" + repositoryID.String() + "/refresh-attempts",
			repositories: &recordingRepositoryService{
				refreshErr: repository.ErrNotFound,
			},
			wantStatus: http.StatusNotFound,
		},
		{
			name:   "list refresh attempts for missing repository",
			method: http.MethodGet,
			path:   "/api/v1/repositories/" + repositoryID.String() + "/refresh-attempts",
			repositories: &recordingRepositoryService{
				refreshErr: repository.ErrNotFound,
			},
			wantStatus: http.StatusNotFound,
		},
		{
			name:   "list persistence failure",
			method: http.MethodGet,
			path:   "/api/v1/repositories",
			repositories: &recordingRepositoryService{
				listError: errors.New("database unavailable"),
			},
			wantStatus:    http.StatusInternalServerError,
			privateDetail: "database unavailable",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			request := httptest.NewRequestWithContext(
				context.Background(),
				test.method,
				test.path,
				bytes.NewBufferString(test.body),
			)
			if test.body != "" {
				request.Header.Set("Content-Type", "application/json")
			}
			response := httptest.NewRecorder()

			newAdminTestHandler(
				&recordingClusterService{},
				nil,
				test.repositories,
				nil,
				nil,
				nil,
				nil,
			).ServeHTTP(response, request)

			assertProblem(t, response, test.wantStatus)
			if test.wantDetail != "" {
				var problem api.Problem
				if err := json.Unmarshal(response.Body.Bytes(), &problem); err != nil {
					t.Fatalf("decode problem response: %v", err)
				}
				if problem.Detail == nil || *problem.Detail != test.wantDetail {
					t.Errorf("problem detail = %v, want %q", problem.Detail, test.wantDetail)
				}
			}
			if test.privateDetail != "" &&
				strings.Contains(response.Body.String(), test.privateDetail) {
				t.Error("internal error details were exposed in the problem response")
			}
		})
	}
}

func TestUpdateRepositoryConfiguration(t *testing.T) {
	t.Parallel()

	repositoryID := uuid.New()
	repositories := &recordingRepositoryService{
		updated: repository.Repository{
			Config: repository.Config{
				Name:           "infrastructure",
				CloneURL:       "https://github.com/example/infrastructure.git",
				Branch:         "main",
				CommitIndexing: repository.CommitIndexingTrackedBranchHistory,
			},
			ID:        repositoryID,
			CreatedAt: time.Now().UTC(),
			Refresh: repository.RefreshState{
				Status: repository.RefreshStatusPending,
			},
		},
	}
	body := bytes.NewBufferString(`{
		"commitIndexing":"trackedBranchHistory",
		"commitUrlTemplate":"https://github.com/example/infrastructure/commit/{sha}",
		"refreshCredentialName":"github-server",
		"checkoutCredentialName":null
	}`)
	request := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodPatch,
		"/api/v1/repositories/"+repositoryID.String(),
		body,
	)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()

	newAdminTestHandler(&recordingClusterService{}, nil, repositories, nil, nil, nil, nil).
		ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if repositories.updatedID != repositoryID ||
		repositories.updatedConfig.CommitIndexing != repository.CommitIndexingTrackedBranchHistory ||
		repositories.updatedConfig.CommitURLTemplate == nil ||
		*repositories.updatedConfig.CommitURLTemplate != "https://github.com/example/infrastructure/commit/{sha}" ||
		repositories.updatedConfig.RefreshCredentialName == nil ||
		*repositories.updatedConfig.RefreshCredentialName != "github-server" ||
		repositories.updatedConfig.CheckoutCredentialName != nil {
		t.Errorf("update = (%s, %#v)", repositories.updatedID, repositories.updatedConfig)
	}

	var result api.Repository
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if result.CommitIndexing != api.RepositoryCommitIndexingTrackedBranchHistory {
		t.Errorf("commit indexing = %q", result.CommitIndexing)
	}
}

func TestRepositoryHandlersListAndRemove(t *testing.T) {
	t.Parallel()

	repositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1200")
	failedRepositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1201")
	commitSHA := "0123456789abcdef0123456789abcdef01234567"
	attemptedAt := time.Date(2026, time.October, 16, 12, 5, 0, 0, time.UTC)
	repositories := &recordingRepositoryService{
		items: []repository.Repository{
			{
				Name:      "infrastructure",
				CloneURL:  "https://github.com/example/infrastructure.git",
				Branch:    "main",
				ID:        repositoryID,
				CreatedAt: time.Date(2026, time.October, 16, 12, 0, 0, 0, time.UTC),
				Refresh: repository.RefreshState{
					Status:      repository.RefreshStatusSucceeded,
					CommitSHA:   &commitSHA,
					AttemptedAt: &attemptedAt,
					SucceededAt: &attemptedAt,
				},
			},
			{
				Name:      "broken",
				CloneURL:  "https://github.com/example/broken.git",
				Branch:    "main",
				ID:        failedRepositoryID,
				CreatedAt: time.Date(2026, time.October, 16, 12, 0, 0, 0, time.UTC),
				Refresh: repository.RefreshState{
					Status: repository.RefreshStatusFailed,
				},
			},
		},
	}
	httpHandler := newAdminTestHandler(&recordingClusterService{}, nil, repositories, nil, nil, nil, nil)

	listRequest := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodGet,
		"/api/v1/repositories?refreshStatus=succeeded",
		nil,
	)
	listResponse := httptest.NewRecorder()
	httpHandler.ServeHTTP(listResponse, listRequest)

	if listResponse.Code != http.StatusOK {
		t.Fatalf("list status = %d, want %d", listResponse.Code, http.StatusOK)
	}

	var list api.RepositoryList
	if err := json.NewDecoder(listResponse.Body).Decode(&list); err != nil {
		t.Fatalf("decode list response: %v", err)
	}

	if len(list.Items) != 1 || list.Items[0].ID != repositoryID ||
		list.Total != 1 ||
		list.Items[0].Refresh.Status != api.RepositoryRefreshStatusSucceeded ||
		list.Items[0].Refresh.Commit == nil ||
		list.Items[0].Refresh.Commit.Sha != commitSHA {
		t.Errorf("repository list = %#v", list.Items)
	}

	removeRequest := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodDelete,
		"/api/v1/repositories/"+repositoryID.String(),
		nil,
	)
	removeResponse := httptest.NewRecorder()
	httpHandler.ServeHTTP(removeResponse, removeRequest)

	if removeResponse.Code != http.StatusNoContent {
		t.Fatalf("remove status = %d, want %d", removeResponse.Code, http.StatusNoContent)
	}

	if repositories.removedID != repositoryID {
		t.Errorf("removed ID = %s, want %s", repositories.removedID, repositoryID)
	}
}

func TestRepositoryRefreshAttemptHandlers(t *testing.T) {
	t.Parallel()

	repositoryID := uuid.New()
	attemptID := uuid.New()
	commitSHA := strings.Repeat("a", 40)
	startedAt := time.Date(2026, time.October, 28, 12, 0, 0, 0, time.UTC)
	diagnostic := ".slipramp/catalog.yaml: deployment placement is missing"
	attempt := repository.RefreshAttempt{
		ID:           attemptID,
		RepositoryID: repositoryID,
		Source:       repository.RefreshSourceRequested,
		Outcome:      repository.RefreshOutcomeCatalogRejected,
		StartedAt:    startedAt,
		Duration:     1250 * time.Millisecond,
		CommitSHA:    &commitSHA,
		Diagnostic:   &diagnostic,
	}
	retained := attempt
	retained.ID = uuid.New()
	retained.Source = repository.RefreshSourcePeriodic
	retained.StartedAt = startedAt.Add(-time.Minute)
	repositories := &recordingRepositoryService{
		attempt:  attempt,
		attempts: repository.RefreshAttemptPage{Items: []repository.RefreshAttempt{retained}, Total: 1},
	}
	httpHandler := newAdminTestHandler(&recordingClusterService{}, nil, repositories, nil, nil, nil, nil)

	path := "/api/v1/repositories/" + repositoryID.String() + "/refresh-attempts"
	invalid := httptest.NewRecorder()
	httpHandler.ServeHTTP(invalid, httptest.NewRequestWithContext(t.Context(), http.MethodPost, path+"?rebaselineAt=main", nil))
	if invalid.Code != http.StatusBadRequest || repositories.refreshID != uuid.Nil {
		t.Fatalf("malformed rebaseline confirmation returned %d, dispatched to %s", invalid.Code, repositories.refreshID)
	}
	refreshRequest := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		path+"?rebaselineAt="+commitSHA,
		nil,
	)
	refreshResponse := httptest.NewRecorder()
	httpHandler.ServeHTTP(refreshResponse, refreshRequest)
	if refreshResponse.Code != http.StatusOK {
		t.Fatalf("refresh status = %d, want %d: %s", refreshResponse.Code, http.StatusOK, refreshResponse.Body)
	}
	if repositories.refreshID != repositoryID {
		t.Errorf("requested repository ID = %s, want %s", repositories.refreshID, repositoryID)
	}
	if repositories.rebaselineAt == nil || *repositories.rebaselineAt != commitSHA {
		t.Fatalf("requested baseline = %v, want %s", repositories.rebaselineAt, commitSHA)
	}
	var refreshed api.RepositoryRefreshAttempt
	if err := json.NewDecoder(refreshResponse.Body).Decode(&refreshed); err != nil {
		t.Fatalf("decode refresh response: %v", err)
	}
	if refreshed.ID != attemptID || refreshed.Outcome != api.RepositoryRefreshAttemptOutcome("catalog-rejected") ||
		refreshed.Source != api.RepositoryRefreshAttemptSource("requested") ||
		refreshed.DurationMilliseconds != 1250 || refreshed.Commit == nil ||
		refreshed.Commit.Sha != commitSHA || refreshed.Diagnostic == nil || *refreshed.Diagnostic != diagnostic {
		t.Errorf("refresh response = %#v", refreshed)
	}

	listRequest := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/api/v1/repositories/"+repositoryID.String()+"/refresh-attempts?limit=10",
		nil,
	)
	listResponse := httptest.NewRecorder()
	httpHandler.ServeHTTP(listResponse, listRequest)
	if listResponse.Code != http.StatusOK {
		t.Fatalf("list status = %d, want %d: %s", listResponse.Code, http.StatusOK, listResponse.Body)
	}
	var page api.RepositoryRefreshAttemptList
	if err := json.NewDecoder(listResponse.Body).Decode(&page); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	if page.Total != 1 || page.Limit != 10 || len(page.Items) != 1 || page.Items[0].ID != retained.ID {
		t.Errorf("refresh attempt list = %#v", page)
	}
}

type recordingRepositoryService struct {
	cfg              repository.Config
	created          repository.Repository
	updated          repository.Repository
	items            []repository.Repository
	updatedID        uuid.UUID
	updatedConfig    repository.Config
	connectionConfig repository.ConnectionConfig
	connectionResult repository.ConnectionTestResult
	connectionError  error
	removedID        uuid.UUID
	createError      error
	listError        error
	removeError      error
	attempt          repository.RefreshAttempt
	attempts         repository.RefreshAttemptPage
	refreshID        uuid.UUID
	rebaselineAt     *string
	refreshErr       error
}

func (r *recordingRepositoryService) TestConnection(
	_ context.Context,
	cfg repository.ConnectionConfig,
) (repository.ConnectionTestResult, error) {
	r.connectionConfig = cfg

	return r.connectionResult, r.connectionError
}

func (r *recordingRepositoryService) CreateRepository(
	_ context.Context,
	cfg repository.Config,
) (repository.Repository, error) {
	r.cfg = cfg
	r.created.Config = cfg

	return r.created, r.createError
}

func (r *recordingRepositoryService) ListRepositories(context.Context) ([]repository.Repository, error) {
	return r.items, r.listError
}

func (r *recordingRepositoryService) RequestRefresh(
	_ context.Context,
	repositoryID repository.RepositoryID,
	rebaselineAt *string,
) (repository.RefreshAttempt, error) {
	r.rebaselineAt = rebaselineAt
	r.refreshID = repositoryID

	return r.attempt, r.refreshErr
}

func (r *recordingRepositoryService) ListRefreshAttempts(
	_ context.Context,
	repositoryID repository.RepositoryID,
	_ int,
	_ int,
) (repository.RefreshAttemptPage, error) {
	r.refreshID = repositoryID

	return r.attempts, r.refreshErr
}

func (r *recordingRepositoryService) UpdateRepository(
	_ context.Context,
	repositoryID uuid.UUID,
	cfg repository.Config,
) (repository.Repository, error) {
	r.updatedID = repositoryID
	r.updatedConfig = cfg

	return r.updated, nil
}

func (r *recordingRepositoryService) RemoveRepository(_ context.Context, repositoryID uuid.UUID) error {
	r.removedID = repositoryID

	return r.removeError
}
