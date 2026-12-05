package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/slipramp/slipramp/internal/run"
	"github.com/slipramp/slipramp/internal/store/storedb"
)

func (d *Database) DecideRunReview(ctx context.Context, transition run.ReviewTransition) (run.Run, error) {
	decidedByPrincipalID, decidedBySnapshot, err := actorDatabaseFields(&transition.DecidedBy)
	if err != nil {
		return run.Run{}, fmt.Errorf("encode Run review actor: %w", err)
	}

	transaction, err := d.pool.Begin(ctx)
	if err != nil {
		return run.Run{}, fmt.Errorf("begin Run review decision: %w", err)
	}
	defer func() {
		_ = transaction.Rollback(context.WithoutCancel(ctx))
	}()

	queries := d.queries.WithTx(transaction)
	current, err := queries.GetRunForUpdate(ctx, databaseUUID(transition.RunID))
	if errors.Is(err, pgx.ErrNoRows) {
		return run.Run{}, run.ErrRunNotFound
	}
	if err != nil {
		return run.Run{}, fmt.Errorf("get Run for review: %w", err)
	}

	currentRecord, err := runFromRow(current)
	if err != nil {
		return run.Run{}, err
	}
	state := run.ReviewTransitionState{Phase: currentRecord.Phase, Review: currentRecord.Review}
	if err := run.ValidateReviewTransition(state, transition); err != nil {
		return run.Run{}, err
	}

	if currentRecord.Review.State == run.ReviewStateApproved ||
		currentRecord.Review.State == run.ReviewStateRejected {
		return currentRecord, nil
	}

	updated, err := queries.DecideRunReview(ctx, storedb.DecideRunReviewParams{
		ReviewState:                string(transition.Decision),
		ReviewDecidedByPrincipalID: decidedByPrincipalID,
		ReviewDecidedBySnapshot:    decidedBySnapshot,
		ReviewDecidedAt:            databaseTime(transition.DecidedAt),
		ReviewComment:              transition.Comment,
		ID:                         databaseUUID(transition.RunID),
	})
	if err != nil {
		return run.Run{}, fmt.Errorf("decide Run review: %w", err)
	}

	if updated != 1 {
		return run.Run{}, run.ErrRunNotFound
	}
	if transition.Decision == run.ReviewDecisionRejected {
		if err := finishQueuedExecution(ctx, queries, current.ID); err != nil {
			return run.Run{}, err
		}
	}
	record, err := getRun(ctx, queries, current.ID)
	if err != nil {
		return run.Run{}, err
	}
	if err := transaction.Commit(ctx); err != nil {
		return run.Run{}, fmt.Errorf("commit Run review decision: %w", err)
	}
	return record, nil
}
