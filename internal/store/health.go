package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/slipramp/slipramp/internal/health"
	"github.com/slipramp/slipramp/internal/promotion"
	"github.com/slipramp/slipramp/internal/store/storedb"
)

type HealthStore struct {
	db           *Database
	integrations []byte
	maximumAge   map[string]time.Duration
}

// HealthStore uses the current integration settings for both demand and reads.
// The Repository name stored on a Stage can outlive its allowlist or URL mapping.
func (d *Database) HealthStore(integrations promotion.IntegrationSet) (*HealthStore, error) {
	type mapping struct {
		Cluster      string   `json:"cluster"`
		Repositories []string `json:"repositories"`
	}
	allowed := make(map[string]mapping, len(integrations))
	maximumAge := make(map[string]time.Duration, len(integrations))
	for name, integration := range integrations {
		maximumAge[name] = integration.MaximumStageObservationAge
		allowed[name] = mapping{Cluster: integration.ClusterName, Repositories: integration.Repositories}
	}
	encoded, err := json.Marshal(allowed)
	if err != nil {
		return nil, fmt.Errorf("encode Stage Repository mappings: %w", err)
	}

	return &HealthStore{db: d, integrations: encoded, maximumAge: maximumAge}, nil
}

func (s *HealthStore) ListHealthAttachments(ctx context.Context) ([]health.Attachment, error) {
	return s.attachments(ctx, s.db.queries, health.Subject{})
}

func (s *HealthStore) attachments(
	ctx context.Context, queries *storedb.Queries, subject health.Subject,
) ([]health.Attachment, error) {
	rows, err := queries.ListHealthAttachments(ctx, storedb.ListHealthAttachmentsParams{
		SubjectType:  subject.Type,
		SubjectID:    databaseUUID(subject.ID),
		Integrations: s.integrations,
	})
	if err != nil {
		return nil, fmt.Errorf("list Health attachments: %w", err)
	}
	attachments := make([]health.Attachment, 0, len(rows))
	for _, row := range rows {
		item := health.Attachment{
			SubjectType:       row.SubjectType,
			RepositoryName:    row.RepositoryName,
			SubjectID:         uuid.UUID(row.SubjectID.Bytes),
			Attached:          row.Attached,
			RepositoryID:      uuid.UUID(row.RepositoryID.Bytes),
			CatalogRevisionID: uuid.UUID(row.RevisionID.Bytes),
			Name:              row.HealthName,
		}
		if age := s.maximumAge[row.Integration]; age > 0 && row.ObservedAt.Valid {
			item.StaleAfter = row.ObservedAt.Time.Add(age)
		}
		if row.DefinitionDigest != nil {
			if err := json.Unmarshal(row.Definition, &item.Definition); err != nil {
				return nil, fmt.Errorf("decode attached Health definition: %w", err)
			}
			item.DefinitionDigest = *row.DefinitionDigest
		}
		attachments = append(attachments, item)
	}
	return attachments, nil
}

// GetHealthState pins attachment resolution and current values to one catalog
// even if a repository refresh or Stage replacement commits during the read.
func (s *HealthStore) GetHealthState(ctx context.Context, subject health.Subject) (health.State, error) {
	if subject.Type == "" {
		return health.State{}, health.ErrSubjectNotFound
	}
	tx, err := s.db.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return health.State{}, fmt.Errorf("begin Health read: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	queries := s.db.queries.WithTx(tx)
	attachments, err := s.attachments(ctx, queries, subject)
	if err != nil {
		return health.State{}, err
	}
	if len(attachments) != 1 {
		return health.State{}, health.ErrSubjectNotFound
	}

	a := attachments[0]
	state := health.State{Attachment: a}
	if a.Definition != nil {
		rows, err := queries.ListHealthObservations(ctx, storedb.ListHealthObservationsParams{
			RepositoryID:      databaseUUID(a.RepositoryID),
			CatalogRevisionID: databaseUUID(a.CatalogRevisionID),
			HealthName:        a.Name,
			DefinitionDigest:  a.DefinitionDigest,
		})
		if err != nil {
			return health.State{}, fmt.Errorf("read Health observations: %w", err)
		}
		state.Observations = make(map[string]health.Observation, len(rows))
		for _, row := range rows {
			observation := health.Observation{
				Value:       row.Value,
				Diagnostic:  textValue(row.Diagnostic),
				EvaluatedAt: row.EvaluatedAt.Time.UTC(),
				ValidUntil:  row.ValidUntil.Time.UTC(),
			}
			state.Observations[row.MetricName] = observation
		}
	}
	return state, tx.Commit(ctx)
}

func (s *HealthStore) UpsertHealthObservation(
	ctx context.Context, key health.DefinitionKey, metric string, observation health.Observation,
) error {
	return s.db.queries.UpsertHealthObservation(ctx, storedb.UpsertHealthObservationParams{
		RepositoryID:      databaseUUID(key.RepositoryID),
		CatalogRevisionID: databaseUUID(key.CatalogRevisionID),
		HealthName:        key.Name,
		DefinitionDigest:  key.DefinitionDigest,
		MetricName:        metric,
		EvaluatedAt:       databaseTime(observation.EvaluatedAt),
		ValidUntil:        databaseTime(observation.ValidUntil),
		Value:             observation.Value,
		Diagnostic:        nullableText(observation.Diagnostic),
	})
}

func (s *HealthStore) ListHealthMarkers(
	ctx context.Context, subject health.Subject, start, end time.Time,
) ([]health.Marker, error) {
	rows, err := s.db.queries.ListHealthMarkers(ctx, storedb.ListHealthMarkersParams{
		SubjectType: subject.Type,
		SubjectID:   databaseUUID(subject.ID),
		WindowStart: databaseTime(start),
		WindowEnd:   databaseTime(end),
		MaxMarkers:  health.MaxMarkers + 1,
	})
	if err != nil {
		return nil, fmt.Errorf("read Health markers: %w", err)
	}

	markers := make([]health.Marker, 0, len(rows))
	for _, row := range rows {
		id := uuid.UUID(row.ID.Bytes).String()
		marker := health.Marker{Time: row.EventTime.Time.UTC(), Outcome: row.Outcome}
		if subject.Type == "target" {
			marker.Type = "run-finished"
			marker.Action = row.Action
			marker.Link = "/runs/" + id
		} else {
			marker.Type = "promotion-outcome-observed"
			marker.Link = "/promotions/" + id
		}
		markers = append(markers, marker)
	}
	return markers, nil
}
