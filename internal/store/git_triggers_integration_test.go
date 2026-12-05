package store

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/gate"
	"github.com/slipramp/slipramp/internal/gittrigger"
	"github.com/slipramp/slipramp/internal/placement"
	"github.com/slipramp/slipramp/internal/repository"
	"github.com/slipramp/slipramp/internal/run"
)

func TestGitTriggerDeliveryLifecycleIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	repositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1600")
	createdAt := time.Date(2026, time.October, 20, 12, 0, 0, 0, time.UTC)
	_, err := database.CreateRepository(ctx, repository.Repository{
		ID:             repositoryID,
		Name:           "git-triggers",
		CloneURL:       "https://github.com/example/git-triggers.git",
		Branch:         "main",
		CommitIndexing: repository.CommitIndexingObservedHeads,
		CreatedAt:      createdAt,
	})
	if err != nil {
		t.Fatalf("CreateRepository() error = %v", err)
	}

	commitA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	revisionAID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1601")
	initial := successfulCatalogRefresh(commitA, createdAt.Add(time.Minute), revisionAID)
	initial.Revision.Catalog = gitTriggeredCatalog()
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, initial); err != nil {
		t.Fatalf("record initial catalog: %v", err)
	}
	assertGitTriggerDeliveryCount(t, database, 0)

	unchanged := successfulCatalogRefresh(
		commitA,
		createdAt.Add(2*time.Minute),
		uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1602"),
	)
	unchanged.ChangedPaths = []string{"infrastructure/network/main.tf"}
	unchanged.Revision.Catalog = gitTriggeredCatalog()
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, unchanged); err != nil {
		t.Fatalf("record unchanged catalog: %v", err)
	}
	assertGitTriggerDeliveryCount(t, database, 0)
	attempts, err := database.ListRepositoryRefreshAttempts(ctx, repositoryID, 10, 0)
	if err != nil {
		t.Fatalf("list unchanged-head refresh attempts: %v", err)
	}
	if attempts.Total != 1 || len(attempts.Items) != 1 || attempts.Items[0].ID != initial.AttemptID ||
		attempts.Items[0].Outcome != repository.RefreshOutcomeAccepted ||
		attempts.Items[0].CommitSHA == nil || *attempts.Items[0].CommitSHA != commitA {
		t.Errorf("unchanged-head refresh attempts = %#v", attempts)
	}

	commitB := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	rejectionReason := "catalog is invalid"
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, repository.RefreshResult{
		AttemptID:     uuid.New(),
		Source:        repository.RefreshSourcePeriodic,
		Commit:        &repository.Commit{SHA: commitB},
		AttemptedAt:   createdAt.Add(3 * time.Minute),
		FailureReason: &rejectionReason,
	}); err != nil {
		t.Fatalf("record rejected catalog: %v", err)
	}
	assertGitTriggerDeliveryCount(t, database, 0)

	revisionBID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1603")
	nonmatching := successfulCatalogRefresh(commitB, createdAt.Add(4*time.Minute), revisionBID)
	nonmatching.ChangedPaths = []string{"docs/README.md"}
	nonmatching.Revision.Catalog = gitTriggeredCatalog()
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, nonmatching); err != nil {
		t.Fatalf("record non-matching catalog: %v", err)
	}
	assertGitTriggerDeliveryCount(t, database, 0)

	commitC := "cccccccccccccccccccccccccccccccccccccccc"
	revisionCID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1604")
	matching := successfulCatalogRefresh(commitC, createdAt.Add(5*time.Minute), revisionCID)
	matching.ChangedPaths = []string{"infrastructure/network/main.tf"}
	matching.Revision.Catalog = gitTriggeredCatalog()
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, matching); err != nil {
		t.Fatalf("record matching catalog: %v", err)
	}
	assertActiveCatalog(t, database, repositoryID, revisionCID, commitC)
	assertGitTriggerDeliveryCount(t, database, 1)
	oldest, err := database.GetEligibleGitTriggerDelivery(ctx, time.Now())
	if err != nil {
		t.Fatalf("get first pending delivery: %v", err)
	}
	wantOldestParameters := gitTriggerParameters("production")
	if !reflect.DeepEqual(oldest.Parameters, wantOldestParameters) {
		t.Errorf("stored delivery parameters = %#v, want %#v", oldest.Parameters, wantOldestParameters)
	}
	if oldest.ReviewRequired {
		t.Error("Git trigger without review unexpectedly requires review")
	}

	// Accept another matching head before dispatching the first delivery. The
	// older pending delivery is retained as superseded and only the latest
	// revision remains eligible for dispatch.
	commitD := "dddddddddddddddddddddddddddddddddddddddd"
	revisionDID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1605")
	later := successfulCatalogRefresh(commitD, createdAt.Add(7*time.Minute), revisionDID)
	later.ChangedPaths = []string{"infrastructure/network/outputs.tf"}
	later.Revision.Catalog = gitTriggeredCatalogWithEnvironment("staging")
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, later); err != nil {
		t.Fatalf("record later matching catalog: %v", err)
	}
	assertGitTriggerDeliveryCount(t, database, 2)
	assertGitTriggerDeliveryState(t, database, oldest.ID, gittrigger.StateSuperseded)
	pending, err := database.GetEligibleGitTriggerDelivery(ctx, time.Now())
	if err != nil {
		t.Fatalf("get latest delivery after later refresh: %v", err)
	}
	if pending.CatalogRevisionID != revisionDID {
		t.Errorf("pending revision = %s, want %s", pending.CatalogRevisionID, revisionDID)
	}
	wantLaterParameters := gitTriggerParameters("staging")
	if !reflect.DeepEqual(pending.Parameters, wantLaterParameters) {
		t.Errorf("pending parameters after refresh = %#v, want %#v", pending.Parameters, wantLaterParameters)
	}

	placements, err := placement.NewSet(map[string]placement.Config{
		"infrastructure": {
			ClusterName:  "colo",
			JobNamespace: "slipramp-runs",
		},
	})
	if err != nil {
		t.Fatalf("placement.NewSet() error = %v", err)
	}
	repositories := repository.NewService(database, repository.RefreshCredentials{})
	catalogs := catalog.NewService(database, placement.Set{}, gate.SourceSet{})
	runs := run.NewService(run.Dependencies{
		Creation:      database,
		History:       database,
		Assignments:   database,
		Cancellations: database,
		Reviews:       database,
		Observations:  database,
		Repositories:  repositories,
		Catalogs:      catalogs,
		Placements:    placements,
	})
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	dispatcher := gittrigger.NewDispatcher(database, runs, time.Second, logger)
	processed, err := dispatcher.ProcessNext(ctx)
	if err != nil || !processed {
		t.Fatalf("ProcessNext() = (%t, %v), want success", processed, err)
	}
	// Creation and delivery linkage commit together; a new dispatcher has no work.
	dispatcher = gittrigger.NewDispatcher(database, runs, time.Second, logger)
	if processed, err := dispatcher.ProcessNext(ctx); err != nil || processed {
		t.Fatalf("second ProcessNext() = (%t, %v), want no work", processed, err)
	}

	createdRuns, err := database.ListRuns(ctx, run.RunListFilter{RepositoryID: &repositoryID, Limit: 10})
	if err != nil {
		t.Fatalf("ListRuns() error = %v", err)
	}
	if len(createdRuns.Items) != 1 {
		t.Fatalf("created Runs = %d, want 1", len(createdRuns.Items))
	}
	createdRun := createdRuns.Items[0]
	if createdRun.CatalogRevisionID != revisionDID || createdRun.CommitSHA != commitD {
		t.Errorf("Run pin = (%s, %s), want (%s, %s)", createdRun.CatalogRevisionID, createdRun.CommitSHA, revisionDID, commitD)
	}
	if createdRun.CreatedBy != nil || createdRun.Source.Git == nil ||
		createdRun.Source.Git.TriggerName != "reconcile-on-change" {
		t.Errorf("Git-triggered Run source/actor = (%#v, %#v)", createdRun.Source, createdRun.CreatedBy)
	}
	if !reflect.DeepEqual(createdRun.Parameters, wantLaterParameters) {
		t.Errorf("Git-triggered Run parameters = %#v, want %#v", createdRun.Parameters, wantLaterParameters)
	}
	if createdRun.Review.State != run.ReviewStateNotRequired {
		t.Errorf("Git-triggered Run review = %#v, want not required", createdRun.Review)
	}
	if _, err := database.GetEligibleGitTriggerDelivery(ctx, time.Now()); !errors.Is(err, gittrigger.ErrNoEligibleDelivery) {
		t.Fatalf("get pending delivery after dispatch error = %v, want no pending delivery", err)
	}
	claimed, err := database.claimQueuedRunAt(ctx, "colo", testSchedulingCapacity(), uuid.Nil, createdAt.Add(8*time.Minute))
	if err != nil || claimed.ID != createdRun.ID {
		t.Fatalf("claim direct Git-triggered Run = (%#v, %v)", claimed, err)
	}
}

