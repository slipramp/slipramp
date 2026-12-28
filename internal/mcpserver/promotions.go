package mcpserver

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/slipramp/slipramp/internal/api"
	"github.com/slipramp/slipramp/internal/cancellation"
	"github.com/slipramp/slipramp/internal/productidentity"
	"github.com/slipramp/slipramp/internal/promotion"
	"github.com/slipramp/slipramp/internal/promotion/projection"
)

type StageInventory interface {
	ListStages(context.Context, projection.StageListFilter) (projection.StageList, error)
}

type PromotionReviewService interface {
	ListPromotions(context.Context, promotion.PromotionListFilter) (promotion.PromotionReviewList, error)
	GetPromotion(context.Context, uuid.UUID) (promotion.PromotionReview, error)
	Decide(context.Context, promotion.DecisionRequest) (promotion.PromotionReview, error)
}

type promotionInventoryInput struct {
	Integration string `json:"integration,omitempty" jsonschema:"Optional Kargo integration name."`
	Cluster     string `json:"cluster,omitempty" jsonschema:"Optional Cluster name."`
	Project     string `json:"project,omitempty" jsonschema:"Optional Kargo Project (namespace)."`
	Limit       int32  `json:"limit,omitempty" jsonschema:"Maximum items from 1 to 200. Defaults to 50."`
	Offset      int32  `json:"offset,omitempty" jsonschema:"Zero-based pagination offset."`
}

func (input promotionInventoryInput) limit() int {
	if input.Limit == 0 {
		return promotion.DefaultListLimit
	}
	return int(input.Limit)
}

type listPromotionsInput struct {
	promotionInventoryInput
	StageID           string                   `json:"stageId,omitempty" jsonschema:"Optional destination Stage UUID from list_promotion_stages."`
	Status            promotion.LifecycleState `json:"status,omitempty" jsonschema:"Optional review lifecycle: creating, preparing, pending, approved, rejected, expired, or error."`
	CancellationState cancellation.State       `json:"cancellationState,omitempty" jsonschema:"Filter by not-requested, requested, blocked, completed, or overtaken."`
}

type promotionIDInput struct {
	PromotionID string `json:"promotionId" jsonschema:"Slipramp Promotion UUID from list_promotions."`
}

func (input promotionIDInput) attributes() []any {
	return appendUUIDToolCallAttribute(nil, "promotion_id", input.PromotionID)
}

type decidePromotionInput struct {
	promotionIDInput
	Decision promotion.DecisionValue `json:"decision" jsonschema:"Immutable review decision: approved or rejected."`
	Comment  *string                 `json:"comment,omitempty" jsonschema:"Optional single-line review comment without surrounding whitespace."`
}

type promotionInventoryPage[T any] struct {
	Items  []T `json:"items"`
	Total  int `json:"total"`
	Limit  int `json:"limit"`
	Offset int `json:"offset"`
}

type stageOutput struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Integration string `json:"integration"`
	Cluster     string `json:"cluster"`
	Project     string `json:"project"`
}

type promotionOutput struct {
	ID                  string                   `json:"id"`
	ExternalPromotionID string                   `json:"externalPromotionId"`
	Stage               stageOutput              `json:"stage"`
	Lifecycle           promotion.LifecycleState `json:"lifecycle"`
	CancellationState   cancellation.State       `json:"cancellationState"`
	ReviewRequired      bool                     `json:"reviewRequired"`
	ExpiresAt           *time.Time               `json:"expiresAt,omitempty"`
	CreatedAt           time.Time                `json:"createdAt"`
}

