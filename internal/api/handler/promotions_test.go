package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/api"
	"github.com/slipramp/slipramp/internal/gate"
	"github.com/slipramp/slipramp/internal/productidentity"
	"github.com/slipramp/slipramp/internal/promotion"
)

type recordingPromotionService struct {
	integration string
	cluster     string
	replacement promotion.StageSnapshotReplacement
	request     promotion.KargoRequest
	principal   productidentity.Principal
	record      promotion.Promotion
	status      promotion.KargoResponseStatus
	health      []promotion.IntegrationHealth
	err         error
}

type recordingPromotionReviewService struct {
	promotionFilter promotion.PromotionListFilter
	policyStageID   uuid.UUID
	policyUpdate    promotion.PolicyUpdate
	decision        promotion.DecisionRequest
	promotions      promotion.PromotionReviewList
	review          promotion.PromotionReview
	policy          promotion.PromotionPolicySnapshot
	gates           map[uuid.UUID]gate.Summary
	err             error
}

type recordingPromotionCreationService struct {
	request promotion.OperatorPromotionRequest
	record  promotion.Promotion
	err     error
}

func (s *recordingPromotionCreationService) Create(
	_ context.Context,
	request promotion.OperatorPromotionRequest,
) (promotion.Promotion, error) {
	s.request = request

	return s.record, s.err
}

func (s *recordingPromotionReviewService) UpdateStagePolicy(
	_ context.Context,
	stageID uuid.UUID,
	update promotion.PolicyUpdate,
	_ productidentity.Principal,
) (promotion.PromotionPolicySnapshot, error) {
	s.policyStageID = stageID
	s.policyUpdate = update

	return s.policy, s.err
}

func (s *recordingPromotionReviewService) ListPromotions(
	_ context.Context,
	filter promotion.PromotionListFilter,
) (promotion.PromotionReviewList, error) {
	s.promotionFilter = filter

	return s.promotions, s.err
}

func (s *recordingPromotionReviewService) GetPromotion(
	context.Context,
	uuid.UUID,
) (promotion.PromotionReview, error) {
	return s.review, s.err
}

func (s *recordingPromotionReviewService) Decide(
	_ context.Context,
	request promotion.DecisionRequest,
) (promotion.PromotionReview, error) {
	s.decision = request

	return s.review, s.err
}

func (s *recordingPromotionReviewService) GateSummaries(
	_ context.Context,
	_ []promotion.Promotion,
	_ time.Time,
) (map[uuid.UUID]gate.Summary, error) {
	return s.gates, s.err
}

func (s *recordingPromotionService) SubmitKargoPromotion(
	_ context.Context,
	integration string,
	request promotion.KargoRequest,
	principal productidentity.Principal,
) (promotion.KargoSubmission, error) {
	s.integration = integration
	s.request = request
	s.principal = principal

	status := s.status
	if status == "" {
		status = promotion.KargoResponseStatus(s.record.Lifecycle.State)
	}

	return promotion.KargoSubmission{Promotion: s.record, Status: status}, s.err
}

func (s *recordingPromotionService) ReplaceStageSnapshot(
	_ context.Context,
	integration string,
	cluster string,
	replacement promotion.StageSnapshotReplacement,
) error {
	s.integration = integration
	s.cluster = cluster
	s.replacement = replacement

	return s.err
}

func (s *recordingPromotionService) ListIntegrationHealth(
	context.Context,
) ([]promotion.IntegrationHealth, error) {
	return s.health, s.err
}