func TestGitTriggerLatestWinsBehindActiveRunIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	repositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1700")
	baseTime := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	_, err := database.CreateRepository(ctx, repository.Repository{
		ID:             repositoryID,
		Name:           "latest-wins",
		CloneURL:       "https://github.com/example/latest-wins.git",
		Branch:         "main",
		CommitIndexing: repository.CommitIndexingObservedHeads,
		CreatedAt:      baseTime,
	})
	if err != nil {
		t.Fatalf("CreateRepository() error = %v", err)
	}

	commitA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	initial := successfulCatalogRefresh(
		commitA,
		baseTime.Add(time.Minute),
		uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1701"),
	)
	initial.Revision.Catalog = gitTriggeredCatalog()
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, initial); err != nil {
		t.Fatalf("record initial catalog: %v", err)
	}

	runs, dispatcher := newGitTriggerTestServices(t, database)
	commitB := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	revisionBID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1702")
	refreshB := successfulCatalogRefresh(commitB, baseTime.Add(2*time.Minute), revisionBID)
	refreshB.ChangedPaths = []string{"infrastructure/network/main.tf"}
	refreshB.Revision.Catalog = gitTriggeredCatalog()
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, refreshB); err != nil {
		t.Fatalf("record revision B: %v", err)
	}
	if processed, err := dispatcher.ProcessNext(ctx); err != nil || !processed {
		t.Fatalf("dispatch revision B = (%t, %v), want success", processed, err)
	}

	listed, err := database.ListRuns(ctx, run.RunListFilter{RepositoryID: &repositoryID, Limit: 10})
	if err != nil || len(listed.Items) != 1 {
		t.Fatalf("list revision B Run = (%d, %v), want one Run", len(listed.Items), err)
	}
	runB := listed.Items[0]
	assignedAt := baseTime.Add(3 * time.Minute)
	if _, err := database.claimQueuedRunAt(ctx, "colo", testSchedulingCapacity(), uuid.Nil, assignedAt); err != nil {
		t.Fatalf("claim revision B Run: %v", err)
	}
	jobUID := "62c9e83f-408e-4d2f-b0f4-c28a300f4c90"
	if err := database.ApplyRunObservation(
		ctx,
		run.Observation{
			ExecutionID: runB.ExecutionID, ClusterName: "colo", Phase: run.PhasePreparing,
			JobUID: &jobUID, ObservedAt: baseTime.Add(4 * time.Minute),
		},
	); err != nil {
		t.Fatalf("prepare revision B Run: %v", err)
	}
	if err := database.ApplyRunObservation(
		ctx,
		run.Observation{
			ExecutionID: runB.ExecutionID, ClusterName: "colo", Phase: run.PhaseRunning,
			JobUID: &jobUID, ObservedAt: baseTime.Add(5 * time.Minute),
		},
	); err != nil {
		t.Fatalf("start revision B Run: %v", err)
	}

	commitC := "cccccccccccccccccccccccccccccccccccccccc"
	revisionCID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1703")
	refreshC := successfulCatalogRefresh(commitC, baseTime.Add(6*time.Minute), revisionCID)
	refreshC.ChangedPaths = []string{"infrastructure/network/main.tf"}
	refreshC.Revision.Catalog = gitTriggeredCatalog()
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, refreshC); err != nil {
		t.Fatalf("record revision C: %v", err)
	}
	if processed, err := dispatcher.ProcessNext(ctx); err != nil || !processed {
		t.Fatalf("dispatch revision C = (%t, %v), want success", processed, err)
	}

	listed, err = database.ListRuns(ctx, run.RunListFilter{RepositoryID: &repositoryID, Limit: 10})
	if err != nil || len(listed.Items) != 2 {
		t.Fatalf("list revisions B and C Runs = (%d, %v), want two Runs", len(listed.Items), err)
	}
	runC := listed.Items[0]
	if runC.CommitSHA != commitC || runC.Phase != run.PhaseQueued {
		t.Fatalf("revision C Run = %#v", runC)
	}

	commitD := "dddddddddddddddddddddddddddddddddddddddd"
	revisionDID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1704")
	refreshD := successfulCatalogRefresh(commitD, baseTime.Add(7*time.Minute), revisionDID)
	refreshD.ChangedPaths = []string{"infrastructure/network/outputs.tf"}
	refreshD.Revision.Catalog = gitTriggeredCatalogWithEnvironment("staging")
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, refreshD); err != nil {
		t.Fatalf("record revision D: %v", err)
	}

	preservedB, err := runs.GetRun(ctx, runB.ID)
	if err != nil {
		t.Fatalf("get active revision B Run: %v", err)
	}
	if preservedB.Phase != run.PhaseRunning || preservedB.Outcome != nil {
		t.Errorf("active revision B Run after revision D = %#v", preservedB)
	}
	supersededC, err := runs.GetRun(ctx, runC.ID)
	if err != nil {
		t.Fatalf("get superseded revision C Run: %v", err)
	}
	if supersededC.Phase != run.PhaseFinished ||
		supersededC.Outcome == nil || *supersededC.Outcome != run.OutcomeCanceled ||
		supersededC.OutcomeReason == nil ||
		*supersededC.OutcomeReason != run.ReasonSupersededByGitChange {
		t.Errorf("superseded revision C Run = %#v", supersededC)
	}

	pendingD, err := database.GetEligibleGitTriggerDelivery(ctx, time.Now())
	if err != nil {
		t.Fatalf("get revision D delivery: %v", err)
	}
	if pendingD.CatalogRevisionID != revisionDID {
		t.Errorf("pending revision = %s, want %s", pendingD.CatalogRevisionID, revisionDID)
	}
	if processed, err := dispatcher.ProcessNext(ctx); err != nil || !processed {
		t.Fatalf("dispatch revision D = (%t, %v), want success", processed, err)
	}
	if _, err := database.claimQueuedRunAt(ctx, "colo", testSchedulingCapacity(), uuid.Nil, baseTime.Add(8*time.Minute)); !errors.Is(err, run.ErrNoRunAssignment) {
		t.Fatalf("claim while revision B is active error = %v, want no assignment", err)
	}

	succeeded := run.OutcomeSucceeded
	completedReason := "Completed"
	if err := database.ApplyRunObservation(
		ctx,
		run.Observation{
			ExecutionID: runB.ExecutionID, ClusterName: "colo", Phase: run.PhaseFinished,
			Outcome: &succeeded, JobUID: &jobUID, Reason: &completedReason,
			ObservedAt: baseTime.Add(9 * time.Minute),
		},
	); err != nil {
		t.Fatalf("finish revision B Run: %v", err)
	}
	claimedD, err := database.claimQueuedRunAt(ctx, "colo", testSchedulingCapacity(), uuid.Nil, baseTime.Add(10*time.Minute))
	if err != nil {
		t.Fatalf("claim revision D Run: %v", err)
	}
	if claimedD.CommitSHA != commitD || claimedD.Phase != run.PhaseAssigned {
		t.Errorf("claimed latest Run = %#v", claimedD)
	}
}

