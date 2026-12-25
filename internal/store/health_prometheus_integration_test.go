package store

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/gate"
	"github.com/slipramp/slipramp/internal/health"
	"github.com/slipramp/slipramp/internal/promotion"
)

func TestHealthPrometheusIntegration(t *testing.T) {
	endpoint := os.Getenv("TEST_PROMETHEUS_URL")
	if endpoint == "" {
		t.Skip("set TEST_PROMETHEUS_URL to run against Prometheus")
	}
	upstream, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	var outage atomic.Bool
	outage.Store(true)
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if outage.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	defer source.Close()

	ctx, _, db := openIntegrationDatabase(t)
	defer db.Close()
	now := time.Now().UTC().Truncate(time.Microsecond)
	repo := createRefreshHistoryRepository(t, db, "infrastructure", now.Add(-time.Hour))
	refresh := successfulCatalogRefresh(strings.Repeat("a", 40), now.Add(-time.Minute), uuid.New())
	contents := healthCatalog("vector(42)")
	metric := &contents.Health[0].Spec.Metrics[1]
	metric.Query = "vector(0.08)"
	metric.Critical = &catalog.HealthThreshold{Above: new(0.05)}
	contents.Gates[0].Spec.Evaluator.(*gate.PrometheusDefinition).Query = "vector(0)"
	refresh.Revision.Catalog = contents
	if err := db.RecordRepositoryRefresh(ctx, repo, refresh); err != nil {
		t.Fatal(err)
	}

	stage := promotionTestStage("main", "colo", "core", "api", now)
	stage.HealthStatus = new("Healthy")
	stage.HealthName = new("network")
	stage.RepositoryURL = "https://github.com/example/infrastructure.git"
	stage.RepositoryName = "infrastructure"
	snapshot := promotionTestSnapshot(uuid.New(), "main", "colo", now)
	if err := db.ReplacePromotionStageSnapshot(ctx, snapshot, []promotion.Stage{stage}); err != nil {
		t.Fatal(err)
	}
	storage, err := db.HealthStore(promotion.IntegrationSet{
		"main": {ClusterName: "colo", Repositories: []string{"infrastructure"}, MaximumStageObservationAge: time.Hour},
	})
	if err != nil {
		t.Fatal(err)
	}
	record := gateTestRun(t, db, repo, refresh.Revision.ID, now.Add(-time.Second))
	if _, err := db.CreateRun(ctx, record, nil); err != nil {
		t.Fatal(err)
	}

	processID := uuid.New()
	logger := slog.New(slog.DiscardHandler)
	recording := recordingGateStore{Database: db, observations: make(chan gate.CurrentObservation, 32)}
	coordinator, err := gate.NewEvaluationCoordinator(recording, gate.SourceSet{"homelab": gate.PrometheusSource{
		URL: source.URL, EvaluationInterval: time.Second, Timeout: 800 * time.Millisecond, MaximumConcurrency: 1,
	}}, processID, logger, nil)
	if err != nil {
		t.Fatal(err)
	}
	service := health.NewService(storage, coordinator.PrometheusSources(), logger, nil)
	runCtx, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	workers.Go(func() { coordinator.Run(runCtx) })
	workers.Go(func() { service.Run(runCtx) })
	defer func() {
		cancel()
		workers.Wait()
	}()

	target := health.Subject{Type: "target", ID: record.TargetID}
	shared := health.Subject{Type: "stage", ID: stage.ID}
	await := func(wantGate gate.ObservationState, wantMetric string) {
		t.Helper()
		var state gate.ObservationState
		for {
			summary, err := service.Summary(ctx, shared)
			if err != nil || len(summary.Metrics) != 2 {
				t.Fatalf("Stage summary = %#v, %v", summary, err)
			}
			if state == wantGate && summary.Metrics[1].State == wantMetric {
				if wantMetric == "fresh" && summary.Verdict != "critical" {
					t.Fatalf("measured verdict = %s", summary.Verdict)
				}
				return
			}
			select {
			case observation := <-recording.observations:
				state = observation.Observation.State
			case <-time.After(50 * time.Millisecond):
			case <-ctx.Done():
				t.Fatalf("waiting for Gate %s and metric %s, got %s, %#v", wantGate, wantMetric, state, summary)
			}
		}
	}
	await(gate.ObservationUnavailable, "failed")
	assertNoGateRunAssignment(t, db, processID, time.Now().UTC())
	outage.Store(false)
	await(gate.ObservationPassing, "fresh")

	// A critical Health verdict must not block release under a passing Gate.
	assigned, err := db.claimQueuedRunAt(ctx, "colo", testSchedulingCapacity(), processID, time.Now().UTC())
	if err != nil || assigned.ID != record.ID {
		t.Fatalf("claim recovered Run = %v, %v", assigned.ID, err)
	}
	finished := time.Now().UTC().Truncate(time.Microsecond)
	finishAssignedRun(t, db, assigned, finished)
	time.Sleep(time.Millisecond) // Range endpoints are truncated to milliseconds.
	for _, subject := range []health.Subject{target, shared} {
		history, err := service.History(ctx, subject, "1h")
		if err != nil || len(history.Series) != 2 {
			t.Fatalf("history = %#v, %v", history, err)
		}
		for i, want := range []float64{42, 0.08} {
			series := history.Series[i]
			if len(series.Values) != 241 || series.Diagnostic != "" {
				t.Fatalf("series %s = %d samples, %s", series.Name, len(series.Values), series.Diagnostic)
			}
			for _, value := range series.Values {
				if value == nil || *value != want {
					t.Fatalf("expected %g at every step of %s", want, series.Name)
				}
			}
		}
		if subject == shared {
			if len(history.Markers) != 0 {
				t.Fatalf("Run leaked to Stage: %#v", history.Markers)
			}
			continue
		}
		want := health.Marker{
			Time: finished, Type: "run-finished", Action: "preview",
			Outcome: "failed", Link: "/runs/" + record.ID.String(),
		}
		if len(history.Markers) != 1 || history.Markers[0] != want {
			t.Fatalf("Run markers = %#v", history.Markers)
		}
	}
}
