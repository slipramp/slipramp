package store

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/google/uuid"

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
		record.Snapshot.Inputs[row.InputName] = input
		delete(refs, row.InputName)
	}
	if len(refs) > 0 {
		name := slices.Sorted(maps.Keys(refs))[0]
		ref := refs[name]
		return fmt.Errorf("%w: input %q requires a successful publication of %s/%s/%s",
			run.ErrInvalidInputs, name, ref.Target, ref.Action, ref.Name)
	}
	return nil
}