func TestGitTriggerTargetRemovalCancelsQueuedRunIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	repositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1750")
	baseTime := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	_, err := database.CreateRepository(ctx, repository.Repository{
		ID: repositoryID, Name: "target-removal", CloneURL: "https://github.com/example/target-removal.git",
		Branch: "main", CommitIndexing: repository.CommitIndexingObservedHeads, CreatedAt: baseTime,
	})
	if err != nil {
		t.Fatalf("CreateRepository() error = %v", err)
	}

	initial := successfulCatalogRefresh(
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		baseTime.Add(time.Minute),
		uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1751"),
	)
	initial.Revision.Catalog = gitTriggeredCatalog()
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, initial); err != nil {
		t.Fatalf("record initial catalog: %v", err)
	}

	changed := successfulCatalogRefresh(
		"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		baseTime.Add(2*time.Minute),
		uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1752"),
	)
	changed.ChangedPaths = []string{"infrastructure/network/main.tf"}
	changed.Revision.Catalog = gitTriggeredCatalog()
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, changed); err != nil {
		t.Fatalf("record changed catalog: %v", err)
	}

	runs, dispatcher := newGitTriggerTestServices(t, database)
	if processed, err := dispatcher.ProcessNext(ctx); err != nil || !processed {
		t.Fatalf("dispatch changed catalog = (%t, %v), want success", processed, err)
	}
	listed, err := runs.ListRuns(ctx, run.RunListFilter{RepositoryID: &repositoryID, Limit: 10})
	if err != nil || len(listed.Items) != 1 {
		t.Fatalf("list queued Git Run = (%d, %v), want one Run", len(listed.Items), err)
	}

	removed := successfulCatalogRefresh(
		"cccccccccccccccccccccccccccccccccccccccc",
		baseTime.Add(3*time.Minute),
		uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1753"),
	)
	removed.ChangedPaths = []string{".slipramp/catalog.yaml"}
	removed.Revision.Catalog = gitTriggeredCatalog()
	removed.Revision.Catalog.Targets = nil
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, removed); err != nil {
		t.Fatalf("record target removal: %v", err)
	}

	stored, err := runs.GetRun(ctx, listed.Items[0].ID)
	if err != nil {
		t.Fatalf("get queued Git Run after target removal: %v", err)
	}
	if stored.Phase != run.PhaseFinished || stored.Outcome == nil ||
		*stored.Outcome != run.OutcomeCanceled || stored.OutcomeReason == nil ||
		*stored.OutcomeReason != run.ReasonSupersededByGitChange {
		t.Errorf("Git Run after target removal = %#v", stored)
	}
	if _, err := database.claimQueuedRunAt(ctx, "colo", testSchedulingCapacity(), uuid.Nil, baseTime.Add(4*time.Minute)); !errors.Is(err, run.ErrNoRunAssignment) {
		t.Fatalf("claim after target removal error = %v, want no assignment", err)
	}
}