func TestCreatePromotionReturnsDurableCreatingState(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.October, 23, 12, 0, 0, 0, time.UTC)
	promotionID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1930")
	targetStageID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1931")
	authentication := productAuthentication(
		productidentity.RoleOperator,
		productidentity.AuthenticationMethodWebSession,
		nil,
	)
	actor, err := authentication.Principal.ActorSnapshot()
	if err != nil {
		t.Fatalf("ActorSnapshot() error = %v", err)
	}
	nextDispatchAt := now
	policyExpiresAt := now.Add(time.Hour)
	promotions := &recordingPromotionCreationService{
		record: promotion.Promotion{
			ID:                  promotionID,
			Source:              promotion.SourceSlipramp,
			Integration:         "prod",
			ExternalPromotionID: "external-dns-prod-slipramp-" + promotionID.String(),
			StageID:             targetStageID,
			StageSnapshot:       promotion.PromotionStageSnapshot{Project: "kargo-core", Name: "external-dns-prod"},
			ReviewContext: &promotion.PromotionReviewContext{
				RepositoryID:       uuid.New(),
				RepositorySnapshot: promotion.PromotionRepositorySnapshot{Name: "ops"},
				TargetBranch:       "stage/external-dns/prod",
			},
			PolicySnapshot:          promotion.PromotionPolicySnapshot{EffectiveMode: "automatic"},
			SelectedFreightSnapshot: &promotion.FreightItem{Origin: "Warehouse/external-dns", Name: "freight-42", Artifacts: []promotion.FreightArtifact{}},
			Lifecycle:               promotion.PromotionLifecycle{State: promotion.LifecycleCreating},
			CreationDispatch:        promotion.CreationDispatchState{NextAttemptAt: &nextDispatchAt},
			RequestedByPrincipalID:  authentication.Principal.ID,
			RequestedBySnapshot:     actor,
			CreatedAt:               now,
			UpdatedAt:               now,
		},
	}
	httpHandler := NewHTTP(
		Dependencies{
			PromotionCreations: promotions,
			PromotionReviews:   &recordingPromotionReviewService{},
			ProductAuthentication: &recordingProductAuthenticationService{
				authentication: authentication,
			},
		},
		HTTPOptions{},
	)
	request := authenticatedProductRequest(
		http.MethodPost,
		"/api/v1/promotion-stages/"+targetStageID.String()+"/promotions",
		`{"freightName":"freight-42","policy":{"mode":"review-required","expiresAt":"2026-10-23T13:00:00Z"}}`,
	)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()

	httpHandler.ServeHTTP(response, request)

	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusCreated, response.Body)
	}
	if response.Header().Get("Location") != "/api/v1/promotions/"+promotionID.String() {
		t.Errorf("Location = %q", response.Header().Get("Location"))
	}
	if promotions.request.TargetStageID != targetStageID || promotions.request.SourceStageID != uuid.Nil ||
		promotions.request.FreightName != "freight-42" ||
		promotions.request.Principal.ID != authentication.Principal.ID || promotions.request.Policy == nil ||
		promotions.request.Policy.Mode != promotion.PolicyModeReviewRequired ||
		promotions.request.Policy.ExpiresAt == nil ||
		!promotions.request.Policy.ExpiresAt.Equal(policyExpiresAt) {
		t.Errorf("creation request = %#v", promotions.request)
	}
	for _, expected := range []string{promotionID.String(), `"source":"slipramp"`, `"status":"creating"`} {
		if !strings.Contains(response.Body.String(), expected) {
			t.Errorf("response %q does not contain %q", response.Body.String(), expected)
		}
	}
	if strings.Contains(response.Body.String(), `"kargoUrl"`) {
		t.Errorf("creating Promotion response enabled Kargo link: %s", response.Body)
	}
}

