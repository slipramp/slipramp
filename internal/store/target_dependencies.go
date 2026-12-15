package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/run"
	"github.com/slipramp/slipramp/internal/store/storedb"
)

func checkRunDependencies(ctx context.Context, q *storedb.Queries, record run.Run) error {
	// Recheck after acquiring the same Repository lock as publication and
	// refresh. A producer may have been admitted since the dispatcher polled.
	var delivery uuid.UUID
	if dep := record.Source.Dependency; dep != nil {
		_, err := q.LockActiveRepository(ctx, databaseUUID(record.RepositoryID))
		if errors.Is(err, pgx.ErrNoRows) {
			return run.ErrGitRunSuperseded
		}
		if err != nil {
			return err
		}
		current, err := q.GetGitTriggerDelivery(ctx, databaseUUID(dep.DeliveryID))
		if err != nil {
			return err
		}
		if current.SupersededAt.Valid {
			return run.ErrGitRunSuperseded
		}
		delivery = dep.DeliveryID
	} else if g := record.Source.Git; g != nil {
		delivery = g.DeliveryID
	}
	if delivery != uuid.Nil {
		blocked, err := q.IsDeliveryBlocked(ctx, databaseUUID(delivery))
		if err != nil {
			return err
		}
		if blocked {
			return run.ErrDependencyWaiting
		}
	}
	for _, dep := range record.Snapshot.Action.DependsOn {
		ready, err := q.CheckOrderingDependency(ctx, storedb.CheckOrderingDependencyParams{
			RepositoryID: databaseUUID(record.RepositoryID), TargetName: dep.Target, ActionName: dep.Action,
		})
		if err != nil {
			return err
		}
		if !ready {
			return fmt.Errorf("%w: requires successful %s/%s", run.ErrInvalidInputs, dep.Target, dep.Action)
		}
	}
	return nil
}

func (d *Database) GetTargetDependencies(ctx context.Context, id uuid.UUID) ([]catalog.DependencyStatus, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("begin Target dependency read: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	queries := d.queries.WithTx(tx)
	if err := queries.DisableDependencyQueryJIT(ctx); err != nil {
		return nil, fmt.Errorf("disable JIT for Target dependency read: %w", err)
	}
	rows, err := queries.GetTargetDependencies(ctx, databaseUUID(id))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit Target dependency read: %w", err)
	}

	items := make([]catalog.DependencyStatus, 0, len(rows))
	for _, r := range rows {
		items = append(items, catalog.DependencyStatus{
			ConsumerID: uuid.UUID(r.ConsumerID.Bytes), Consumer: r.Consumer, Action: r.ActionName,
			ProducerID: uuid.UUID(r.ProducerID.Bytes), Producer: r.Producer, ProducerAction: r.ProducerAction,
			Key: r.OutputKey, File: r.FileName, Input: r.InputName, Status: r.Status,
			ProducerRunID: applicationUUID(r.ProducerRunID), ConsumerRunID: applicationUUID(r.ConsumerRunID),
		})
	}
	return items, nil
}
