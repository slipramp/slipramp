// Package health observes workload metrics independently of release policy.
package health

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/catalog"
)

var ErrSubjectNotFound = errors.New("health subject not found")

type Subject struct {
	Type string
	ID   uuid.UUID
}

// DefinitionKey identifies one definition shared by all of its active subjects.
type DefinitionKey struct {
	RepositoryID      uuid.UUID
	CatalogRevisionID uuid.UUID
	Name              string
	DefinitionDigest  string
}

type Attachment struct {
	DefinitionKey
	RepositoryName string
	SubjectType    string
	SubjectID      uuid.UUID
	Attached       bool
	StaleAfter     time.Time
	Definition     *catalog.Health
}

func (a Attachment) stale(now time.Time) bool {
	return !a.StaleAfter.IsZero() && now.After(a.StaleAfter)
}

type Observation struct {
	EvaluatedAt time.Time
	ValidUntil  time.Time
	Value       *float64
	Diagnostic  string
}

type State struct {
	Attachment   Attachment
	Observations map[string]Observation
}

type Store interface {
	ListHealthMarkers(context.Context, Subject, time.Time, time.Time) ([]Marker, error)
	ListHealthAttachments(context.Context) ([]Attachment, error)
	UpsertHealthObservation(context.Context, DefinitionKey, string, Observation) error
	GetHealthState(context.Context, Subject) (State, error)
}

type Summary struct {
	State             string     `json:"state"`
	Name              string     `json:"name,omitempty"`
	RepositoryID      *uuid.UUID `json:"repositoryId,omitempty"`
	CatalogRevisionID *uuid.UUID `json:"catalogRevisionId,omitempty"`
	DefinitionDigest  string     `json:"definitionDigest,omitempty"`
	Verdict           string     `json:"verdict,omitempty"`
	Incomplete        bool       `json:"incomplete"`
	Diagnostic        string     `json:"diagnostic,omitempty"`
	Metrics           []Metric   `json:"metrics"`
}

type Metric struct {
	Name        string                   `json:"name"`
	Title       string                   `json:"title,omitempty"`
	Unit        string                   `json:"unit"`
	Warning     *catalog.HealthThreshold `json:"warning,omitempty"`
	Critical    *catalog.HealthThreshold `json:"critical,omitempty"`
	State       string                   `json:"state"`
	Severity    string                   `json:"severity,omitempty"`
	Value       *float64                 `json:"value,omitempty"`
	EvaluatedAt *time.Time               `json:"evaluatedAt,omitempty"`
	ValidUntil  *time.Time               `json:"validUntil,omitempty"`
	Diagnostic  string                   `json:"diagnostic,omitempty"`
}

func (s *Service) Summary(ctx context.Context, subject Subject) (Summary, error) {
	state, err := s.store.GetHealthState(ctx, subject)
	if err != nil {
		return Summary{}, err
	}

	a := state.Attachment
	result := Summary{State: "unconfigured", Metrics: []Metric{}}
	if !a.Attached {
		return result, nil
	}

	now := s.now().UTC()
	result.Name = a.Name
	result.State = "unresolved"
	result.Incomplete = true
	switch {
	case a.stale(now):
		result.Diagnostic = "The Kargo Stage observation is stale."
	case a.Name == "":
		result.Diagnostic = "The Health annotation is invalid."
	case a.RepositoryID == uuid.Nil:
		result.Diagnostic = "The Stage does not map to exactly one allowed Repository."
	case a.Definition == nil:
		result.Diagnostic = "The Health definition is missing from the active catalog."
	default:
		_, available := s.sources[a.Definition.Spec.Source]
		result = summarize(a, state.Observations, available, now)
	}
	return result, nil
}

func summarize(a Attachment, observations map[string]Observation, available bool, now time.Time) Summary {
	result := Summary{
		State:             "configured",
		Name:              a.Name,
		RepositoryID:      &a.RepositoryID,
		CatalogRevisionID: &a.CatalogRevisionID,
		DefinitionDigest:  a.DefinitionDigest,
	}
	if !available {
		result.State = "unavailable"
		result.Diagnostic = "The Prometheus source is no longer configured."
	}

	for _, definition := range a.Definition.Spec.Metrics {
		metric := currentMetric(definition, observations[definition.Name], available, now)
		result.Metrics = append(result.Metrics, metric)
		if metric.State != "fresh" {
			result.Incomplete = true
		}
		if metric.Warning == nil && metric.Critical == nil {
			continue
		}
		switch {
		case metric.Severity == "critical":
			result.Verdict = "critical"
		case metric.Severity == "warning" && result.Verdict != "critical":
			result.Verdict = "warning"
		case metric.State != "fresh" && (result.Verdict == "" || result.Verdict == "healthy"):
			result.Verdict = "unknown"
		case result.Verdict == "":
			result.Verdict = "healthy"
		}
	}
	return result
}

func currentMetric(def catalog.HealthMetric, sample Observation, available bool, now time.Time) Metric {
	m := Metric{
		Name: def.Name, Title: def.Title, Unit: def.Unit,
		Warning: def.Warning, Critical: def.Critical,
	}
	if !available {
		m.State = "unavailable"
		return m
	}
	if sample.EvaluatedAt.IsZero() {
		m.State = "pending"
		return m
	}

	m.EvaluatedAt, m.ValidUntil = &sample.EvaluatedAt, &sample.ValidUntil
	m.Diagnostic = sample.Diagnostic
	switch {
	case !now.Before(sample.ValidUntil) || now.Before(sample.EvaluatedAt):
		m.State = "stale"
	case sample.Value == nil:
		m.State = "failed"
	default:
		m.State = "fresh"
		m.Value = sample.Value
		switch {
		case breached(m.Critical, *m.Value):
			m.Severity = "critical"
		case breached(m.Warning, *m.Value):
			m.Severity = "warning"
		}
	}
	return m
}

func breached(bound *catalog.HealthThreshold, value float64) bool {
	return bound != nil && ((bound.Above != nil && value > *bound.Above) ||
		(bound.Below != nil && value < *bound.Below))
}