func TestPromotionExternalLinksUseSuccessfulDispatchAndStageSnapshot(t *testing.T) {
	t.Parallel()

	record := promotion.Promotion{
		Source:              promotion.SourceSlipramp,
		Integration:         "prod",
		ExternalPromotionID: "external-dns-prod-slipramp-018f90ff-9fd8-7b5f-b7e1-f32ff54c1930",
		StageSnapshot: promotion.PromotionStageSnapshot{
			Project: "kargo-core",
			Name:    "external-dns-prod",
			Enrichment: &promotion.PromotionStageEnrichment{
				Application: "external-dns",
				Environment: "prod",
			},
		},
		ReviewContext: &promotion.PromotionReviewContext{
			RepositoryID:       uuid.New(),
			RepositorySnapshot: promotion.PromotionRepositorySnapshot{Name: "ops"},
			TargetBranch:       "main",
		},
		PolicySnapshot: promotion.PromotionPolicySnapshot{EffectiveMode: "review-required"},
		Lifecycle:      promotion.PromotionLifecycle{State: promotion.LifecyclePreparing},
		RequestedBySnapshot: productidentity.ActorSnapshot{
			PrincipalID: uuid.New(),
			Kind:        productidentity.KindUser,
			DisplayName: "Operator",
		},
	}
	record.RequestedByPrincipalID = record.RequestedBySnapshot.PrincipalID
	integrations := promotion.IntegrationSet{"prod": {
		UIURL:        "https://kargo.example.com",
		ArgoCDUIURLs: map[string]string{"prod": "https://argocd.example.com"},
	}}

	h := newHandler(Dependencies{
		KargoIntegrations: integrations,
		GateSources:       gate.SourceSet{"prod": gate.PrometheusSource{PublicURL: "https://metrics.example.com"}},
	})
	gates := gate.Summary{{
		Name: "healthy", State: gate.RequirementUnevaluated,
		Key: "repository/healthy", Version: "current", Origin: gate.RepositoryOrigin, Type: gate.PrometheusType,
		Scope:  gate.Scope{Kind: gate.RepositoryScope, ID: uuid.New()},
		Policy: &gate.PrometheusDefinition{Source: "prod", Query: "up"},
	}}
	body, err := h.promotionResponse(promotion.PromotionReview{Promotion: record}, nil, gates)
	if err != nil {
		t.Fatalf("promotionResponse() error = %v", err)
	}
	if len(body.Gates.Requirements) != 1 || body.Gates.Requirements[0].QueryURL == nil ||
		*body.Gates.Requirements[0].QueryURL != "https://metrics.example.com/query?g0.expr=up&g0.tab=graph" {
		t.Errorf("Promotion Gate viewer = %#v", body.Gates)
	}
	if body.KargoURL != nil {
		t.Errorf("undispatched operator Promotion KargoURL = %q", *body.KargoURL)
	}
	if body.ArgoCdURL == nil || *body.ArgoCdURL !=
		"https://argocd.example.com/applications/external-dns" {
		t.Errorf("Promotion ArgoCdURL = %v", body.ArgoCdURL)
	}

	uid := "promotion-uid"
	record.KargoExecution.PromotionUID = &uid
	body, err = h.promotionResponse(
		promotion.PromotionReview{Promotion: record},
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("dispatched promotionResponse() error = %v", err)
	}
	if body.KargoURL == nil || *body.KargoURL !=
		"https://kargo.example.com/project/kargo-core/promotion/"+record.ExternalPromotionID {
		t.Errorf("dispatched operator Promotion KargoURL = %v", body.KargoURL)
	}
}

