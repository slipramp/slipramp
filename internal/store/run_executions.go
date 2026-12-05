package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/run"
	"github.com/slipramp/slipramp/internal/store/storedb"
)

func finishQueuedExecution(ctx context.Context, queries *storedb.Queries, runID pgtype.UUID) error {
	updated, err := queries.FinishQueuedExecution(ctx, runID)
	if err != nil {
		return fmt.Errorf("finish queued execution: %w", err)
	}
	if updated != 1 {
		return errors.New("finished Run has no queued execution")
	}
	return nil
}

func attachRunGates(ctx context.Context, queries *storedb.Queries, runID, repositoryID pgtype.UUID, names []string) error {
	for index, gateName := range names {
		if err := queries.CreateRunGate(ctx, storedb.CreateRunGateParams{
			RunID:           runID,
			RepositoryID:    repositoryID,
			GateName:        gateName,
			AttachmentOrder: int32(index),
		}); err != nil {
			return fmt.Errorf("record Run Gate %q: %w", gateName, err)
		}
	}

	return nil
}

func handOffPlan(
	ctx context.Context,
	queries *storedb.Queries,
	current storedb.GetExecutionObservationStateForUpdateRow,
	at time.Time,
) error {
	finish := func(outcome run.Outcome, reason string) error {
		return queries.FinishRunAfterPlan(ctx, storedb.FinishRunAfterPlanParams{
			RunID: current.RunID, Outcome: outcomeString(&outcome), Reason: &reason, FinishedAt: databaseTime(at),
		})
	}
	if current.CancellationRequestedAt.Valid {
		return finish(run.OutcomeCanceled, run.ReasonCancelRequested)
	}
	var action catalog.EffectiveAction
	if err := json.Unmarshal(current.Action, &action); err != nil {
		return fmt.Errorf("decode frozen Action: %w", err)
	}
	phases := action.Phases
	if phases == nil {
		return errors.New("missing frozen plan and apply phases")
	}

	bindings := make([]storedb.BindPlanOutputParams, 0, len(phases.Apply.Inputs))
	for _, name := range slices.Sorted(maps.Keys(phases.Apply.Inputs)) {
		output, err := queries.GetSealedPlanOutput(ctx, storedb.GetSealedPlanOutputParams{
			RunID: current.RunID, Name: phases.Apply.Inputs[name].FromPlan,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return finish(run.OutcomeFailed, run.ReasonPlanArtifactMissing)
		}
		if err != nil {
			return err
		}
		bindings = append(bindings, storedb.BindPlanOutputParams{
			RunID: current.RunID, InputName: name, ArtifactID: output.ID, Sha256: *output.Sha256,
		})
	}
	apply := storedb.CreateApplyExecutionParams{RunID: current.RunID, CreatedAt: databaseTime(at)}
	if err := queries.CreateApplyExecution(ctx, apply); err != nil {
		return err
	}
	for _, binding := range bindings {
		if err := queries.BindPlanOutput(ctx, binding); err != nil {
			return err
		}
	}
	if err := attachRunGates(ctx, queries, current.RunID, current.RepositoryID, action.Gates); err != nil {
		return err
	}
	review := run.ReviewStateNotRequired
	if phases.Apply.Review == catalog.ReviewRequired {
		review = run.ReviewStatePending
	}
	return queries.QueueRunApply(ctx, storedb.QueueRunApplyParams{RunID: current.RunID, ReviewState: string(review)})
}
