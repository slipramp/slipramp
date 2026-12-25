package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/slipramp/slipramp/internal/repository"
	"github.com/slipramp/slipramp/internal/store/storedb"
)

const activeRepositoryNameConstraint = "repositories_active_name_key"

var _ repository.Store = (*Database)(nil)

func (d *Database) CreateRepository(ctx context.Context, record repository.Repository) (repository.Repository, error) {
	transaction, err := d.pool.Begin(ctx)
	if err != nil {
		return repository.Repository{}, fmt.Errorf("begin create repository transaction: %w", err)
	}
	defer func() {
		_ = transaction.Rollback(context.WithoutCancel(ctx))
	}()
	queries := d.queries.WithTx(transaction)

	row, err := queries.CreateRepository(
		ctx,
		storedb.CreateRepositoryParams{
			ID: pgtype.UUID{
				Bytes: record.ID,
				Valid: true,
			},
			Name:                   record.Name,
			CloneUrl:               record.CloneURL,
			Branch:                 record.Branch,
			CommitIndexingMode:     string(record.CommitIndexing),
			CommitUrlTemplate:      record.CommitURLTemplate,
			RefreshCredentialName:  record.RefreshCredentialName,
			CheckoutCredentialName: record.CheckoutCredentialName,
			CreatedAt: pgtype.Timestamptz{
				Time:  record.CreatedAt,
				Valid: true,
			},
		},
	)
	if err != nil {
		var postgresError *pgconn.PgError
		if errors.As(err, &postgresError) &&
			postgresError.ConstraintName == activeRepositoryNameConstraint {
			return repository.Repository{}, repository.ErrNameConflict
		}

		return repository.Repository{}, fmt.Errorf("create repository: %w", err)
	}
	if record.CommitIndexing == repository.CommitIndexingTrackedBranchHistory {
		if err := queries.InitializeRepositoryCommitHistory(ctx, databaseUUID(record.ID)); err != nil {
			return repository.Repository{}, fmt.Errorf("initialize repository commit history: %w", err)
		}
	}
	if err := transaction.Commit(ctx); err != nil {
		return repository.Repository{}, fmt.Errorf("commit create repository: %w", err)
	}

	created := repositoryFromCreateRow(row)
	if record.CommitIndexing == repository.CommitIndexingTrackedBranchHistory {
		created.CommitHistoryIndex = &repository.CommitHistoryIndex{
			Status: repository.CommitHistoryIndexPending,
		}
	}

	return created, nil
}

func (d *Database) ListRepositories(ctx context.Context) ([]repository.Repository, error) {
	rows, err := d.queries.ListRepositories(ctx)
	if err != nil {
		return nil, fmt.Errorf("list repositories: %w", err)
	}

	repositories := make([]repository.Repository, 0, len(rows))
	for _, row := range rows {
		repositories = append(repositories, repository.Repository{
			Name:                   row.Name,
			CloneURL:               row.CloneUrl,
			Branch:                 row.Branch,
			CommitIndexing:         repository.CommitIndexingMode(row.CommitIndexingMode),
			CommitURLTemplate:      row.CommitUrlTemplate,
			RefreshCredentialName:  row.RefreshCredentialName,
			CheckoutCredentialName: row.CheckoutCredentialName,
			ID:                     uuid.UUID(row.ID.Bytes),
			CreatedAt:              row.CreatedAt.Time.UTC(),
			Refresh: refreshState(
				row.RefreshStatus,
				row.ObservedCommitSha,
				row.LastRefreshAttemptedAt,
				row.LastRefreshSucceededAt,
				row.RefreshFailureStartedAt,
				row.LastRefreshError,
			),
			CommitHistoryIndex: commitHistoryIndex(
				row.CommitHistoryStatus,
				row.CommitHistoryDesiredHeadSha,
				row.CommitHistoryIndexedHeadSha,
				row.CommitHistoryCommitCount,
				row.CommitHistoryLastAttemptedAt,
				row.CommitHistoryLastSucceededAt,
				row.CommitHistoryFailureReason,
			),
			ActiveCatalogCommitSHA: row.ActiveCatalogCommitSha,
			PerCommitGit:           row.PerCommitGit,
		})
	}

	return repositories, nil
}

