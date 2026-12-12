package cli

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/api"
)

func renderCreatedRunText(output io.Writer, runRecord api.Run) error {
	_, err := fmt.Fprintf(
		output,
		"Run: %s\nPhase: %s\nTarget: %s (%s)\nAction: %s\nCommit: %s\nCluster: %s\nWeb: /runs/%s\n",
		runRecord.ID,
		runRecord.Phase,
		runRecord.Target,
		runRecord.TargetID,
		runRecord.Action,
		runRecord.Commit.Sha,
		runRecord.Cluster,
		runRecord.ID,
	)

	return err
}

func renderRunText(output io.Writer, runRecord api.Run) error {
	lines := []string{
		fmt.Sprintf("Run: %s", runRecord.ID),
		fmt.Sprintf("Phase: %s", runRecord.Phase),
		fmt.Sprintf("Outcome: %s", optionalRunOutcome(runRecord.Outcome)),
		fmt.Sprintf("Observation: %s", optionalObservation(runRecord.ObservationState)),
		fmt.Sprintf("Scheduling: %s", optionalSchedulingState(runRecord.SchedulingState)),
		fmt.Sprintf("Blocking Run: %s", optionalUUID(runRecord.BlockingRunID)),
		fmt.Sprintf("Queue age: %s", optionalSeconds(runRecord.QueueAgeSeconds)),
		fmt.Sprintf("Eligible position: %s", optionalInt32(runRecord.EligiblePosition)),
		fmt.Sprintf("Scheduling snapshot: %s", renderTime(runRecord.SchedulingSnapshotAt)),
		fmt.Sprintf("Target: %s (%s)", runRecord.Target, runRecord.TargetID),
		fmt.Sprintf("Action: %s", runRecord.Action),
		fmt.Sprintf("Source: %s", renderRunSource(runRecord.Source)),
		fmt.Sprintf("Review: %s", renderRunReview(runRecord.Review)),
		fmt.Sprintf("Review comment: %s", optionalString(runRecord.Review.Comment)),
		fmt.Sprintf("Commit: %s", runRecord.Commit.Sha),
		fmt.Sprintf("Placement: %s", runRecord.Placement),
		fmt.Sprintf("Cluster: %s", runRecord.Cluster),
		fmt.Sprintf("Created: %s", renderTime(&runRecord.CreatedAt)),
		fmt.Sprintf("Assigned: %s", renderTime(runRecord.AssignedAt)),
		fmt.Sprintf("Preparing: %s", renderTime(runRecord.PreparingAt)),
		fmt.Sprintf("Started: %s", renderTime(runRecord.StartedAt)),
		fmt.Sprintf("Finished: %s", renderTime(runRecord.FinishedAt)),
		fmt.Sprintf("Last observed: %s", renderTime(runRecord.LastObservedAt)),
		fmt.Sprintf("Cancellation: %s", renderCancellation(runRecord)),
		fmt.Sprintf("Exit code: %s", optionalInt32(runRecord.ExitCode)),
		fmt.Sprintf("Outcome reason: %s", optionalString(runRecord.OutcomeReason)),
		fmt.Sprintf("Outcome message: %s", optionalString(runRecord.OutcomeMessage)),
		fmt.Sprintf("Web: /runs/%s", runRecord.ID),
	}
	_, err := fmt.Fprintln(output, strings.Join(lines, "\n"))

	return err
}

func renderRunReview(review api.RunReview) string {
	result := string(review.State)
	if review.DecidedBy != nil {
		result += " by " + review.DecidedBy.DisplayName
	}
	if review.DecidedAt != nil {
		result += " at " + renderTime(review.DecidedAt)
	}

	return result
}

func renderRunSource(source api.RunSource) string {
	result := string(source.Type)
	if d := source.Dependency; d != nil {
		result += fmt.Sprintf(" (trigger %s, producer %s)", d.TriggerName, d.ProducerRunID)
	}
	if source.Git != nil {
		result += fmt.Sprintf(" (trigger %s, delivery %s)", source.Git.TriggerName, source.Git.DeliveryID)
	}
	if pr := source.PullRequest; pr != nil {
		label := fmt.Sprintf("PR #%d", pr.Number)
		if pr.URL != nil {
			label += " " + *pr.URL
		}
		result += fmt.Sprintf(" (%s, base %s)", label, pr.BaseSha)
	}
	if source.Schedule != nil {
		result += fmt.Sprintf(
			" (trigger %s, scheduled %s)",
			source.Schedule.TriggerName,
			source.Schedule.ScheduledAt.Format(time.RFC3339),
		)
	}
	if source.Promotion != nil {
		result += fmt.Sprintf(" (Promotion %s)", source.Promotion.PromotionID)
	}

	return result
}

func renderCancellation(runRecord api.Run) string {
	result := string(runRecord.Cancellation.State)
	if runRecord.Cancellation.RequestedAt == nil {
		return result
	}
	result += " · requested at " + renderTime(runRecord.Cancellation.RequestedAt)
	if runRecord.Cancellation.RequestedBy != nil {
		result += " by " + runRecord.Cancellation.RequestedBy.DisplayName
	}

	return result
}

func renderTime(value *time.Time) string {
	if value == nil {
		return "-"
	}

	return value.UTC().Format(time.RFC3339)
}

func optionalRunOutcome(value *api.RunOutcome) string {
	if value == nil {
		return "-"
	}

	return string(*value)
}

func optionalObservation(value *api.RunObservationState) string {
	if value == nil {
		return "-"
	}

	return string(*value)
}

func optionalSchedulingState(value *api.RunSchedulingState) string {
	if value == nil {
		return "-"
	}

	return string(*value)
}

func optionalUUID(value *uuid.UUID) string {
	if value == nil {
		return "-"
	}

	return value.String()
}

func optionalSeconds(value *int64) string {
	if value == nil {
		return "-"
	}

	return fmt.Sprintf("%ds", *value)
}

func optionalInt32(value *int32) string {
	if value == nil {
		return "-"
	}

	return fmt.Sprintf("%d", *value)
}