func TestGitRefreshCoalescesWorkAcrossChangedTargetsIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	at := time.Now().UTC().Truncate(time.Second)
	repositoryID := uuid.New()
	_, err := database.CreateRepository(ctx, repository.Repository{
		ID: repositoryID, Name: "infra", CloneURL: "https://example.com/infra.git",
		Branch: "main", CommitIndexing: repository.CommitIndexingObservedHeads, CreatedAt: at,
	})
	if err != nil {
		t.Fatal(err)
	}
	targets := []string{"network", "storage", "metrics"}
	refresh := func(sha string, names, changedPaths []string) {
		t.Helper()
		at = at.Add(time.Minute)
		result := successfulCatalogRefresh(sha, at, uuid.New())
		contents := gitTriggeredCatalog()
		template := contents.Targets[0]
		action := template.Spec.Actions["sync"]
		secondTrigger := action.Triggers[0]
		secondTrigger.Name = "second"
		action.Triggers = append(action.Triggers, secondTrigger)
		template.Spec.Actions["sync"] = action
		contents.Targets = nil
		for i, name := range names {
			target := template
			target.Metadata.Name = name
			target.Source.Document = i + 2
			target.Spec.Watch = []string{name + "/**"}
			contents.Targets = append(contents.Targets, target)
		}
		result.Revision.Catalog = contents
		result.ChangedPaths = changedPaths
		if err := database.RecordRepositoryRefresh(ctx, repositoryID, result); err != nil {
			t.Fatal(err)
		}
	}
	refresh(strings.Repeat("a", 40), targets, nil)
	commitB := strings.Repeat("b", 40)
	refresh(commitB, targets, []string{"network/main.tf", "storage/main.tf", "metrics/main.tf"})

	queuedRuns := make(map[string]uuid.UUID)
	pendingDeliveries := make(map[string]uuid.UUID)
	for range 2 * len(targets) {
		delivery, err := database.GetEligibleGitTriggerDelivery(ctx, at)
		if err != nil {
			t.Fatal(err)
		}
		if delivery.TriggerName == "second" {
			recordGitDeliveryFailure(t, database, delivery.ID, at, run.ErrPlacementNotFound)
			pendingDeliveries[delivery.TargetName] = delivery.ID
			continue
		}
		queued := queuedGitTestRun(uuid.New(), delivery, commitB, at)
		if _, err := database.CreateRun(ctx, queued, nil); err != nil {
			t.Fatal(err)
		}
		queuedRuns[delivery.TargetName] = queued.ID
	}

	refresh(strings.Repeat("c", 40), []string{"network", "metrics"}, []string{"network/main.tf"})
	for _, name := range targets {
		stored, err := database.GetRun(ctx, queuedRuns[name])
		if err != nil {
			t.Fatal(err)
		}
		if name == "metrics" {
			assertGitTriggerDeliveryState(t, database, pendingDeliveries[name], gittrigger.StatePendingRetry)
			if stored.Phase != run.PhaseQueued {
				t.Errorf("unaffected Target's Run phase = %s, want queued", stored.Phase)
			}
			continue
		}
		assertGitTriggerDeliveryState(t, database, pendingDeliveries[name], gittrigger.StateSuperseded)
		if stored.OutcomeReason == nil || *stored.OutcomeReason != run.ReasonSupersededByGitChange {
			t.Errorf("%s Run after refresh = %#v, want superseded", name, stored)
		}
	}
}