func TestPromotionResponseOmitsUnavailableReviewContext(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.November, 10, 18, 0, 0, 0, time.UTC)
	nextAttemptAt := now.Add(time.Minute)
	record := promotion.Promotion{
		ID:                      uuid.New(),
		Source:                  promotion.SourceSlipramp,
		Integration:             "prod",
		ExternalPromotionID:     "native-promotion",
		StageID:                 uuid.New(),
		StageSnapshot:           promotion.PromotionStageSnapshot{Project: "kargo-core", Name: "native-prod"},
		PolicySnapshot:          promotion.PromotionPolicySnapshot{EffectiveMode: promotion.PolicyModeAutomatic},
		SelectedFreightSnapshot: &promotion.FreightItem{Origin: "Warehouse/native", Name: "freight-42"},
		Lifecycle:               promotion.PromotionLifecycle{State: promotion.LifecycleApproved},
		CreationDispatch:        promotion.CreationDispatchState{NextAttemptAt: &nextAttemptAt},
		RequestedBySnapshot: productidentity.ActorSnapshot{
			PrincipalID: uuid.New(), Kind: productidentity.KindUser, DisplayName: "Operator",
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
	record.RequestedByPrincipalID = record.RequestedBySnapshot.PrincipalID

	body, err := (&Handler{}).promotionResponse(
		promotion.PromotionReview{Promotion: record},
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("promotionResponse() error = %v", err)
	}
	if body.ReviewContext != nil || body.StageSnapshot.Enrichment != nil || body.ArgoCdURL != nil ||
		body.CreationDispatch.Phase != api.PromotionCreationDispatchPhaseAwaitingDelivery {
		t.Fatalf("native Promotion response = %#v", body)
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}
	for _, unavailable := range []string{`"reviewContext"`, `"enrichment"`, `"argoCdUrl"`, `"targetBranch"`} {
		if strings.Contains(string(encoded), unavailable) {
			t.Errorf("native Promotion response includes %s: %s", unavailable, encoded)
		}
	}
}

func TestPromotionResponseShowsBlockedCancellation(t *testing.T) {
	t.Parallel()

	reason := "Kargo Promotion has a different owner."
	record := promotion.Promotion{
		Source:       promotion.SourceKargo,
		Cancellation: promotion.Cancellation{RequestedAt: new(time.Now().UTC()), BlockedReason: &reason},
		Lifecycle:    promotion.PromotionLifecycle{State: promotion.LifecycleApproved},
	}
	body, err := (&Handler{}).promotionResponse(promotion.PromotionReview{Promotion: record}, nil, nil)
	if err != nil || body.Cancellation.State != api.CancellationStateBlocked ||
		body.Cancellation.BlockedReason == nil || *body.Cancellation.BlockedReason != reason ||
		body.KargoOutcome != nil || body.KargoPromotionUID != nil {
		t.Fatalf("blocked cancellation = %#v, %v", body.Cancellation, err)
	}
}

func TestSubmitKargoPromotionReturnsDurableState(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.October, 21, 12, 0, 0, 0, time.UTC)
	promotionID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1904")
	promotions := &recordingPromotionService{
		record: promotion.Promotion{
			ID:                  promotionID,
			ExternalPromotionID: "external-dns-01jbe4q8",
			Lifecycle:           promotion.PromotionLifecycle{State: promotion.LifecycleApproved},
			UpdatedAt:           now,
		},
		status: promotion.KargoResponseStatusGated,
	}
	authentication := productAuthentication(
		productidentity.RoleOperator,
		productidentity.AuthenticationMethodAPIKey,
		[]productidentity.Scope{productidentity.ScopePromotionsSubmit},
	)
	authentication.Principal.Kind = productidentity.KindServiceAccount
	httpHandler := NewHTTP(
		Dependencies{
			PromotionRequests: promotions,
			ProductAuthentication: &recordingProductAuthenticationService{
				authentication: authentication,
			},
		},
		HTTPOptions{},
	)
	request := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/api/v1/kargo/prod/promotions",
		strings.NewReader(`{
          "externalPromotionId":"external-dns-01jbe4q8",
          "project":"kargo-core",
          "stage":"external-dns-prod",
          "baseRevision":"8b7f1d217a6b0000000000000000000000000000",
          "candidateRevision":"f4cb21a88e1d0000000000000000000000000000",
          "candidateBranch":"kargo/promotion/external-dns-01jbe4q8"
        }`),
	)
	request.Header.Set("Authorization", "Bearer kargo-key")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()

	httpHandler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusOK, response.Body)
	}
	if promotions.integration != "prod" || promotions.request.Project != "kargo-core" ||
		promotions.principal.ID != authentication.Principal.ID {
		t.Errorf("submission = %#v", promotions)
	}
	for _, expected := range []string{promotionID.String(), `"status":"gated"`, `"reviewRequired":false`} {
		if !strings.Contains(response.Body.String(), expected) {
			t.Errorf("response %q does not contain %q", response.Body.String(), expected)
		}
	}
}

func TestSubmitKargoPromotionMapsConflicts(t *testing.T) {
	t.Parallel()

	authentication := productAuthentication(
		productidentity.RoleOperator,
		productidentity.AuthenticationMethodAPIKey,
		[]productidentity.Scope{productidentity.ScopePromotionsSubmit},
	)
	authentication.Principal.Kind = productidentity.KindServiceAccount
	for _, conflict := range []error{promotion.ErrStageStale, promotion.ErrTransitionConflict} {
		t.Run(conflict.Error(), func(t *testing.T) {
			httpHandler := NewHTTP(
				Dependencies{
					PromotionRequests: &recordingPromotionService{err: conflict},
					ProductAuthentication: &recordingProductAuthenticationService{
						authentication: authentication,
					},
				},
				HTTPOptions{},
			)
			request := httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/api/v1/kargo/prod/promotions",
				strings.NewReader(`{
          "externalPromotionId":"external-dns-01jbe4q8",
          "project":"kargo-core",
          "stage":"external-dns-prod",
          "baseRevision":"8b7f1d217a6b0000000000000000000000000000",
          "candidateRevision":"f4cb21a88e1d0000000000000000000000000000",
          "candidateBranch":"kargo/promotion/external-dns-01jbe4q8"
        }`),
			)
			request.Header.Set("Authorization", "Bearer kargo-key")
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()

			httpHandler.ServeHTTP(response, request)

			assertProblem(t, response, http.StatusConflict)
		})
	}
}

