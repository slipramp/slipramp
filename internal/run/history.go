package run

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/repository"
)

type CommitGroup struct {
	Key         repository.CommitKey
	RunCount    int64
	LatestRunAt time.Time
}

type CommitGroupList struct {
	Items []CommitGroup
	Total int64
}

type HistoryStore interface {
	ListTargetRunCommits(context.Context, uuid.UUID, int32, int32) (CommitGroupList, error)
	GetRun(context.Context, uuid.UUID) (Run, error)
	ListRuns(context.Context, RunListFilter) (RunList, error)
}

func (s *Service) ListTargetRunCommits(
	ctx context.Context, targetID uuid.UUID, limit, offset int32,
) (CommitGroupList, error) {
	return s.history.ListTargetRunCommits(ctx, targetID, limit, offset)
}

func (s *Service) GetRun(ctx context.Context, runID uuid.UUID) (Run, error) {
	if runID == uuid.Nil {
		return Run{}, fmt.Errorf("%w: Run ID is required", ErrInvalidRequest)
	}

	record, err := s.history.GetRun(ctx, runID)
	if err != nil {
		return Run{}, err
	}

	return record, nil
}

func (s *Service) ListRuns(ctx context.Context, filter RunListFilter) (RunList, error) {
	if filter.RepositoryID != nil && *filter.RepositoryID == uuid.Nil {
		return RunList{}, fmt.Errorf("%w: repository ID must not be empty", ErrInvalidRequest)
	}
	if filter.TargetID != nil && *filter.TargetID == uuid.Nil {
		return RunList{}, fmt.Errorf("%w: Target ID must not be empty", ErrInvalidRequest)
	}
	if filter.ActionName != strings.TrimSpace(filter.ActionName) {
		return RunList{}, fmt.Errorf("%w: action name must not have surrounding whitespace", ErrInvalidRequest)
	}
	if filter.SourceType != "" && !validRunListSourceType(filter.SourceType) {
		return RunList{}, fmt.Errorf("%w: source is invalid", ErrInvalidRequest)
	}
	if filter.TriggerName != strings.TrimSpace(filter.TriggerName) {
		return RunList{}, fmt.Errorf("%w: trigger name must not have surrounding whitespace", ErrInvalidRequest)
	}
	if filter.TriggerName != "" &&
		filter.SourceType != SourceTypeGit && filter.SourceType != SourceTypeDependency &&
		filter.SourceType != SourceTypeSchedule && filter.SourceType != SourceTypePullRequest {
		return RunList{}, fmt.Errorf("%w: trigger name requires a git, dependency, schedule, or pull-request source", ErrInvalidRequest)
	}
	if filter.InputArtifactID != nil && *filter.InputArtifactID == uuid.Nil {
		return RunList{}, fmt.Errorf("%w: input artifact ID must not be empty", ErrInvalidRequest)
	}
	if filter.CommitSHA != "" && !repository.ValidCommitSHA(filter.CommitSHA) {
		return RunList{}, fmt.Errorf("%w: commit SHA must be a lowercase full Git object ID", ErrInvalidRequest)
	}
	if filter.CommitSHA != "" && filter.RepositoryID == nil {
		return RunList{}, fmt.Errorf("%w: commit filter requires a repository ID", ErrInvalidRequest)
	}
	if filter.ClusterName != strings.TrimSpace(filter.ClusterName) {
		return RunList{}, fmt.Errorf("%w: cluster name must not have surrounding whitespace", ErrInvalidRequest)
	}
	if filter.PlacementName != strings.TrimSpace(filter.PlacementName) {
		return RunList{}, fmt.Errorf("%w: Placement name must not have surrounding whitespace", ErrInvalidRequest)
	}
	if filter.Phase != "" && !validPhase(filter.Phase) {
		return RunList{}, fmt.Errorf("%w: phase is invalid", ErrInvalidRequest)
	}
	switch filter.Activity {
	case "", "queued", "starting", "running", "canceling":
	default:
		return RunList{}, fmt.Errorf("%w: activity is invalid", ErrInvalidRequest)
	}
	if filter.ReviewState != "" && !validReviewState(filter.ReviewState) {
		return RunList{}, fmt.Errorf("%w: review state is invalid", ErrInvalidRequest)
	}
	if filter.Limit == 0 {
		filter.Limit = DefaultRunListLimit
	}
	if filter.Limit < 1 || filter.Limit > MaximumRunListLimit {
		return RunList{}, fmt.Errorf("%w: limit must be between 1 and %d", ErrInvalidRequest, MaximumRunListLimit)
	}
	if filter.Offset < 0 || filter.Offset > MaximumRunListOffset {
		return RunList{}, fmt.Errorf("%w: offset must be between 0 and %d", ErrInvalidRequest, MaximumRunListOffset)
	}

	records, err := s.history.ListRuns(ctx, filter)
	if err != nil {
		return RunList{}, fmt.Errorf("list Runs: %w", err)
	}

	return records, nil
}

func validReviewState(state ReviewState) bool {
	switch state {
	case ReviewStateNotRequired, ReviewStatePending, ReviewStateApproved, ReviewStateRejected:
		return true
	default:
		return false
	}
}

func validPhase(phase Phase) bool {
	switch phase {
	case PhaseQueued, PhaseAssigned, PhasePreparing, PhaseRunning, PhaseFinished:
		return true
	default:
		return false
	}
}

func validRunListSourceType(sourceType SourceType) bool {
	switch sourceType {
	case SourceTypeManual, SourceTypeAPI, SourceTypeMCP,
		SourceTypeGit, SourceTypeDependency, SourceTypeSchedule, SourceTypePullRequest, SourceTypePromotion:
		return true
	default:
		return false
	}
}