func TestGitRefreshPreservesNonGitRunsAndFIFOIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	repositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1800")
	revisionAID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1801")
	baseTime := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	_, err := database.CreateRepository(ctx, repository.Repository{
		ID: repositoryID, Name: "fifo", CloneURL: "https://github.com/example/fifo.git",
		Branch: "main", CommitIndexing: repository.CommitIndexingObservedHeads, CreatedAt: baseTime,
	})
	if err != nil {
		t.Fatalf("CreateRepository() error = %v", err)
	}
	commitA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	initial := successfulCatalogRefresh(commitA, baseTime.Add(time.Minute), revisionAID)
	initial.Revision.Catalog = gitTriggeredCatalog()
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, initial); err != nil {
		t.Fatalf("record initial catalog: %v", err)
	}

	manual := queuedTestRun(
		uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1802"),
		activeTargetID(t, database, repositoryID, "network"),
		repositoryID,
		revisionAID,
		commitA,
		run.SourceTypeManual,
		baseTime.Add(2*time.Minute),
		"a",
	)
	apiRun := queuedTestRun(
		uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1803"),
		activeTargetID(t, database, repositoryID, "network"),
		repositoryID,
		revisionAID,
		commitA,
		run.SourceTypeAPI,
		baseTime.Add(3*time.Minute),
		"b",
	)
	mcpRun := queuedTestRun(
		uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1805"),
		manual.TargetID,
		repositoryID,
		revisionAID,
		commitA,
		run.SourceTypeMCP,
		baseTime.Add(3*time.Minute+10*time.Second),
		"c",
	)
	scheduleRun := queuedTestRun(
		uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1806"),
		manual.TargetID,
		repositoryID,
		revisionAID,
		commitA,
		run.SourceTypeSchedule,
		baseTime.Add(3*time.Minute+20*time.Second),
		"d",
	)
	scheduledAt := baseTime.Add(3 * time.Minute).Truncate(time.Minute)
	scheduleRun.Source.Schedule = &run.ScheduleRunSource{
		TriggerName: "nightly",
		ScheduledAt: scheduledAt,
	}
	scheduleKey := run.ScheduleOccurrenceIdempotencyKey(
		scheduleRun.TargetID,
		scheduleRun.ActionName,
		scheduleRun.Source.Schedule.TriggerName,
		scheduledAt,
	)
	scheduleRun.IdempotencyKey = &scheduleKey
	promotionRunID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1807")
	promotionID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1808")
	if _, err := database.CreateRun(ctx, manual, nil); err != nil {
		t.Fatalf("create manual Run: %v", err)
	}
	if _, err := database.CreateRun(ctx, apiRun, nil); err != nil {
		t.Fatalf("create API Run: %v", err)
	}
	if _, err := database.CreateRun(ctx, mcpRun, nil); err != nil {
		t.Fatalf("create MCP Run: %v", err)
	}
	if _, err := database.CreateRun(ctx, scheduleRun, nil); err != nil {
		t.Fatalf("create schedule Run: %v", err)
	}
	if _, err := database.pool.Exec(ctx, `
		WITH created AS (
			INSERT INTO runs (
				id, phase, target_id, repository_id, catalog_revision_id, commit_sha,
				target_name, action_name, parameters, placement_name, cluster_name,
				source, idempotency_key, request_digest, snapshot, review_state, created_at
			)
			SELECT
				$1, 'queued', target_id, repository_id, catalog_revision_id, commit_sha,
				target_name, action_name, parameters, placement_name, cluster_name,
				jsonb_build_object(
					'type', 'promotion',
					'promotion', jsonb_build_object('promotionId', $2::text)
				),
				$2::text, $3, snapshot, 'not-required', $4
			FROM runs
			WHERE id = $5
			RETURNING id, phase, created_at
		)
		INSERT INTO run_executions (id, run_id, kind, phase, created_at)
		SELECT id, id, 'command', phase, created_at FROM created`,
		promotionRunID,
		promotionID,
		strings.Repeat("e", 64),
		baseTime.Add(3*time.Minute+30*time.Second),
		apiRun.ID,
	); err != nil {
		t.Fatalf("create Promotion Run fixture: %v", err)
	}

	refreshB := successfulCatalogRefresh(
		"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		baseTime.Add(4*time.Minute),
		uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1804"),
	)
	refreshB.ChangedPaths = []string{"infrastructure/network/main.tf"}
	refreshB.Revision.Catalog = gitTriggeredCatalog()
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, refreshB); err != nil {
		t.Fatalf("record changed catalog: %v", err)
	}
	nonGitRuns := []run.Run{manual, apiRun, mcpRun, scheduleRun, {
		ID: promotionRunID, Source: run.Source{Type: run.SourceTypePromotion},
	}}
	for _, record := range nonGitRuns {
		stored, err := database.GetRun(ctx, record.ID)
		if err != nil {
			t.Fatalf("get %s Run: %v", record.Source.Type, err)
		}
		if stored.Phase != run.PhaseQueued || stored.Outcome != nil {
			t.Errorf("%s Run after Git refresh = %#v", record.Source.Type, stored)
		}
	}

	claimedManual, err := database.claimQueuedRunAt(ctx, "colo", testSchedulingCapacity(), uuid.Nil, baseTime.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("claim manual Run: %v", err)
	}
	if claimedManual.ID != manual.ID {
		t.Errorf("first FIFO Run = %s, want manual %s", claimedManual.ID, manual.ID)
	}
	succeeded := run.OutcomeSucceeded
	if err := database.ApplyRunObservation(
		ctx,
		run.Observation{
			ExecutionID: claimedManual.ExecutionID, ClusterName: "colo", Phase: run.PhaseFinished,
			Outcome: &succeeded, ObservedAt: baseTime.Add(6 * time.Minute),
		},
	); err != nil {
		t.Fatalf("finish manual Run: %v", err)
	}
	claimedAPI, err := database.claimQueuedRunAt(ctx, "colo", testSchedulingCapacity(), uuid.Nil, baseTime.Add(7*time.Minute))
	if err != nil {
		t.Fatalf("claim API Run: %v", err)
	}
	if claimedAPI.ID != apiRun.ID {
		t.Errorf("second FIFO Run = %s, want API %s", claimedAPI.ID, apiRun.ID)
	}
}

