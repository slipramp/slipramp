package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/slipramp/slipramp/internal/artifact"
	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/run"
	"github.com/slipramp/slipramp/internal/store/storedb"
)

func bindPublishedOutputs(ctx context.Context, queries *storedb.Queries, record *run.Run) error {
	if record.RerunMode != nil && *record.RerunMode == run.RerunModeExact {
		return nil
	}
	refs := map[string]catalog.TargetOutputReference{}
	for name, input := range record.Snapshot.Action.Inputs {
		if !input.RequiresSelection() {
			refs[name] = input.Producer(record.Snapshot.Target.Metadata.Name, name)
		}
	}
	if len(refs) == 0 {
		return nil
	}
	bindings, err := json.Marshal(refs)
	if err != nil {
		return fmt.Errorf("encode Target output references: %w", err)
	}
	// Keep each publication stable until its immutable Run binding protects the bytes.
	rows, err := queries.LockPublishedTargetOutputs(ctx, storedb.LockPublishedTargetOutputsParams{
		RepositoryID: databaseUUID(record.RepositoryID),
		Bindings:     bindings,
	})
	if err != nil {
		return fmt.Errorf("lock published Target outputs: %w", err)
	}

	if record.Snapshot.Inputs == nil {
		record.Snapshot.Inputs = map[string]run.ArtifactInput{}
	}
	for _, row := range rows {
		input, err := artifactInputCandidate(ctx, queries, uuid.UUID(row.ArtifactID.Bytes))
		if err != nil {
			return err
		}
		input.Sensitive = row.Sensitive
		record.Snapshot.Inputs[row.InputName] = input
		delete(refs, row.InputName)
	}
	if len(refs) > 0 {
		name := slices.Sorted(maps.Keys(refs))[0]
		ref := refs[name]
		if ref.Key != "" {
			return fmt.Errorf("%w: input %q requires published key %q from Target %q",
				run.ErrInvalidInputs, name, ref.Key, ref.Target)
		}
		return fmt.Errorf("%w: input %q requires a successful publication of %s/%s/%s",
			run.ErrInvalidInputs, name, ref.Target, ref.Action, ref.Name)
	}
	return nil
}

func (d *Database) GetTargetOutputSet(ctx context.Context, targetID uuid.UUID) (*artifact.OutputPublication, error) {
	row, err := d.queries.GetTargetOutputSet(ctx, databaseUUID(targetID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, catalog.ErrTargetNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get current Target outputs: %w", err)
	}
	if !row.ArtifactID.Valid {
		return nil, nil
	}
	return &artifact.OutputPublication{
		RepositoryID: uuid.UUID(row.RepositoryID.Bytes),
		ArtifactID:   uuid.UUID(row.ArtifactID.Bytes),
		RunID:        uuid.UUID(row.RunID.Bytes),
		Action:       *row.ActionName,
		CommitSHA:    *row.CommitSha,
		FinishedAt:   row.FinishedAt.Time.UTC(),
	}, nil
}
