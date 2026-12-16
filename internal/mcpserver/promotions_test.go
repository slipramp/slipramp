package mcpserver

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/slipramp/slipramp/internal/cancellation"
	"github.com/slipramp/slipramp/internal/productidentity"
	"github.com/slipramp/slipramp/internal/promotion"
	"github.com/slipramp/slipramp/internal/promotion/projection"
)

type recordingPromotions struct {
	stageFilter     projection.StageListFilter
	stages          projection.StageList
	promotionFilter promotion.PromotionListFilter
	promotions      promotion.PromotionReviewList
	getID           uuid.UUID
	request         promotion.DecisionRequest
	review          promotion.PromotionReview
	err             error
}

func (r *recordingPromotions) ListStages(
	_ context.Context, filter projection.StageListFilter,
) (projection.StageList, error) {
	r.stageFilter = filter
	return r.stages, nil
}

func (r *recordingPromotions) ListPromotions(
	_ context.Context, filter promotion.PromotionListFilter,
) (promotion.PromotionReviewList, error) {
	r.promotionFilter = filter
	return r.promotions, nil
}

func (r *recordingPromotions) GetPromotion(_ context.Context, id uuid.UUID) (promotion.PromotionReview, error) {
	r.getID = id
	return r.review, r.err
}

func (r *recordingPromotions) Decide(
	_ context.Context, request promotion.DecisionRequest,
) (promotion.PromotionReview, error) {
	r.request = request
	return r.review, r.err
}