func TestGitRunCreationRejectsRefreshRaceAtDatabaseBoundaryIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	repositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1900")
	revisionAID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1901")
	revisionBID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1902")
	baseTime := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	_, err := database.CreateRepository(ctx, repository.Repository{
		ID: repositoryID, Name: "dispatch-race", CloneURL: "https://github.com/example/race.git",
		Branch: "main", CommitIndexing: repository.CommitIndexingObservedHeads, CreatedAt: baseTime,
	})
	if err != nil {
		t.Fatalf("CreateRepository() error = %v", err)
	}
	initial := successfulCatalogRefresh(
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		baseTime.Add(time.Minute),
		revisionAID,
	)
	initial.Revision.Catalog = gitTriggeredCatalog()
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, initial); err != nil {
		t.Fatalf("record initial catalog: %v", err)
	}
	commitB := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	refreshB := successfulCatalogRefresh(commitB, baseTime.Add(2*time.Minute), revisionBID)
	refreshB.ChangedPaths = []string{"infrastructure/network/main.tf"}
	refreshB.Revision.Catalog = gitTriggeredCatalog()
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, refreshB); err != nil {
		t.Fatalf("record revision B: %v", err)
	}
	delivery, err := database.GetEligibleGitTriggerDelivery(ctx, time.Now())
	if err != nil {
		t.Fatalf("capture revision B delivery: %v", err)
	}

	refreshTransaction, err := database.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin simulated refresh transaction: %v", err)
	}
	defer func() { _ = refreshTransaction.Rollback(context.WithoutCancel(ctx)) }()
	var lockedRepositoryID uuid.UUID
	if err := refreshTransaction.QueryRow(
		ctx,
		`SELECT id FROM repositories WHERE id = $1 FOR UPDATE`,
		repositoryID,
	).Scan(&lockedRepositoryID); err != nil {
		t.Fatalf("lock repository for simulated refresh: %v", err)
	}
	commitC := "cccccccccccccccccccccccccccccccccccccccc"
	if _, err := refreshTransaction.Exec(
		ctx,
		`UPDATE targets SET desired_commit_sha = $1, updated_at = $2
         WHERE repository_id = $3 AND name = 'network'`,
		commitC,
		baseTime.Add(3*time.Minute),
		repositoryID,
	); err != nil {
		t.Fatalf("advance desired commit in simulated refresh: %v", err)
	}

	result := make(chan error, 1)
	go func() {
		_, createErr := database.CreateRun(ctx, queuedGitTestRun(
			uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1903"),
			delivery,
			commitB,
			baseTime.Add(3*time.Minute),
		), nil)
		result <- createErr
	}()
	if err := refreshTransaction.Commit(ctx); err != nil {
		t.Fatalf("commit simulated refresh: %v", err)
	}
	if err := <-result; !errors.Is(err, run.ErrGitRunSuperseded) {
		t.Fatalf("stale Git Run creation error = %v, want Git Run superseded", err)
	}
	assertGitTriggerDeliveryState(t, database, delivery.ID, gittrigger.StateSuperseded)
	assertRunCount(t, database, 0)
}

