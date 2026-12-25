package store

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/gate"
	"github.com/slipramp/slipramp/internal/health"
	"github.com/slipramp/slipramp/internal/promotion"
	"github.com/slipramp/slipramp/internal/repository"
)

func healthCatalog(query string) catalog.Catalog {
	c := persistedCatalog("1")
	c.Targets[0].Spec.Health = "network"
	c.Health = []catalog.Health{{
		APIVersion: catalog.APIVersion,
		Kind:       catalog.HealthKind,
		Metadata:   catalog.Metadata{Name: "network"},
		Source:     catalog.Source{Path: ".slipramp/health.yaml", Document: 1},
		Spec: catalog.HealthSpec{
			Source: "homelab",
			Metrics: []catalog.HealthMetric{
				{Name: "traffic", Unit: "bytes", Query: query},
				{Name: "errors", Unit: "ratio", Query: "error_ratio", Warning: &catalog.HealthThreshold{Above: new(0.0)}},
			},
		},
	}}
	return c
}

func TestHealthCatalogSnapshotIntegration(t *testing.T) {
	ctx, _, db := openIntegrationDatabase(t)
	defer db.Close()

	now := time.Now().UTC()
	repo := createRefreshHistoryRepository(t, db, "ops", now)
	var snapshots []string
	for i, commit := range []string{"a", "b", "c", "d"} {
		definitions := healthCatalog("sum(traffic)")
		extra := healthCatalog("backup_traffic").Health[0]
		extra.Metadata.Name = "backup"
		extra.Source.Document = 2
		definitions.Health = append(definitions.Health, extra)
		if i == 1 {
			definitions.Health[0], definitions.Health[1] = definitions.Health[1], definitions.Health[0]
		}
		if i >= 2 {
			definitions.Health[0].Spec.Metrics[0].Query = "max(traffic)"
		}
		if i == 3 {
			metrics := definitions.Health[0].Spec.Metrics
			metrics[0], metrics[1] = metrics[1], metrics[0]
		}
		refresh := successfulCatalogRefresh(strings.Repeat(commit, 40), now.Add(time.Duration(i+1)*time.Minute), uuid.New())
		refresh.Revision.Catalog = definitions
		if err := db.RecordRepositoryRefresh(ctx, repo, refresh); err != nil {
			t.Fatal(err)
		}
		assertCatalogSnapshotIdentity(t, db, refresh.Revision.ID)
		snapshots = append(snapshots, catalogSnapshotID(t, db, refresh.Revision.ID))

		stored, err := db.GetCatalogRevision(ctx, repo, refresh.Revision.ID)
		if err != nil || len(stored.Catalog.Health) != 2 || stored.Catalog.Health[0].Metadata.Name != "backup" {
			t.Fatalf("stored Health = %#v, %v", stored.Catalog.Health, err)
		}
		want := definitions.Health[0]
		if i == 1 {
			want = definitions.Health[1]
		}
		if !reflect.DeepEqual(stored.Catalog.Health[1], want) || stored.Catalog.Targets[0].Spec.Health != "network" {
			t.Fatalf("Health definition did not round trip: %#v", stored.Catalog)
		}
	}
	if snapshots[0] != snapshots[1] || snapshots[1] == snapshots[2] || snapshots[2] == snapshots[3] {
		t.Fatalf("snapshot identity for reordered resources, edited query, and reordered metrics = %v", snapshots)
	}
}