type promotionReviewOutput struct {
	promotionOutput
	CancellationBlockedReason *string                `json:"cancellationBlockedReason,omitempty"`
	RequestedBy               api.ActorSnapshot      `json:"requestedBy"`
	SelectedFreightName       string                 `json:"selectedFreightName,omitempty"`
	RepositoryID              *uuid.UUID             `json:"repositoryId,omitempty"`
	RepositoryName            string                 `json:"repositoryName,omitempty"`
	TargetBranch              string                 `json:"targetBranch,omitempty"`
	BaseRevision              string                 `json:"baseRevision,omitempty"`
	CandidateRevision         string                 `json:"candidateRevision,omitempty"`
	CandidateBranch           string                 `json:"candidateBranch,omitempty"`
	PreparationRunID          *uuid.UUID             `json:"preparationRunId,omitempty"`
	GitDiffArtifactID         *uuid.UUID             `json:"gitDiffArtifactId,omitempty"`
	ArgoDiffArtifactID        *uuid.UUID             `json:"argoDiffArtifactId,omitempty"`
	Decision                  *api.PromotionDecision `json:"decision,omitempty"`
	KargoOutcome              promotion.KargoPhase   `json:"kargoOutcome,omitempty"`
}

func (s *toolHandler) listPromotionStages(ctx context.Context, _ *mcp.CallToolRequest, input promotionInventoryInput) (
	*mcp.CallToolResult, promotionInventoryPage[stageOutput], error,
) {
	var page promotionInventoryPage[stageOutput]
	if _, err := authorize(ctx, productidentity.PermissionRead); err != nil {
		return nil, page, err
	}
	list, err := s.stages.ListStages(ctx, projection.StageListFilter{
		Integration: input.Integration, Cluster: input.Cluster, Project: input.Project,
		Limit: input.limit(), Offset: int(input.Offset),
	})
	if errors.Is(err, promotion.ErrInvalid) {
		return nil, page, err
	}
	if err != nil {
		return nil, page, s.internalError("list Promotion Stages", err)
	}
	page = promotionInventoryPage[stageOutput]{
		Items: make([]stageOutput, 0, len(list.Items)), Limit: list.Limit, Offset: list.Offset, Total: list.Total,
	}
	for _, item := range list.Items {
		stage := item.Stage.Stage
		page.Items = append(page.Items, stageOutput{
			ID: stage.ID.String(), Name: stage.Name, Integration: item.Integration,
			Cluster: item.ClusterName, Project: item.Project,
		})
	}
	return nil, page, nil
}

func (s *toolHandler) listPromotions(ctx context.Context, _ *mcp.CallToolRequest, input listPromotionsInput) (
	*mcp.CallToolResult, promotionInventoryPage[promotionOutput], error,
) {
	var page promotionInventoryPage[promotionOutput]
	if _, err := authorize(ctx, productidentity.PermissionRead); err != nil {
		return nil, page, err
	}
	stageID, err := optionalUUID(input.StageID, "stageId")
	if err != nil {
		return nil, page, err
	}
	list, err := s.promotions.ListPromotions(ctx, promotion.PromotionListFilter{
		Integration: input.Integration, Cluster: input.Cluster, Project: input.Project, StageID: stageID,
		Status: input.Status, CancellationState: input.CancellationState,
		Limit: input.limit(), Offset: int(input.Offset),
	})
	if errors.Is(err, promotion.ErrInvalid) {
		return nil, page, err
	}
	if err != nil {
		return nil, page, s.internalError("list Promotions", err)
	}
	page = promotionInventoryPage[promotionOutput]{
		Items: make([]promotionOutput, 0, len(list.Items)), Limit: list.Limit, Offset: list.Offset, Total: list.Total,
	}
	for _, item := range list.Items {
		page.Items = append(page.Items, newPromotionOutput(item.Promotion))
	}
	return nil, page, nil
}

func (s *toolHandler) getPromotion(ctx context.Context, _ *mcp.CallToolRequest, input promotionIDInput) (
	*mcp.CallToolResult, promotionReviewOutput, error,
) {
	if _, err := authorize(ctx, productidentity.PermissionRead); err != nil {
		return nil, promotionReviewOutput{}, err
	}
	id, err := requiredUUID(input.PromotionID, "promotionId")
	if err != nil {
		return nil, promotionReviewOutput{}, err
	}
	review, err := s.promotions.GetPromotion(ctx, id)
	if errors.Is(err, promotion.ErrPromotionNotFound) {
		return nil, promotionReviewOutput{}, promotion.ErrPromotionNotFound
	}
	if err != nil {
		return nil, promotionReviewOutput{}, s.internalError("get Promotion", err)
	}
	return nil, newPromotionReviewOutput(review), nil
}