func TestGitTriggerDeliveryWithoutParametersIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	repositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1650")
	createdAt := time.Date(2026, time.October, 20, 12, 0, 0, 0, time.UTC)
	_, err := database.CreateRepository(ctx, repository.Repository{
		ID:             repositoryID,
		Name:           "parameterless-git-trigger",
		CloneURL:       "https://github.com/example/parameterless-git-trigger.git",
		Branch:         "main",
		CommitIndexing: repository.CommitIndexingObservedHeads,
		CreatedAt:      createdAt,
	})
	if err != nil {
		t.Fatalf("CreateRepository() error = %v", err)
	}

	parameterlessCatalog := gitTriggeredCatalog()
	action := parameterlessCatalog.Targets[0].Spec.Actions["sync"]
	action.Parameters = nil
	action.Triggers[0].Parameters = nil
	parameterlessCatalog.Targets[0].Spec.Actions["sync"] = action

	initial := successfulCatalogRefresh(
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		createdAt.Add(time.Minute),
		uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1651"),
	)
	initial.Revision.Catalog = parameterlessCatalog
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, initial); err != nil {
		t.Fatalf("record initial catalog: %v", err)
	}

	matching := successfulCatalogRefresh(
		"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		createdAt.Add(2*time.Minute),
		uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1652"),
	)
	matching.ChangedPaths = []string{"infrastructure/network/main.tf"}
	matching.Revision.Catalog = parameterlessCatalog
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, matching); err != nil {
		t.Fatalf("record matching catalog: %v", err)
	}

	delivery, err := database.GetEligibleGitTriggerDelivery(ctx, time.Now())
	if err != nil {
		t.Fatalf("GetEligibleGitTriggerDelivery() error = %v", err)
	}
	if delivery.Parameters == nil || len(delivery.Parameters) != 0 {
		t.Fatalf("delivery parameters = %#v, want empty object", delivery.Parameters)
	}
}

func gitTriggeredCatalog() catalog.Catalog {
	return gitTriggeredCatalogWithEnvironment("production")
}

func gitTriggeredCatalogWithEnvironment(environment string) catalog.Catalog {
	return catalog.Catalog{
		Runtimes: []catalog.Runtime{{
			APIVersion: catalog.APIVersion,
			Kind:       catalog.RuntimeKind,
			Metadata:   catalog.Metadata{Name: "shell"},
			Spec:       catalog.RuntimeSpec{Image: "alpine:3.22"},
			Source:     catalog.Source{Path: ".slipramp/catalog.yaml", Document: 1},
		}},
		Targets: []catalog.Target{{
			APIVersion: catalog.APIVersion,
			Kind:       catalog.TargetKind,
			Metadata:   catalog.Metadata{Name: "network"},
			Spec: catalog.TargetSpec{
				Watch:     []string{"infrastructure/network/**"},
				Runtime:   "shell",
				Placement: "infrastructure",
				Actions: map[string]catalog.Action{
					"sync": {
						Intent:  "reconcile",
						Command: []string{"./sync.sh"},
						Parameters: map[string]catalog.Parameter{
							"message": {
								Type:     catalog.ParameterTypeString,
								Argument: &catalog.ParameterArgument{Name: "--message"},
							},
							"auto-approve": {
								Type:     catalog.ParameterTypeBoolean,
								Argument: &catalog.ParameterArgument{Name: "--auto-approve"},
							},
							"retries": {
								Type:     catalog.ParameterTypeNumber,
								Argument: &catalog.ParameterArgument{Name: "--retries"},
							},
							"environment": {
								Type:     catalog.ParameterTypeEnum,
								Required: true,
								Values:   []string{"staging", "production"},
								Argument: &catalog.ParameterArgument{Name: "--environment"},
							},
						},
						Triggers: []catalog.Trigger{{
							Name:       "reconcile-on-change",
							Git:        &catalog.GitTrigger{},
							Parameters: gitTriggerCatalogParameters(environment),
						}},
					},
				},
			},
			Source: catalog.Source{Path: ".slipramp/catalog.yaml", Document: 2},
		}},
	}
}

func gitTriggerParameters(environment string) map[string]any {
	return map[string]any{
		"message":      "reconcile",
		"auto-approve": true,
		"retries":      float64(3),
		"environment":  environment,
	}
}