func TestListPromotionsUsesOperatorFilters(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.October, 21, 12, 0, 0, 0, time.UTC)
	promotionID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1904")
	stageID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1905")
	repositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1906")
	commitSHA := "f4cb21a88e1d0000000000000000000000000000"
	reviews := &recordingPromotionReviewService{
		promotions: promotion.PromotionReviewList{
			Items: []promotion.PromotionReview{{Promotion: promotion.Promotion{
				ID:                  promotionID,
				Source:              promotion.SourceKargo,
				Integration:         "prod",
				ExternalPromotionID: "external-dns-01jbe4q8",
				StageID:             stageID,
				StageSnapshot: promotion.PromotionStageSnapshot{
					Project: "kargo-core", Name: "external-dns-prod",
					Enrichment: &promotion.PromotionStageEnrichment{Application: "external-dns"},
				},
				ReviewContext: &promotion.PromotionReviewContext{
					RepositoryID:       repositoryID,
					RepositorySnapshot: promotion.PromotionRepositorySnapshot{Name: "ops"},
					TargetBranch:       "stage/external-dns/prod",
					Git: &promotion.PromotionGitContext{
						BaseRevision:      "8b7f1d217a6b0000000000000000000000000000",
						CandidateRevision: "f4cb21a88e1d0000000000000000000000000000",
						CandidateBranch:   "kargo/promotion/external-dns-01jbe4q8",
					},
				},
				PolicySnapshot:         promotion.PromotionPolicySnapshot{EffectiveMode: "review-required"},
				ReviewRequired:         true,
				Lifecycle:              promotion.PromotionLifecycle{State: promotion.LifecyclePending},
				RequestedBySnapshot:    productidentity.ActorSnapshot{PrincipalID: uuid.New(), Kind: productidentity.KindServiceAccount, DisplayName: "Kargo"},
				RequestedByPrincipalID: uuid.New(),
				CreatedAt:              now,
				UpdatedAt:              now,
			}}},
			Total:  1,
			Limit:  10,
			Offset: 2,
		},
		gates: map[uuid.UUID]gate.Summary{
			promotionID: {
				{
					Name: "network-idle", Title: "Network idle",
					Key: "repository/network-idle", Version: "current", Type: gate.PrometheusType,
					Origin: gate.RepositoryOrigin, Scope: gate.Scope{Kind: gate.RepositoryScope, ID: repositoryID},
					State: gate.RequirementBlocking,
				},
			},
		},
	}
	// The response snapshot is immutable and independently validated by the
	// domain store. Keep the actor IDs aligned for the API conversion.
	record := &reviews.promotions.Items[0].Promotion
	record.RequestedByPrincipalID = record.RequestedBySnapshot.PrincipalID
	httpHandler := NewHTTP(
		Dependencies{
			PromotionReviews: reviews,
			KargoIntegrations: promotion.IntegrationSet{
				"prod": {UIURL: "https://kargo.example.com"},
			},
			ProductAuthentication: &recordingProductAuthenticationService{
				authentication: productAuthentication(
					productidentity.RoleViewer,
					productidentity.AuthenticationMethodAPIKey,
					[]productidentity.Scope{productidentity.ScopeRead},
				),
			},
		},
		HTTPOptions{},
	)
	request := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/api/v1/promotions?status=pending&integration=prod&cluster=colo&project=kargo-core&application=external-dns&stageId="+
			stageID.String()+"&repositoryId="+repositoryID.String()+"&commitSha="+commitSHA+
			"&creationDispatch=not-applicable&kargoOutcome=Failed&limit=10&offset=2",
		nil,
	)
	request.Header.Set("Authorization", "Bearer viewer-key")
	response := httptest.NewRecorder()

	httpHandler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusOK, response.Body)
	}
	if reviews.promotionFilter.Status != promotion.LifecyclePending ||
		reviews.promotionFilter.CreationDispatch != promotion.CreationDispatchNotApplicable ||
		reviews.promotionFilter.KargoOutcome != promotion.KargoPhaseFailed ||
		reviews.promotionFilter.RepositoryID == nil ||
		*reviews.promotionFilter.RepositoryID != repositoryID ||
		reviews.promotionFilter.CommitSHA != commitSHA ||
		reviews.promotionFilter.Integration != "prod" || reviews.promotionFilter.Cluster != "colo" ||
		reviews.promotionFilter.Project != "kargo-core" ||
		reviews.promotionFilter.Application != "external-dns" || reviews.promotionFilter.StageID == nil ||
		*reviews.promotionFilter.StageID != stageID || reviews.promotionFilter.Limit != 10 ||
		reviews.promotionFilter.Offset != 2 {
		t.Errorf("Promotion filter = %#v", reviews.promotionFilter)
	}
	var list api.PromotionList
	if err := json.Unmarshal(response.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || list.Items[0].Gates.State != api.GateSummaryStateWaiting ||
		len(list.Items[0].Gates.Requirements) != 1 {
		t.Fatalf("Promotion Gate summary = %#v", list.Items)
	}
	requirement := list.Items[0].Gates.Requirements[0]
	if requirement.Key != "repository/network-idle" || requirement.Name != "network-idle" || requirement.Title == nil ||
		*requirement.Title != "Network idle" || requirement.State != api.GateRequirementStateBlocking ||
		requirement.Scope.ID != repositoryID || requirement.Version == nil || *requirement.Version != "current" {
		t.Errorf("Promotion Gate requirement = %#v", requirement)
	}
	for _, expected := range []string{
		promotionID.String(),
		`"total":1`,
		`"status":"pending"`,
		`"kargoUrl":"https://kargo.example.com/project/kargo-core/promotion/external-dns-01jbe4q8"`,
	} {
		if !strings.Contains(response.Body.String(), expected) {
			t.Errorf("response %q does not contain %q", response.Body.String(), expected)
		}
	}
}