func (s *toolHandler) decidePromotion(ctx context.Context, _ *mcp.CallToolRequest, input decidePromotionInput) (
	*mcp.CallToolResult, promotionReviewOutput, error,
) {
	auth, err := authorize(ctx, productidentity.PermissionPromotionsWrite)
	if err != nil {
		return nil, promotionReviewOutput{}, err
	}
	id, err := requiredUUID(input.PromotionID, "promotionId")
	if err != nil {
		return nil, promotionReviewOutput{}, err
	}
	review, err := s.promotions.Decide(ctx, promotion.DecisionRequest{
		PromotionID: id,
		Decision:    input.Decision,
		Comment:     input.Comment,
		Principal:   auth.Principal,
	})
	switch {
	case errors.Is(err, promotion.ErrInvalid):
		return nil, promotionReviewOutput{}, err
	case errors.Is(err, promotion.ErrPromotionNotFound):
		return nil, promotionReviewOutput{}, promotion.ErrPromotionNotFound
	case errors.Is(err, promotion.ErrDecisionConflict):
		return nil, promotionReviewOutput{}, errors.New("the Promotion already has a different immutable decision")
	case errors.Is(err, promotion.ErrTransitionConflict):
		return nil, promotionReviewOutput{}, errors.New(
			"only a pending, unexpired Promotion without a cancellation request can be decided",
		)
	case err != nil:
		return nil, promotionReviewOutput{}, s.internalError("decide Promotion", err)
	}
	return nil, newPromotionReviewOutput(review), nil
}

func newPromotionOutput(record promotion.Promotion) promotionOutput {
	stage := record.StageSnapshot
	return promotionOutput{
		ID:                  record.ID.String(),
		ExternalPromotionID: record.ExternalPromotionID,
		Stage: stageOutput{
			ID:          record.StageID.String(),
			Name:        stage.Name,
			Integration: record.Integration,
			Cluster:     stage.ClusterName,
			Project:     stage.Project,
		},
		Lifecycle:         record.Lifecycle.State,
		CancellationState: record.CancellationState(),
		ReviewRequired:    record.ReviewRequired,
		ExpiresAt:         record.Lifecycle.ExpiresAt,
		CreatedAt:         record.CreatedAt,
	}
}

func newPromotionReviewOutput(review promotion.PromotionReview) promotionReviewOutput {
	record := review.Promotion
	out := promotionReviewOutput{
		promotionOutput:           newPromotionOutput(record),
		CancellationBlockedReason: record.Cancellation.BlockedReason,
		RequestedBy:               api.NewActorSnapshot(record.RequestedBySnapshot),
		PreparationRunID:          record.Preparation.RunID,
		GitDiffArtifactID:         record.Preparation.GitDiffArtifactID,
		ArgoDiffArtifactID:        record.Preparation.ArgoDiffArtifactID,
	}
	if freight := record.SelectedFreightSnapshot; freight != nil {
		out.SelectedFreightName = freight.Name
	}
	if reviewContext := record.ReviewContext; reviewContext != nil {
		out.RepositoryID = &reviewContext.RepositoryID
		out.RepositoryName = reviewContext.RepositorySnapshot.Name
		out.TargetBranch = reviewContext.TargetBranch
		if git := reviewContext.Git; git != nil {
			out.BaseRevision = git.BaseRevision
			out.CandidateRevision = git.CandidateRevision
			out.CandidateBranch = git.CandidateBranch
		}
	}
	if decision := review.Decision; decision != nil {
		out.Decision = &api.PromotionDecision{
			Decision:  api.PromotionDecisionDecision(decision.Decision),
			Comment:   decision.Comment,
			DecidedBy: api.NewActorSnapshot(decision.DecidedBySnapshot),
			DecidedAt: decision.DecidedAt,
		}
	}
	if outcome := record.KargoExecution.Outcome; outcome != nil {
		out.KargoOutcome = outcome.Phase
	}
	return out
}