func gitTriggerCatalogParameters(environment string) map[string]any {
	parameters := gitTriggerParameters(environment)
	parameters["retries"] = 3

	return parameters
}

func newGitTriggerTestServices(
	t *testing.T,
	database *Database,
) (*run.Service, *gittrigger.Dispatcher) {
	return newGitTriggerTestServicesWithNotifications(t, database, nil)
}

func newGitTriggerTestServicesWithNotifications(
	t *testing.T,
	database *Database,
	notifications run.CreationNotifications,
) (*run.Service, *gittrigger.Dispatcher) {
	t.Helper()

	placements, err := placement.NewSet(map[string]placement.Config{
		"infrastructure": {
			ClusterName:  "colo",
			JobNamespace: "slipramp-runs",
		},
	})
	if err != nil {
		t.Fatalf("placement.NewSet() error = %v", err)
	}
	repositories := repository.NewService(database, repository.RefreshCredentials{})
	catalogs := catalog.NewService(database, placement.Set{}, gate.SourceSet{})
	runs := run.NewService(run.Dependencies{
		Creation:      database,
		History:       database,
		Assignments:   database,
		Cancellations: database,
		Reviews:       database,
		Observations:  database,
		Repositories:  repositories,
		Catalogs:      catalogs,
		Placements:    placements,
		Notifications: notifications,
	})
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	return runs, gittrigger.NewDispatcher(database, runs, time.Second, logger)
}

func queuedTestRun(
	id uuid.UUID,
	targetID uuid.UUID,
	repositoryID uuid.UUID,
	revisionID uuid.UUID,
	commitSHA string,
	sourceType run.SourceType,
	createdAt time.Time,
	digestCharacter string,
) run.Run {
	return run.Run{
		ID:                id,
		Phase:             run.PhaseQueued,
		Review:            run.Review{State: run.ReviewStateNotRequired},
		TargetID:          targetID,
		RepositoryID:      repositoryID,
		CatalogRevisionID: revisionID,
		CommitSHA:         commitSHA,
		TargetName:        "network",
		ActionName:        "sync",
		Parameters:        map[string]any{},
		PlacementName:     "infrastructure",
		ClusterName:       "colo",
		Source:            run.Source{Type: sourceType},
		RequestDigest:     strings.Repeat(digestCharacter, 64),
		Snapshot:          run.Snapshot{Action: catalog.EffectiveAction{Name: "sync", Intent: "reconcile"}},
		CreatedAt:         createdAt,
	}
}

func queuedGitTestRun(
	id uuid.UUID,
	delivery gittrigger.Delivery,
	commitSHA string,
	createdAt time.Time,
) run.Run {
	idempotencyKey := delivery.ID.String()
	reviewState := run.ReviewStateNotRequired
	if delivery.ReviewRequired {
		reviewState = run.ReviewStatePending
	}

	return run.Run{
		ID:                id,
		Phase:             run.PhaseQueued,
		Review:            run.Review{State: reviewState},
		TargetID:          delivery.TargetID,
		RepositoryID:      delivery.RepositoryID,
		CatalogRevisionID: delivery.CatalogRevisionID,
		CommitSHA:         commitSHA,
		TargetName:        delivery.TargetName,
		ActionName:        delivery.ActionName,
		Parameters:        delivery.Parameters,
		PlacementName:     "infrastructure",
		ClusterName:       "colo",
		Source: run.Source{
			Type: run.SourceTypeGit,
			Git: &run.GitRunSource{
				TriggerName: delivery.TriggerName,
				DeliveryID:  delivery.ID,
			},
		},
		IdempotencyKey: &idempotencyKey,
		RequestDigest:  strings.Repeat("c", 64),
		Snapshot:       run.Snapshot{Action: catalog.EffectiveAction{Name: delivery.ActionName, Intent: "reconcile"}},
		CreatedAt:      createdAt,
	}
}

func assertGitTriggerDeliveryCount(t *testing.T, database *Database, want int) {
	t.Helper()

	var count int
	if err := database.pool.QueryRow(t.Context(), `SELECT count(*) FROM git_trigger_deliveries`).Scan(&count); err != nil {
		t.Fatalf("count Git-trigger deliveries: %v", err)
	}
	if count != want {
		t.Errorf("Git-trigger delivery count = %d, want %d", count, want)
	}
}

func assertGitTriggerDeliveryState(
	t *testing.T,
	database *Database,
	deliveryID uuid.UUID,
	want gittrigger.State,
) {
	t.Helper()

	row, err := database.queries.GetGitTriggerDelivery(t.Context(), databaseUUID(deliveryID))
	if err != nil {
		t.Fatalf("load Git-trigger delivery state: %v", err)
	}
	delivery, err := gitTriggerDeliveryFromRow(row)
	if err != nil {
		t.Fatalf("map Git-trigger delivery state: %v", err)
	}
	at := delivery.Lifecycle.NextAttemptAt
	if want == gittrigger.StatePendingRetry {
		at = at.Add(-time.Nanosecond)
	}
	got, err := delivery.State(at)
	if err != nil || got != want {
		t.Errorf("Git-trigger delivery state = (%s, %v), want (%s, nil)", got, err, want)
	}
}