func TestDecidePromotionUsesAuthenticatedActor(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.October, 21, 12, 0, 0, 0, time.UTC)
	promotionID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1904")
	actor := productidentity.ActorSnapshot{
		PrincipalID: uuid.New(),
		Kind:        productidentity.KindUser,
		DisplayName: "Review operator",
	}
	comment := "Validated the RBAC migration"
	reviews := &recordingPromotionReviewService{
		review: promotion.PromotionReview{
			Promotion: promotion.Promotion{
				ID:                  promotionID,
				Integration:         "prod",
				ExternalPromotionID: "external-dns-01jbe4q8",
				StageID:             uuid.New(),
				StageSnapshot:       promotion.PromotionStageSnapshot{Name: "external-dns-prod"},
				ReviewContext: &promotion.PromotionReviewContext{
					RepositoryID:       uuid.New(),
					RepositorySnapshot: promotion.PromotionRepositorySnapshot{Name: "ops"},
					TargetBranch:       "stage/external-dns/prod",
					Git: &promotion.PromotionGitContext{
						BaseRevision:      "8b7f1d217a6b0000000000000000000000000000",
						CandidateRevision: "f4cb21a88e1d0000000000000000000000000000",
						CandidateBranch:   "kargo/promotion/external-dns-01jbe4q8",
					},
				},
				PolicySnapshot:         promotion.PromotionPolicySnapshot{EffectiveMode: "review-required"},
				ReviewRequired:         true,
				Lifecycle:              promotion.PromotionLifecycle{State: promotion.LifecycleApproved},
				RequestedByPrincipalID: uuid.New(),
				RequestedBySnapshot:    productidentity.ActorSnapshot{PrincipalID: uuid.New(), Kind: productidentity.KindServiceAccount, DisplayName: "Kargo"},
				CreatedAt:              now,
				UpdatedAt:              now,
			},
			Decision: &promotion.Decision{
				PromotionID:          promotionID,
				Decision:             promotion.DecisionApproved,
				Comment:              &comment,
				DecidedByPrincipalID: actor.PrincipalID,
				DecidedBySnapshot:    actor,
				DecidedAt:            now,
			},
		},
	}
	reviews.review.Promotion.RequestedByPrincipalID = reviews.review.Promotion.RequestedBySnapshot.PrincipalID
	authentication := productAuthentication(
		productidentity.RoleOperator,
		productidentity.AuthenticationMethodAPIKey,
		[]productidentity.Scope{productidentity.ScopePromotionsWrite},
	)
	httpHandler := NewHTTP(
		Dependencies{
			PromotionReviews: reviews,
			ProductAuthentication: &recordingProductAuthenticationService{
				authentication: authentication,
			},
		},
		HTTPOptions{},
	)
	request := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPut,
		"/api/v1/promotions/"+promotionID.String()+"/decision",
		strings.NewReader(`{"decision":"approved","comment":"Validated the RBAC migration"}`),
	)
	request.Header.Set("Authorization", "Bearer operator-key")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()

	httpHandler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusOK, response.Body)
	}
	if reviews.decision.Principal.ID != authentication.Principal.ID ||
		reviews.decision.Decision != promotion.DecisionApproved || reviews.decision.Comment == nil ||
		*reviews.decision.Comment != comment {
		t.Errorf("decision request = %#v", reviews.decision)
	}
}