func TestHealthAttachmentsIntegration(t *testing.T) {
	ctx, _, db := openIntegrationDatabase(t)
	defer db.Close()

	now := time.Now().UTC().Truncate(time.Microsecond)
	const cloneURL = "https://example.com/ops.git"
	create := func(name string) uuid.UUID {
		t.Helper()
		repo, err := db.CreateRepository(ctx, repository.Repository{
			ID: uuid.New(), Name: name, CloneURL: cloneURL, Branch: name,
			CommitIndexing: repository.CommitIndexingObservedHeads, CreatedAt: now,
		})
		if err != nil {
			t.Fatal(err)
		}
		return repo.ID
	}
	activate := func(repo uuid.UUID, commit string, c catalog.Catalog) uuid.UUID {
		t.Helper()
		now = now.Add(time.Minute)
		refresh := successfulCatalogRefresh(strings.Repeat(commit, 40), now, uuid.New())
		refresh.Revision.Catalog = c
		if err := db.RecordRepositoryRefresh(ctx, repo, refresh); err != nil {
			t.Fatal(err)
		}
		return refresh.Revision.ID
	}

	prod := create("prod")
	first := activate(prod, "a", healthCatalog("prod_traffic"))
	targetID := activeTargetID(t, db, prod, "network")
	stage := promotionTestStage("main", "colo", "core", "api", now)
	stage.HealthStatus = new("Healthy")
	stage.HealthName = new("network")
	stage.RepositoryURL = cloneURL
	stage.RepositoryName = ""
	stage.Environment, stage.TargetBranch, stage.SourcePaths = "", "", nil
	replace := func(stages ...promotion.Stage) {
		t.Helper()
		now = now.Add(time.Second)
		snapshot := promotionTestSnapshot(uuid.New(), "main", "colo", now)
		for i := range stages {
			stages[i].FirstObservedAt, stages[i].LastObservedAt = now, now
		}
		if err := db.ReplacePromotionStageSnapshot(ctx, snapshot, stages); err != nil {
			t.Fatal(err)
		}
	}
	replace(stage)

	read := func(names ...string) map[uuid.UUID]health.Attachment {
		t.Helper()
		store, err := db.HealthStore(promotion.IntegrationSet{
			"main": {ClusterName: "colo", Repositories: names},
		})
		if err != nil {
			t.Fatal(err)
		}
		items, err := store.ListHealthAttachments(ctx)
		if err != nil {
			t.Fatal(err)
		}
		byID := make(map[uuid.UUID]health.Attachment, len(items))
		for _, item := range items {
			if _, duplicate := byID[item.SubjectID]; duplicate {
				t.Fatalf("duplicate attachment %#v", item)
			}
			byID[item.SubjectID] = item
		}
		return byID
	}
	items := read("prod")
	target, attached := items[targetID], items[stage.ID]
	if len(items) != 2 || target.SubjectType != "target" || attached.SubjectType != "stage" ||
		attached.RepositoryID != prod || attached.CatalogRevisionID != first || attached.Definition == nil ||
		len(attached.DefinitionDigest) != 64 || attached.DefinitionDigest != target.DefinitionDigest ||
		!reflect.DeepEqual(target.Definition, attached.Definition) {
		t.Fatalf("shared Health = %#v", items)
	}
	checkUnresolved := func(names ...string) {
		t.Helper()
		got, present := read(names...)[stage.ID]
		if !present || got.Definition != nil || got.DefinitionDigest != "" {
			t.Fatalf("expected unresolved Stage with allowlist %v, got %#v", names, got)
		}
	}

	checkUnresolved("other")
	other := create("other")
	checkUnresolved("prod", "other")
	activate(other, "b", healthCatalog("other_traffic"))
	checkUnresolved("prod", "other")
	items = read("other")
	if items[stage.ID].RepositoryID != other || items[stage.ID].Definition == nil || items[targetID].Definition == nil ||
		items[stage.ID].Definition.Spec.Metrics[0].Query != "other_traffic" ||
		items[targetID].Definition.Spec.Metrics[0].Query != "prod_traffic" {
		t.Fatalf("cross-Repository Health lookup = %#v", items)
	}
	if err := db.RemoveRepository(ctx, other, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	next := activate(prod, "c", healthCatalog("new_traffic"))
	items = read("prod", "other")
	updated := items[stage.ID]
	if len(items) != 2 || updated.CatalogRevisionID != next || updated.Definition == nil ||
		updated.Definition.Spec.Metrics[0].Query != "new_traffic" || updated.DefinitionDigest == attached.DefinitionDigest ||
		items[targetID].DefinitionDigest != updated.DefinitionDigest {
		t.Fatalf("attachments after activation = %#v", items)
	}

	stage.HealthName = new("")
	replace(stage)
	checkUnresolved("prod")
	stage.HealthName = nil
	replace(stage)
	if _, ok := read("prod")[stage.ID]; ok {
		t.Error("Stage retained an attachment after its annotation was removed")
	}
	stage.HealthName = new("network")
	replace(stage)
	if recovered := read("prod")[stage.ID]; recovered.DefinitionDigest != updated.DefinitionDigest {
		t.Fatalf("reinstated Stage annotation resolved to %#v", recovered)
	}
	activate(prod, "d", persistedCatalog("1"))
	checkUnresolved("prod")
	if _, ok := read("prod")[targetID]; ok {
		t.Error("detached Target still has an attachment")
	}
	stored, err := db.GetPromotionStage(ctx, stage.ID)
	if err != nil || stored.HealthStatus == nil || *stored.HealthStatus != "Healthy" ||
		stored.HealthName == nil || *stored.HealthName != "network" {
		t.Fatalf("native Stage after definition removal = %#v, %v", stored, err)
	}
	replace()
	if items := read("prod"); len(items) != 0 {
		t.Errorf("archived Stage retained attachments: %#v", items)
	}
}

func TestHealthObservationsIntegration(t *testing.T) {
	ctx, _, db := openIntegrationDatabase(t)
	defer db.Close()
	now := time.Now().UTC().Truncate(time.Microsecond)
	repo := createRefreshHistoryRepository(t, db, "ops", now.Add(-time.Hour))
	activate := func(commit, query string, at time.Time) uuid.UUID {
		t.Helper()
		refresh := successfulCatalogRefresh(strings.Repeat(commit, 40), at, uuid.New())
		refresh.Revision.Catalog = healthCatalog(query)
		if err := db.RecordRepositoryRefresh(ctx, repo, refresh); err != nil {
			t.Fatal(err)
		}
		return refresh.Revision.ID
	}
	first := activate("a", "prod_traffic", now.Add(-time.Minute))
	target := health.Subject{Type: "target", ID: activeTargetID(t, db, repo, "network")}
	stageAt := now.Add(-2 * time.Hour)
	stage := promotionTestStage("main", "colo", "core", "api", stageAt)
	stage.HealthName = new("network")
	stage.RepositoryURL = "https://github.com/example/ops.git"
	subject := health.Subject{Type: "stage", ID: stage.ID}
	observe := func(at time.Time) {
		t.Helper()
		stage.FirstObservedAt, stage.LastObservedAt = at, at
		snapshot := promotionTestSnapshot(uuid.New(), "main", "colo", at)
		if err := db.ReplacePromotionStageSnapshot(ctx, snapshot, []promotion.Stage{stage}); err != nil {
			t.Fatal(err)
		}
	}
	observe(stageAt)
	storage, err := db.HealthStore(promotion.IntegrationSet{
		"main": {ClusterName: "colo", Repositories: []string{"ops"}, MaximumStageObservationAge: time.Hour},
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err := storage.GetHealthState(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	key := state.Attachment.DefinitionKey
	if key.CatalogRevisionID != first || key.RepositoryID != repo || key.DefinitionDigest == "" {
		t.Fatalf("resolved key = %#v", key)
	}
	wrongType := health.Subject{Type: "stage", ID: target.ID}
	if _, err := storage.GetHealthState(ctx, wrongType); !errors.Is(err, health.ErrSubjectNotFound) {
		t.Fatalf("wrong subject type returned %v", err)
	}

	var calls atomic.Int64
	var outage atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if outage.Load() {
			http.Error(w, "private body", http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, `{"status":"success","data":{"resultType":"scalar","result":[100,"1"]}}`)
	}))
	defer server.Close()
	logger := slog.New(slog.DiscardHandler)
	coordinator, err := gate.NewEvaluationCoordinator(db, gate.SourceSet{
		"homelab": gate.PrometheusSource{HTTPSource: gate.HTTPSource{
			URL: server.URL, Timeout: time.Second, EvaluationInterval: time.Minute, MaximumConcurrency: 1,
		}},
	}, uuid.New(), logger, nil)
	if err != nil {
		t.Fatal(err)
	}
	sources := coordinator.PrometheusSources()
	defer sources["homelab"].Client.Close()
	read := func(service *health.Service, subject health.Subject) health.Summary {
		t.Helper()
		summary, err := service.Summary(ctx, subject)
		if err != nil {
			t.Fatal(err)
		}
		return summary
	}

	service := health.NewService(storage, sources, logger, nil)
	if stale := read(service, subject); stale.State != "unresolved" || !strings.Contains(stale.Diagnostic, "stale") {
		t.Fatalf("stale Stage mapping = %#v", stale)
	}
	observe(now)
	if pending := read(service, target); pending.Verdict != "unknown" || pending.Metrics[0].State != "pending" {
		t.Fatalf("first summary = %#v", pending)
	}
	expired := health.Observation{EvaluatedAt: now.Add(-3 * time.Minute), ValidUntil: now, Value: new(1.0)}
	if err := storage.UpsertHealthObservation(ctx, key, "errors", expired); err != nil {
		t.Fatal(err)
	}
	stale := read(service, subject)
	if stale.Verdict != "unknown" || stale.Metrics[1].State != "stale" || stale.Metrics[1].Value != nil {
		t.Fatalf("expired observation = %#v", stale)
	}
	if calls.Load() != 0 {
		t.Fatal("summary queried Prometheus")
	}

	poll := func(service *health.Service, want string) {
		t.Helper()
		runCtx, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			service.Run(runCtx)
		}()
		defer func() {
			stop()
			<-done
		}()
		deadline := time.Now().Add(5 * time.Second)
		for {
			summary := read(service, subject)
			if len(summary.Metrics) == 2 && summary.Metrics[0].State == want && summary.Metrics[1].State == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("Stage metrics did not become %s: %#v", want, summary)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	poll(service, "fresh")
	shared := read(service, target)
	if calls.Load() != 2 || shared.Verdict != "warning" || !reflect.DeepEqual(shared, read(service, subject)) {
		t.Fatalf("shared observations = %#v, query count = %d", shared, calls.Load())
	}

	// A restart reads the current rows immediately and refreshes them even
	// when their validity deadlines are still in the future.
	outage.Store(true)
	restarted := health.NewService(storage, sources, logger, nil)
	if !reflect.DeepEqual(shared, read(restarted, target)) {
		t.Error("restart lost observations")
	}
	poll(restarted, "failed")
	failure := read(restarted, target)
	if failure.Verdict != "unknown" || !failure.Incomplete || failure.Metrics[0].Value != nil ||
		failure.Metrics[0].Diagnostic != "Prometheus source returned HTTP 503." {
		t.Fatalf("failure = %#v", failure)
	}
	if removed := read(health.NewService(storage, nil, logger, nil), target); removed.State != "unavailable" {
		t.Fatalf("removed source = %#v", removed)
	}
	outage.Store(false)
	poll(health.NewService(storage, sources, logger, nil), "fresh")
	if calls.Load() != 6 || read(service, subject).Verdict != "warning" {
		t.Fatalf("recovery query count = %d", calls.Load())
	}

	late := health.Observation{EvaluatedAt: now.Add(-time.Second), ValidUntil: now.Add(time.Minute), Value: new(0.0)}
	if err := storage.UpsertHealthObservation(ctx, key, "errors", late); err != nil {
		t.Fatal(err)
	}
	if read(service, target).Verdict != "warning" {
		t.Fatal("late observation replaced a newer value")
	}
	second := activate("b", "changed_traffic", now)
	late.EvaluatedAt = now.Add(time.Second)
	if err := storage.UpsertHealthObservation(ctx, key, "errors", late); err != nil {
		t.Fatal(err)
	}
	changed := read(service, subject)
	if changed.CatalogRevisionID == nil || *changed.CatalogRevisionID != second ||
		changed.DefinitionDigest == key.DefinitionDigest || changed.Metrics[1].State != "pending" {
		t.Fatalf("late value under new definition = %#v", changed)
	}

	stage.HealthName = nil
	observe(now.Add(time.Second))
	if got := read(service, subject); got.State != "unconfigured" || got.Incomplete || len(got.Metrics) != 0 {
		t.Fatalf("detached Stage = %#v", got)
	}
	archive := promotionTestSnapshot(uuid.New(), "main", "colo", now.Add(2*time.Second))
	if err := db.ReplacePromotionStageSnapshot(ctx, archive, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Summary(ctx, subject); !errors.Is(err, health.ErrSubjectNotFound) {
		t.Fatalf("archived Stage returned %v", err)
	}
}

func TestHealthPromotionMarkersIntegration(t *testing.T) {
	createdAt := time.Now().UTC().Truncate(time.Microsecond)
	f := newPromotionIntegrationFixture(t, createdAt)
	accepted, err := f.database.AcceptPromotionRequest(f.ctx,
		f.acceptance(t, f.request("external-dns-prod.01test.freight"), createdAt.Add(time.Minute)))
	if err != nil {
		t.Fatal(err)
	}
	identity := promotion.ReconciliationReport{
		PromotionID: accepted.ID, ClusterName: accepted.StageSnapshot.ClusterName,
		KargoName: accepted.ExternalPromotionID, KargoUID: "uid", ObservedAt: accepted.CreatedAt.Add(time.Second),
	}
	if _, err := f.database.ReportPromotionReconciliation(f.ctx, identity); err != nil {
		t.Fatal(err)
	}
	identity.Phase = new(promotion.KargoPhaseSucceeded)
	identity.ObservedAt = accepted.CreatedAt.Add(2 * time.Second)
	if _, err := f.database.ReportPromotionReconciliation(f.ctx, identity); err != nil {
		t.Fatal(err)
	}
	storage, err := f.database.HealthStore(nil)
	if err != nil {
		t.Fatal(err)
	}
	read := func(stageID uuid.UUID, end time.Time) []health.Marker {
		t.Helper()
		markers, err := storage.ListHealthMarkers(f.ctx, health.Subject{Type: "stage", ID: stageID}, createdAt, end)
		if err != nil {
			t.Fatal(err)
		}
		return markers
	}
	want := health.Marker{
		Time: identity.ObservedAt, Type: "promotion-outcome-observed",
		Outcome: "succeeded", Link: "/promotions/" + accepted.ID.String(),
	}
	if got := read(accepted.StageID, identity.ObservedAt); len(got) != 1 || got[0] != want {
		t.Fatalf("Promotion markers = %#v", got)
	}
	if len(read(uuid.New(), identity.ObservedAt)) != 0 || len(read(accepted.StageID, accepted.CreatedAt)) != 0 {
		t.Fatal("marker appeared outside the observed Stage or time window")
	}
}

func TestHealthRunMarkersIntegration(t *testing.T) {
	ctx, _, db := openIntegrationDatabase(t)
	defer db.Close()
	now := time.Now().UTC().Truncate(time.Microsecond)
	repo, revision := uuid.New(), uuid.New()
	createGateTestRepository(t, db, repo, revision, now.Add(-time.Minute))
	record := gateTestRun(t, db, repo, revision, now)
	if _, err := db.CreateRun(ctx, record, nil); err != nil {
		t.Fatal(err)
	}
	storage, err := db.HealthStore(nil)
	if err != nil {
		t.Fatal(err)
	}
	finished := now.Add(time.Minute)
	read := func(id uuid.UUID) []health.Marker {
		t.Helper()
		markers, err := storage.ListHealthMarkers(ctx, health.Subject{Type: "target", ID: id}, now, finished)
		if err != nil {
			t.Fatal(err)
		}
		return markers
	}
	if len(read(record.TargetID)) != 0 {
		t.Fatal("queued Run has a completion marker")
	}
	if _, err := db.CancelRun(ctx, record.ID, finished, nil); err != nil {
		t.Fatal(err)
	}
	want := health.Marker{
		Time: finished, Type: "run-finished", Action: "preview",
		Outcome: "canceled", Link: "/runs/" + record.ID.String(),
	}
	if got := read(record.TargetID); len(got) != 1 || got[0] != want {
		t.Fatalf("completion markers = %#v", got)
	}
	if len(read(uuid.New())) != 0 {
		t.Fatal("Run appeared on another Target")
	}
}