func promotionClient(t *testing.T, auth productidentity.Authentication, service *recordingPromotions) *mcp.ClientSession {
	t.Helper()
	deps := testDependencies(auth)
	deps.Stages, deps.Promotions = service, service
	handler, err := NewHTTP(deps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return connectTestClient(t, handler, testAPIKey)
}

func TestDiscoverStageAndPromotionForGateTools(t *testing.T) {
	t.Parallel()
	stageID, promotionID := uuid.New(), uuid.New()
	inventory := &recordingPromotions{
		stages: projection.StageList{Items: []projection.StageDetail{{
			Integration: "delivery", ClusterName: "homelab", Project: "apps",
			Stage: projection.ProjectStage{Stage: promotion.Stage{ID: stageID, Name: "prod"}},
		}}, Total: 1, Limit: promotion.DefaultListLimit},
		promotions: promotion.PromotionReviewList{Items: []promotion.PromotionReview{{
			Promotion: promotion.Promotion{
				ID: promotionID, Integration: "delivery", StageID: stageID, CreatedAt: time.Now().UTC(),
				StageSnapshot:       promotion.PromotionStageSnapshot{Name: "prod", Project: "apps", ClusterName: "homelab"},
				ExternalPromotionID: "rollout", Lifecycle: promotion.PromotionLifecycle{State: promotion.LifecycleApproved},
			},
		}}, Total: 3, Offset: 2, Limit: 1},
	}
	auth := testAuthentication(productidentity.ScopeRead)
	auth.Principal.Role = productidentity.RoleViewer
	client := promotionClient(t, auth, inventory)
	var stages promotionInventoryPage[stageOutput]
	args := map[string]any{"project": "apps", "integration": "delivery", "cluster": "homelab"}
	decodeStructuredContent(t, callTool(t, client, "list_promotion_stages", args), &stages)
	wantFilter := projection.StageListFilter{
		Project: "apps", Integration: "delivery", Cluster: "homelab", Limit: promotion.DefaultListLimit,
	}
	if inventory.stageFilter != wantFilter ||
		len(stages.Items) != 1 || stages.Items[0].ID != stageID.String() || stages.Items[0].Name != "prod" {
		t.Fatalf("Stage filter = %#v, page = %#v", inventory.stageFilter, stages)
	}
	var records promotionInventoryPage[promotionOutput]
	args["stageId"], args["limit"], args["offset"] = stages.Items[0].ID, 1, 2
	decodeStructuredContent(t, callTool(t, client, "list_promotions", args), &records)
	filter := inventory.promotionFilter
	if filter.StageID == nil || *filter.StageID != stageID || filter.Limit != 1 || filter.Offset != 2 ||
		len(records.Items) != 1 || records.Items[0].ID != promotionID.String() || records.Items[0].Stage != stages.Items[0] ||
		records.Total != 3 || records.Offset != 2 || records.Items[0].Lifecycle != promotion.LifecycleApproved {
		t.Fatalf("Promotion filter = %#v, page = %#v", filter, records)
	}
	requireToolError(t, client, "list_promotions", map[string]any{"stageId": "bad"}, "UUID")
}

func TestInspectPendingPromotion(t *testing.T) {
	t.Parallel()

	id, runID, gitID, argoID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	expiry := time.Now().UTC().Add(time.Hour)
	record := promotion.Promotion{
		ID: id, StageID: uuid.New(), ReviewRequired: true,
		StageSnapshot: promotion.PromotionStageSnapshot{Name: "prod", ClusterName: "colo", Project: "apps"},
		Lifecycle:     promotion.PromotionLifecycle{State: promotion.LifecyclePending, ExpiresAt: &expiry},
		ReviewContext: &promotion.PromotionReviewContext{
			RepositoryID: uuid.New(), RepositorySnapshot: promotion.PromotionRepositorySnapshot{Name: "apps"},
			TargetBranch: "prod",
			Git: &promotion.PromotionGitContext{
				BaseRevision: testCommitSHA("a"), CandidateRevision: testCommitSHA("b"),
				CandidateBranch: "kargo/promotion/rollout",
			},
		},
		Preparation: promotion.PreparationState{RunID: &runID, GitDiffArtifactID: &gitID, ArgoDiffArtifactID: &argoID},
	}
	review := promotion.PromotionReview{Promotion: record}
	service := &recordingPromotions{
		review: review,
		promotions: promotion.PromotionReviewList{
			Items: []promotion.PromotionReview{review}, Total: 1, Limit: promotion.DefaultListLimit,
		},
	}
	auth := testAuthentication(productidentity.ScopeRead)
	auth.Principal.Role = productidentity.RoleViewer
	client := promotionClient(t, auth, service)

	var page promotionInventoryPage[promotionOutput]
	filter := map[string]any{"status": "pending", "cancellationState": "not-requested"}
	decodeStructuredContent(t, callTool(t, client, "list_promotions", filter), &page)
	if service.promotionFilter.Status != promotion.LifecyclePending ||
		service.promotionFilter.CancellationState != cancellation.NotRequested ||
		len(page.Items) != 1 || !page.Items[0].ReviewRequired || page.Items[0].CancellationState != cancellation.NotRequested {
		t.Fatalf("Promotion filter = %#v, page = %#v", service.promotionFilter, page)
	}

	args := map[string]any{"promotionId": page.Items[0].ID}
	var out promotionReviewOutput
	decodeStructuredContent(t, callTool(t, client, "get_promotion", args), &out)
	if service.getID != id || out.ID != id.String() || out.Stage.Name != "prod" || out.Decision != nil ||
		out.Lifecycle != promotion.LifecyclePending || out.ExpiresAt == nil || !out.ExpiresAt.Equal(expiry) {
		t.Fatalf("get_promotion(%s) = %#v", service.getID, out)
	}
	if out.RepositoryID == nil || *out.RepositoryID != record.ReviewContext.RepositoryID || out.RepositoryName != "apps" ||
		out.TargetBranch != "prod" || out.CandidateBranch != "kargo/promotion/rollout" ||
		out.BaseRevision != testCommitSHA("a") || out.CandidateRevision != testCommitSHA("b") {
		t.Fatalf("unexpected Git context in %#v", out)
	}
	if out.PreparationRunID == nil || *out.PreparationRunID != runID ||
		out.GitDiffArtifactID == nil || *out.GitDiffArtifactID != gitID ||
		out.ArgoDiffArtifactID == nil || *out.ArgoDiffArtifactID != argoID {
		t.Fatalf("unexpected preparation IDs in %#v", out)
	}
	service.err = promotion.ErrPromotionNotFound
	requireToolError(t, client, "get_promotion", args, "not found")
	service.err = errors.New("internal database detail")
	requireToolError(t, client, "get_promotion", args, errInternalToolCall.Error())
}

func TestDecidePromotion(t *testing.T) {
	t.Parallel()

	auth := testAuthentication(productidentity.ScopePromotionsWrite)
	actor, err := auth.Principal.ActorSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		decision promotion.DecisionValue
		comment  *string
	}{
		{promotion.DecisionApproved, nil},
		{promotion.DecisionRejected, new("Keep the previous image until the rollout is fixed.")},
	} {
		t.Run(string(tc.decision), func(t *testing.T) {
			id := uuid.New()
			decidedAt := time.Now().UTC()
			service := &recordingPromotions{review: promotion.PromotionReview{
				Promotion: promotion.Promotion{
					ID: id, ReviewRequired: true,
					Lifecycle: promotion.PromotionLifecycle{State: promotion.LifecycleState(tc.decision)},
				},
				Decision: &promotion.Decision{
					Decision: tc.decision, Comment: tc.comment, DecidedAt: decidedAt, DecidedBySnapshot: actor,
				},
			}}
			var logs bytes.Buffer
			deps := testDependencies(auth)
			deps.Promotions = service
			handler, err := NewHTTP(deps, Options{Logger: slog.New(slog.NewJSONHandler(&logs, nil))})
			if err != nil {
				t.Fatal(err)
			}
			client := connectTestClient(t, handler, testAPIKey)
			args := map[string]any{"promotionId": id, "decision": tc.decision}
			if tc.comment != nil {
				args["comment"] = *tc.comment
			}
			var out promotionReviewOutput
			decodeStructuredContent(t, callTool(t, client, "decide_promotion", args), &out)
			req := service.request
			if req.PromotionID != id || req.Principal.ID != actor.PrincipalID || req.Decision != tc.decision ||
				!reflect.DeepEqual(req.Comment, tc.comment) {
				t.Fatalf("decision request = %#v", req)
			}
			if out.ID != id.String() || out.Lifecycle != promotion.LifecycleState(tc.decision) ||
				out.Decision == nil || string(out.Decision.Decision) != string(tc.decision) ||
				out.Decision.DecidedBy.PrincipalID != actor.PrincipalID || !out.Decision.DecidedAt.Equal(decidedAt) ||
				!reflect.DeepEqual(out.Decision.Comment, tc.comment) {
				t.Fatalf("decision response = %#v", out)
			}
			if !strings.Contains(logs.String(), `"promotion_id":"`+id.String()+`"`) ||
				(tc.comment != nil && strings.Contains(logs.String(), *tc.comment)) {
				t.Errorf("decision logs = %s", logs.String())
			}
		})
	}
}