func (d *Database) GetRepository(ctx context.Context, repositoryID uuid.UUID) (repository.Repository, error) {
	row, err := d.queries.GetActiveRepository(ctx, pgtype.UUID{Bytes: repositoryID, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) {
		return repository.Repository{}, repository.ErrNotFound
	}
	if err != nil {
		return repository.Repository{}, fmt.Errorf("get active repository: %w", err)
	}

	return repository.Repository{
		Name:                   row.Name,
		CloneURL:               row.CloneUrl,
		Branch:                 row.Branch,
		CommitIndexing:         repository.CommitIndexingMode(row.CommitIndexingMode),
		CommitURLTemplate:      row.CommitUrlTemplate,
		RefreshCredentialName:  row.RefreshCredentialName,
		CheckoutCredentialName: row.CheckoutCredentialName,
		ID:                     uuid.UUID(row.ID.Bytes),
		CreatedAt:              row.CreatedAt.Time.UTC(),
		Refresh: refreshState(
			row.RefreshStatus,
			row.ObservedCommitSha,
			row.LastRefreshAttemptedAt,
			row.LastRefreshSucceededAt,
			row.RefreshFailureStartedAt,
			row.LastRefreshError,
		),
		CommitHistoryIndex: commitHistoryIndex(
			row.CommitHistoryStatus,
			row.CommitHistoryDesiredHeadSha,
			row.CommitHistoryIndexedHeadSha,
			row.CommitHistoryCommitCount,
			row.CommitHistoryLastAttemptedAt,
			row.CommitHistoryLastSucceededAt,
			row.CommitHistoryFailureReason,
		),
		ActiveCatalogCommitSHA: row.ActiveCatalogCommitSha,
		PerCommitGit:           row.PerCommitGit,
	}, nil
}

func (d *Database) UpdateRepository(
	ctx context.Context,
	repositoryID uuid.UUID,
	cfg repository.Config,
) (repository.Repository, error) {
	transaction, err := d.pool.Begin(ctx)
	if err != nil {
		return repository.Repository{}, fmt.Errorf("begin update repository transaction: %w", err)
	}
	defer func() {
		_ = transaction.Rollback(context.WithoutCancel(ctx))
	}()
	queries := d.queries.WithTx(transaction)

	rowsAffected, err := queries.UpdateRepository(
		ctx,
		storedb.UpdateRepositoryParams{
			CommitIndexingMode:     string(cfg.CommitIndexing),
			CommitUrlTemplate:      cfg.CommitURLTemplate,
			RefreshCredentialName:  cfg.RefreshCredentialName,
			CheckoutCredentialName: cfg.CheckoutCredentialName,
			ID:                     databaseUUID(repositoryID),
		},
	)
	if err != nil {
		return repository.Repository{}, fmt.Errorf("update repository commit indexing: %w", err)
	}
	if rowsAffected == 0 {
		return repository.Repository{}, repository.ErrNotFound
	}
	if cfg.CommitIndexing == repository.CommitIndexingTrackedBranchHistory {
		if err := queries.InitializeRepositoryCommitHistory(ctx, databaseUUID(repositoryID)); err != nil {
			return repository.Repository{}, fmt.Errorf("initialize repository commit history: %w", err)
		}
	}
	if err := transaction.Commit(ctx); err != nil {
		return repository.Repository{}, fmt.Errorf("commit update repository: %w", err)
	}

	return d.GetRepository(ctx, repositoryID)
}

func (d *Database) RemoveRepository(ctx context.Context, repositoryID uuid.UUID, removedAt time.Time) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin repository removal: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	queries := d.queries.WithTx(tx)
	rowsAffected, err := queries.RemoveRepository(
		ctx,
		storedb.RemoveRepositoryParams{
			RemovedAt: pgtype.Timestamptz{
				Time:  removedAt,
				Valid: true,
			},
			ID: pgtype.UUID{
				Bytes: repositoryID,
				Valid: true,
			},
		},
	)
	if err != nil {
		return fmt.Errorf("remove repository: %w", err)
	}

	if rowsAffected == 0 {
		return repository.ErrNotFound
	}

	if err := queries.SupersedeRetiredDependencies(ctx, storedb.SupersedeRetiredDependenciesParams{
		RepositoryID: databaseUUID(repositoryID), SupersededAt: databaseTime(removedAt),
	}); err != nil {
		return fmt.Errorf("retire removed dependency triggers: %w", err)
	}
	if err := queries.DeleteHealthObservations(ctx, databaseUUID(repositoryID)); err != nil {
		return fmt.Errorf("remove Health observations: %w", err)
	}
	if err := queries.RemoveRepositoryTargetOutputs(ctx, databaseUUID(repositoryID)); err != nil {
		return fmt.Errorf("remove published Target outputs: %w", err)
	}
	return tx.Commit(ctx)
}

func repositoryFromCreateRow(row storedb.CreateRepositoryRow) repository.Repository {
	return repository.Repository{
		Name:                   row.Name,
		CloneURL:               row.CloneUrl,
		Branch:                 row.Branch,
		CommitIndexing:         repository.CommitIndexingMode(row.CommitIndexingMode),
		CommitURLTemplate:      row.CommitUrlTemplate,
		RefreshCredentialName:  row.RefreshCredentialName,
		CheckoutCredentialName: row.CheckoutCredentialName,
		ID:                     uuid.UUID(row.ID.Bytes),
		CreatedAt:              row.CreatedAt.Time.UTC(),
		Refresh: refreshState(
			row.RefreshStatus,
			row.ObservedCommitSha,
			row.LastRefreshAttemptedAt,
			row.LastRefreshSucceededAt,
			row.RefreshFailureStartedAt,
			row.LastRefreshError,
		),
	}
}

func refreshState(
	status string,
	commitSHA *string,
	attemptedAt pgtype.Timestamptz,
	succeededAt pgtype.Timestamptz,
	failureStartedAt pgtype.Timestamptz,
	failureReason *string,
) repository.RefreshState {
	return repository.RefreshState{
		Status:           repository.RefreshStatus(status),
		CommitSHA:        commitSHA,
		AttemptedAt:      applicationTime(attemptedAt),
		SucceededAt:      applicationTime(succeededAt),
		FailureStartedAt: applicationTime(failureStartedAt),
		FailureReason:    failureReason,
	}
}

func commitHistoryIndex(
	status *string,
	desiredHeadSHA *string,
	indexedHeadSHA *string,
	commitCount *int32,
	lastAttemptedAt pgtype.Timestamptz,
	lastSucceededAt pgtype.Timestamptz,
	failureReason *string,
) *repository.CommitHistoryIndex {
	if status == nil {
		return nil
	}

	count := 0
	if commitCount != nil {
		count = int(*commitCount)
	}

	return &repository.CommitHistoryIndex{
		Status:          repository.CommitHistoryIndexStatus(*status),
		DesiredHeadSHA:  desiredHeadSHA,
		IndexedHeadSHA:  indexedHeadSHA,
		CommitCount:     count,
		LastAttemptedAt: applicationTime(lastAttemptedAt),
		LastSucceededAt: applicationTime(lastSucceededAt),
		FailureReason:   failureReason,
	}
}
