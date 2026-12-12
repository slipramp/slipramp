package run

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/productidentity"
	"github.com/slipramp/slipramp/internal/repository"
)

func validateSource(source Source) error {
	if source.Type != SourceTypeDependency && source.Dependency != nil {
		return errors.New("unexpected dependency source details")
	}
	if source.Type != SourceTypePullRequest && source.PullRequest != nil {
		return errors.New("unexpected pull request source details")
	}
	switch source.Type {
	case SourceTypePullRequest:
		pr := source.PullRequest
		if pr == nil || source.Git != nil || source.Schedule != nil || source.Promotion != nil ||
			pr.Number < 1 || pr.TriggerName == "" || pr.DeliveryID == uuid.Nil ||
			!repository.ValidCommitSHA(pr.HeadSHA) || !repository.ValidCommitSHA(pr.BaseSHA) {
			return errors.New("invalid pull request source")
		}
	case SourceTypeManual, SourceTypeAPI, SourceTypeMCP:
		if source.Git != nil || source.Schedule != nil || source.Promotion != nil {
			return errors.New("manual, API, and MCP sources must not contain automated-source details")
		}
	case SourceTypeDependency:
		d := source.Dependency
		if d == nil || d.TriggerName == "" || d.DeliveryID == uuid.Nil || d.ProducerRunID == uuid.Nil ||
			source.Git != nil || source.Promotion != nil || source.Schedule != nil {
			return errors.New("dependency source requires a trigger, delivery and producer Run")
		}
	case SourceTypeGit:
		if source.Git == nil || source.Schedule != nil || source.Promotion != nil || source.Git.DeliveryID == uuid.Nil ||
			strings.TrimSpace(source.Git.TriggerName) == "" {
			return errors.New("git source requires a trigger name and delivery ID")
		}
	case SourceTypeSchedule:
		if source.Schedule == nil || source.Git != nil || source.Promotion != nil ||
			strings.TrimSpace(source.Schedule.TriggerName) == "" || !validScheduleTime(source.Schedule.ScheduledAt) {
			return errors.New("schedule source requires a trigger name and minute-aligned UTC scheduled timestamp")
		}
	case SourceTypePromotion:
		if source.Promotion == nil || source.Git != nil || source.Schedule != nil ||
			source.Promotion.PromotionID == uuid.Nil {
			return errors.New("promotion source requires a Promotion ID")
		}
	default:
		return errors.New("unknown source type")
	}

	return nil
}

func validateSourceRequest(request CreateRequest) error {
	if request.PerCommit && request.Source.Type != SourceTypeGit {
		return errors.New("per-commit delivery requires a Git source")
	}
	switch request.Source.Type {
	case SourceTypePullRequest:
		if request.Actor != nil || request.CatalogRevisionID == nil || request.IdempotencyKey == nil ||
			*request.IdempotencyKey != request.Source.PullRequest.DeliveryID.String() ||
			request.ReviewRequired || len(request.Inputs) != 0 {
			return errors.New("pull request previews require a pinned catalog and delivery identity")
		}
	case SourceTypeManual, SourceTypeAPI, SourceTypeMCP:
		if request.ReviewRequired {
			return errors.New("manual, API, and MCP Runs cannot require Git-trigger review")
		}
		if request.CatalogRevisionID != nil {
			return errors.New("manual, API, and MCP Runs cannot pin a catalog revision")
		}

		return nil
	case SourceTypeDependency:
		if request.Actor != nil || request.CatalogRevisionID == nil || request.IdempotencyKey == nil ||
			*request.IdempotencyKey != request.Source.Dependency.DeliveryID.String() || len(request.Inputs) != 0 {
			return errors.New("dependency Runs require a pinned catalog and delivery identity")
		}
	case SourceTypeGit:
		if request.Actor != nil {
			return errors.New("git-triggered Runs must not have an actor")
		}
		if request.CatalogRevisionID == nil {
			return errors.New("git-triggered Runs must pin a catalog revision")
		}

		deliveryKey := request.Source.Git.DeliveryID.String()
		if request.IdempotencyKey == nil || *request.IdempotencyKey != deliveryKey {
			return errors.New("git-triggered Runs must use the delivery ID as their idempotency key")
		}
	case SourceTypeSchedule:
		if request.Actor != nil {
			return errors.New("scheduled Runs must not have an actor")
		}
		if request.ReviewRequired {
			return errors.New("scheduled Runs cannot require Git-trigger review")
		}
		if request.CatalogRevisionID != nil {
			return errors.New("scheduled Runs must resolve the active catalog at creation time")
		}
		if len(request.Inputs) > 0 {
			return errors.New("scheduled Runs cannot select artifact inputs")
		}

		occurrenceKey := ScheduleOccurrenceIdempotencyKey(
			request.TargetID,
			request.ActionName,
			request.Source.Schedule.TriggerName,
			request.Source.Schedule.ScheduledAt,
		)
		if request.IdempotencyKey == nil || *request.IdempotencyKey != occurrenceKey {
			return errors.New("scheduled Runs must use their occurrence identity as the idempotency key")
		}
	case SourceTypePromotion:
		if request.ReviewRequired {
			return errors.New("promotion Runs cannot require Git-trigger review")
		}
		if request.Actor == nil {
			return errors.New("promotion preparation Runs require the requesting actor")
		}
		if request.CatalogRevisionID == nil {
			return errors.New("promotion preparation Runs must pin a catalog revision")
		}

		promotionKey := request.Source.Promotion.PromotionID.String()
		if request.IdempotencyKey == nil || *request.IdempotencyKey != promotionKey {
			return errors.New("promotion preparation Runs must use the Promotion ID as their idempotency key")
		}
	}

	return nil
}

func validScheduleTime(value time.Time) bool {
	if value.IsZero() || value.Second() != 0 || value.Nanosecond() != 0 {
		return false
	}
	_, offset := value.Zone()

	return offset == 0
}

func actorSnapshot(principal *productidentity.Principal) (*productidentity.ActorSnapshot, error) {
	if principal == nil {
		return nil, nil
	}

	snapshot, err := principal.ActorSnapshot()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidRequest, err)
	}

	return &snapshot, nil
}

func actorPrincipalID(principal *productidentity.Principal) *uuid.UUID {
	if principal == nil {
		return nil
	}

	principalID := principal.ID

	return &principalID
}