func TestPromotionReviewPermissions(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	write := productidentity.ScopePromotionsWrite
	operator := productidentity.RoleOperator
	for _, tc := range []struct {
		name  string
		role  productidentity.Role
		scope productidentity.Scope
	}{
		{"viewer with write scope", productidentity.RoleViewer, write},
		{"read only", operator, productidentity.ScopeRead},
		{"submit only", operator, productidentity.ScopePromotionsSubmit},
		{"override only", operator, productidentity.ScopePromotionsOverrideGates},
		{"Run write only", operator, productidentity.ScopeRunsWrite},
	} {
		t.Run(tc.name, func(t *testing.T) {
			auth := testAuthentication(tc.scope)
			auth.Principal.Role = tc.role
			service := &recordingPromotions{}
			client := promotionClient(t, auth, service)
			args := map[string]any{"promotionId": id, "decision": "approved"}
			requireToolError(t, client, "decide_promotion", args, "not authorized")
			if service.request.PromotionID != uuid.Nil {
				t.Fatal("unauthorized decision reached the review service")
			}
		})
	}
}

func TestPromotionDecisionErrors(t *testing.T) {
	t.Parallel()

	service := &recordingPromotions{}
	observer := &recordingToolCallObserver{}
	deps := testDependencies(testAuthentication(productidentity.ScopePromotionsWrite))
	deps.Promotions, deps.ToolCallObserver = service, observer
	handler, err := NewHTTP(deps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	client := connectTestClient(t, handler, testAPIKey)
	id := uuid.New()
	requireToolError(t, client, "get_promotion", map[string]any{"promotionId": id}, "not authorized")
	args := map[string]any{"promotionId": uuid.Nil, "decision": "approved"}
	requireToolError(t, client, "decide_promotion", args, "UUID")
	args["promotionId"], args["decision"] = id, "maybe"
	requireToolError(t, client, "decide_promotion", args, "decision")
	args["decision"], args["principalId"] = "approved", uuid.New()
	requireToolError(t, client, "decide_promotion", args, "principalId")
	delete(args, "principalId")
	for _, comment := range []string{"", strings.Repeat("a", 4097)} {
		args["comment"] = comment
		requireToolError(t, client, "decide_promotion", args, "comment")
	}
	delete(args, "comment")
	if service.getID != uuid.Nil || service.request.PromotionID != uuid.Nil {
		t.Fatal("unauthorized read or malformed decision reached the review service")
	}

	for _, tc := range []struct {
		err     error
		message string
		outcome ToolCallOutcome
	}{
		{promotion.ErrInvalid, "invalid promotion", ToolCallRejected},
		{promotion.ErrPromotionNotFound, "not found", ToolCallRejected},
		{promotion.ErrTransitionConflict, "pending, unexpired", ToolCallRejected},
		{promotion.ErrDecisionConflict, "different immutable decision", ToolCallRejected},
		{errors.New("internal database detail"), errInternalToolCall.Error(), ToolCallFailed},
	} {
		service.err = tc.err
		requireToolError(t, client, "decide_promotion", args, tc.message)
		if last := observer.calls[len(observer.calls)-1]; last.tool != "decide_promotion" || last.result != tc.outcome {
			t.Errorf("observation for %v = %#v", tc.err, last)
		}
	}
}
