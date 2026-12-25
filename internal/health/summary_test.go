package health

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/prometheus"
)

type summaryStore struct {
	Store
	state State
}

func (s *summaryStore) GetHealthState(context.Context, Subject) (State, error) {
	return s.state, nil
}

func testAttachment(source, query string) Attachment {
	return Attachment{
		Attached:          true,
		RepositoryID:      uuid.New(),
		CatalogRevisionID: uuid.New(),
		Name:              "service",
		DefinitionDigest:  strings.Repeat("a", 64),
		Definition: &catalog.Health{Spec: catalog.HealthSpec{
			Source: source,
			Metrics: []catalog.HealthMetric{{
				Name: "errors", Unit: "ratio", Query: query,
				Warning:  &catalog.HealthThreshold{Above: new(0.01)},
				Critical: &catalog.HealthThreshold{Above: new(0.05)},
			}},
		}},
	}
}

func TestSummaryFreshnessAndThresholds(t *testing.T) {
	t.Parallel()
	at := time.Unix(100, 0).UTC()
	now := at
	a := testAttachment("private-source", "private-query")
	a.Definition.Spec.Metrics = append(a.Definition.Spec.Metrics,
		catalog.HealthMetric{Name: "free", Unit: "bytes", Warning: &catalog.HealthThreshold{Below: new(10.0)}},
		catalog.HealthMetric{Name: "traffic", Unit: "number"})
	samples := map[string]Observation{}
	store := &summaryStore{state: State{Attachment: a, Observations: samples}}
	service := NewService(store, map[string]prometheus.Source{"private-source": {}}, slog.New(slog.DiscardHandler), nil)
	service.now = func() time.Time { return now }
	fresh := func(value float64) Observation {
		return Observation{EvaluatedAt: at, ValidUntil: at.Add(time.Minute), Value: &value}
	}
	read := func(verdict string, incomplete bool, states ...string) Summary {
		t.Helper()
		got, err := service.Summary(t.Context(), Subject{})
		if err != nil || got.Verdict != verdict || got.Incomplete != incomplete || len(got.Metrics) != len(states) {
			t.Fatalf("want %q, incomplete %v, states %v; got %#v, %v", verdict, incomplete, states, got, err)
		}
		for i, m := range got.Metrics {
			if m.State != states[i] || (m.Value != nil) != (m.State == "fresh") {
				t.Fatalf("metric %d = %#v, want %s", i, m, states[i])
			}
		}
		data, err := json.Marshal(got)
		if err != nil || strings.Contains(string(data), "private-") {
			t.Fatalf("unsafe summary %s, %v", data, err)
		}
		return got
	}
	read("unknown", true, "pending", "pending", "pending")
	samples["errors"] = fresh(0.01)
	samples["free"] = fresh(10)
	read("healthy", true, "fresh", "fresh", "pending")
	samples["traffic"] = fresh(0)
	samples["errors"] = fresh(0.05)
	read("warning", false, "fresh", "fresh", "fresh")
	samples["errors"] = fresh(0.06)
	samples["free"] = Observation{EvaluatedAt: at, ValidUntil: at.Add(time.Minute), Diagnostic: "request failed"}
	got := read("critical", true, "fresh", "failed", "fresh")
	if got.Metrics[0].Severity != "critical" || got.Metrics[1].Diagnostic == "" || *got.Metrics[2].Value != 0 {
		t.Fatal(got)
	}
	samples["free"] = fresh(1)
	read("critical", false, "fresh", "fresh", "fresh")
	now = at.Add(time.Minute)
	read("unknown", true, "stale", "stale", "stale")
	samples["free"] = Observation{EvaluatedAt: now, ValidUntil: now.Add(time.Minute), Value: new(9.0)}
	read("warning", true, "stale", "fresh", "stale")
	a.Definition.Spec.Metrics = a.Definition.Spec.Metrics[2:]
	read("", true, "stale")
	store.state.Attachment.StaleAfter = now.Add(-time.Second)
	if stale := read("", true); stale.State != "unresolved" || !strings.Contains(stale.Diagnostic, "stale") {
		t.Fatal(stale)
	}
}
