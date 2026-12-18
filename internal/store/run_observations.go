package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/slipramp/slipramp/internal/run"
	"github.com/slipramp/slipramp/internal/store/storedb"
)

func (d *Database) ApplyRunObservation(ctx context.Context, observation run.Observation) error {
	transaction, err := d.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin Run observation transaction: %w", err)
	}
	defer func() {
		_ = transaction.Rollback(context.WithoutCancel(ctx))
	}()

	queries := d.queries.WithTx(transaction)
	current, err := queries.GetExecutionObservationStateForUpdate(
		ctx,
		storedb.GetExecutionObservationStateForUpdateParams{
			ExecutionID: databaseUUID(observation.ExecutionID),
			ClusterName: observation.ClusterName,
		},
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return run.ErrRunNotFound
	}
	if err != nil {
		return fmt.Errorf("get current Run phase: %w", err)
	}

	state := run.ObservationTransitionState{
		Phase:                   run.Phase(current.Phase),
		Outcome:                 runOutcome(current.Outcome),
		OutcomeReason:           current.OutcomeReason,
		CreatedAt:               current.CreatedAt.Time.UTC(),
		FinishedAt:              applicationTime(current.FinishedAt),
		CancellationRequestedAt: applicationTime(current.CancellationRequestedAt),
		CanceledByPresent:       current.CanceledByPrincipalID.Valid,
		JobUID:                  current.JobUid,
		Images: run.ExecutionImages{
			Action:   current.ActionImageID,
			Checkout: current.CheckoutImageID,
			Harness:  current.HarnessImageID,
		},
	}
	// An apply cancellation belongs to the later Job. A redelivered plan
	// completion is validated against the already finished plan.
	if current.Kind != current.CurrentExecutionKind {
		state.CancellationRequestedAt = nil
		state.CanceledByPresent = false
	}
	if err := run.ValidateObservationTransition(state, observation); err != nil {
		return err
	}

	var diagnostic []byte
	if observation.PreparationDiagnostic != nil {
		diagnostic, err = json.Marshal(observation.PreparationDiagnostic)
		if err != nil {
			return fmt.Errorf("encode preparation diagnostic: %w", err)
		}
	}

	if err := queries.UpdateExecutionObservation(
		ctx,
		storedb.UpdateExecutionObservationParams{
			Phase:                 string(observation.Phase),
			Outcome:               outcomeString(observation.Outcome),
			JobUid:                observation.JobUID,
			ActionImageID:         observation.Images.Action,
			CheckoutImageID:       observation.Images.Checkout,
			HarnessImageID:        observation.Images.Harness,
			PreparationDiagnostic: diagnostic,
			ObservedAt:            databaseTime(observation.ObservedAt),
			Reason:                observation.Reason,
			Message:               observation.Message,
			ExitCode:              observation.ExitCode,
			ExecutionID:           current.ExecutionID,
		},
	); err != nil {
		return fmt.Errorf("update Run observation: %w", err)
	}

	phaseChanged := state.Phase != observation.Phase
	isPlan := run.ExecutionKind(current.Kind) == run.ExecutionPlan
	succeeded := observation.Outcome != nil && *observation.Outcome == run.OutcomeSucceeded
	completedSuccessfully := !isPlan && succeeded && phaseChanged
	if isPlan && succeeded {
		if phaseChanged {
			completedSuccessfully, err = handOffPlan(ctx, queries, current, observation.ObservedAt)
			if err != nil {
				return fmt.Errorf("hand off plan: %w", err)
			}
		}
	} else if err := queries.UpdateRunFromExecution(ctx, current.ExecutionID); err != nil {
		return fmt.Errorf("update Run result from execution: %w", err)
	}

	if completedSuccessfully {
		_, err := queries.LockActiveRepository(ctx, current.RepositoryID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("lock publishing Repository: %w", err)
		}
		if err == nil {
			err = queries.EnqueueDependencyDeliveries(ctx, storedb.EnqueueDependencyDeliveriesParams{
				RunID: current.RunID, AttemptedAt: databaseTime(observation.ObservedAt),
			})
			if err != nil {
				return fmt.Errorf("enqueue dependency deliveries: %w", err)
			}
		}
		if err := queries.PublishRunOutputs(ctx, current.RunID); err != nil {
			return fmt.Errorf("publish successful Run outputs: %w", err)
		}
	}
	if completedSuccessfully && current.ActionName == "sync" {
		updated, err := queries.RecordTargetSyncSuccess(
			ctx,
			storedb.RecordTargetSyncSuccessParams{
				RunID:    current.RunID,
				TargetID: current.TargetID,
				PlanOnly: isPlan,
			},
		)
		if err != nil {
			return fmt.Errorf("record Target sync success: %w", err)
		}
		if updated != 1 {
			return errors.New("record Target sync success: Target does not exist")
		}
	}

	if err := transaction.Commit(ctx); err != nil {
		return fmt.Errorf("commit Run observation transaction: %w", err)
	}

	return nil
}

func outcomeString(value *run.Outcome) *string {
	if value == nil {
		return nil
	}

	converted := string(*value)

	return &converted
}
