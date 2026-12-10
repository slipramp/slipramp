package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/productidentity"
	"github.com/slipramp/slipramp/internal/repository"
	"github.com/slipramp/slipramp/internal/run"
)

func TestRunPersistenceIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	repositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1200")
	revisionID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1201")
	runID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1202")
	createdAt := time.Date(2026, time.October, 16, 12, 0, 0, 0, time.UTC)
	_, err := database.CreateRepository(ctx, repository.Repository{
		Name:           "infrastructure",
		CloneURL:       "https://github.com/example/infrastructure.git",
		Branch:         "main",
		CommitIndexing: repository.CommitIndexingObservedHeads,
		ID:             repositoryID,
		CreatedAt:      createdAt,
	})
	if err != nil {
		t.Fatalf("CreateRepository() error = %v", err)
	}

	refresh := successfulCatalogRefresh(
		"0123456789abcdef0123456789abcdef01234567",
		createdAt.Add(time.Minute),
		revisionID,
	)
	refresh.Revision.Catalog = persistedCatalog("1.14.3")
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, refresh); err != nil {
		t.Fatalf("record catalog refresh: %v", err)
	}
	newerRevisionID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1299")
	newerRefresh := successfulCatalogRefresh(
		"89abcdef0123456789abcdef0123456789abcdef",
		createdAt.Add(2*time.Minute),
		newerRevisionID,
	)
	newerRefresh.Revision.Catalog = persistedCatalog("1.14.3")
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, newerRefresh); err != nil {
		t.Fatalf("record newer catalog refresh: %v", err)
	}
	if catalogSnapshotID(t, database, revisionID) != catalogSnapshotID(t, database, newerRevisionID) {
		t.Error("identical catalog revisions did not share a snapshot")
	}

	idempotencyKey := "manual-network-preview"
	record := run.Run{
		ID:                runID,
		Phase:             run.PhaseQueued,
		Review:            run.Review{State: run.ReviewStateNotRequired},
		TargetID:          activeTargetID(t, database, repositoryID, "network"),
		RepositoryID:      repositoryID,
		CatalogRevisionID: revisionID,
		CommitSHA:         refresh.Commit.SHA,
		TargetName:        "network",
		ActionName:        "preview",
		Parameters:        map[string]any{"refresh": true},
		PlacementName:     "infrastructure",
		ClusterName:       "colo",
		Source:            run.Source{Type: run.SourceTypeManual},
		IdempotencyKey:    &idempotencyKey,
		RequestDigest:     strings.Repeat("a", 64),
		Snapshot: run.Snapshot{
			Repository: run.RepositorySnapshot{
				Name:     "infrastructure",
				CloneURL: "https://github.com/example/infrastructure.git",
				Branch:   "main",
			},
			Target:  refresh.Revision.Catalog.Targets[0],
			Action:  catalog.EffectiveAction{Name: "preview", Intent: "preview"},
			Runtime: refresh.Revision.Catalog.Runtimes[0],
			Placement: run.PlacementSnapshot{
				Name:         "infrastructure",
				ClusterName:  "colo",
				JobNamespace: "slipramp-jobs",
			},
		},
		CreatedAt: createdAt.Add(3 * time.Minute),
	}

	created, err := database.CreateRun(ctx, record, nil)
	if err != nil {
		t.Fatalf("CreateRun() error = %v", err)
	}
	if created.ID != record.ID || created.Phase != run.PhaseQueued ||
		created.CatalogRevisionID != revisionID ||
		created.CommitSHA != refresh.Commit.SHA ||
		created.Parameters["refresh"] != true ||
		created.Snapshot.Action.Intent != catalog.ActionIntentPreview ||
		created.Snapshot.Repository.CloneURL != record.Snapshot.Repository.CloneURL {
		t.Errorf("created Run = %#v", created)
	}

	for _, invalid := range []string{`{}`, `{"action":{"Intent":null}}`, `{"action":{"Intent":"unknown"}}`} {
		_, err := database.pool.Exec(ctx, "UPDATE runs SET snapshot = $1 WHERE id = $2", invalid, runID)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.ConstraintName != "runs_assignable_action_intent" {
			t.Fatalf("queued Run accepted invalid intent or failed another constraint: %v", err)
		}
	}

	retry := record
	retry.ID = uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1203")
	retried, err := database.CreateRun(ctx, retry, nil)
	if err != nil {
		t.Fatalf("idempotent CreateRun() error = %v", err)
	}
	if retried.ID != runID {
		t.Errorf("idempotent Run ID = %s, want %s", retried.ID, runID)
	}
	assertRunCount(t, database, 1)

	conflict := retry
	conflict.RequestDigest = strings.Repeat("b", 64)
	_, err = database.CreateRun(ctx, conflict, nil)
	if !errors.Is(err, run.ErrIdempotencyConflict) {
		t.Errorf("conflicting CreateRun() error = %v", err)
	}
	assertRunCount(t, database, 1)

	second := record
	second.ID = uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1204")
	second.IdempotencyKey = nil
	second.RequestDigest = strings.Repeat("c", 64)
	second.CommitSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	second.CreatedAt = record.CreatedAt.Add(time.Minute)
	rerunMode := run.RerunModeLatest
	second.RerunOfRunID = &record.ID
	second.RerunMode = &rerunMode
	createdSecond, err := database.CreateRun(ctx, second, nil)
	if err != nil {
		t.Fatalf("create second Run: %v", err)
	}
	if createdSecond.RerunOfRunID == nil || *createdSecond.RerunOfRunID != record.ID ||
		createdSecond.RerunMode == nil || *createdSecond.RerunMode != run.RerunModeLatest {
		t.Errorf("rerun provenance = (%v, %v)", createdSecond.RerunOfRunID, createdSecond.RerunMode)
	}

	listed, err := database.ListRuns(ctx, run.RunListFilter{Limit: 10})
	if err != nil {
		t.Fatalf("ListRuns() error = %v", err)
	}
	if len(listed.Items) != 2 || listed.Items[0].ID != second.ID || listed.Items[1].ID != record.ID ||
		listed.Total != 2 {
		t.Errorf("ListRuns() = %#v, want second then first", listed)
	}

	repositoryFilter := repositoryID
	targetFilter := record.TargetID
	listed, err = database.ListRuns(
		ctx,
		run.RunListFilter{
			RepositoryID: &repositoryFilter,
			TargetID:     &targetFilter,
			Phase:        run.PhaseQueued,
			Limit:        1,
			Offset:       1,
		},
	)
	if err != nil {
		t.Fatalf("filtered ListRuns() error = %v", err)
	}
	if len(listed.Items) != 1 || listed.Items[0].ID != record.ID || listed.Total != 2 {
		t.Errorf("filtered ListRuns() = %#v, want first Run on second page", listed)
	}

	listed, err = database.ListRuns(
		ctx,
		run.RunListFilter{
			RepositoryID: &repositoryFilter,
			CommitSHA:    second.CommitSHA,
			Limit:        10,
		},
	)
	if err != nil {
		t.Fatalf("commit-filtered ListRuns() error = %v", err)
	}
	if len(listed.Items) != 1 || listed.Items[0].ID != second.ID || listed.Total != 1 {
		t.Errorf("commit-filtered ListRuns() = %#v, want second Run", listed)
	}

	listed, err = database.ListRuns(ctx, run.RunListFilter{ClusterName: "other", Limit: 10})
	if err != nil {
		t.Fatalf("cluster-filtered ListRuns() error = %v", err)
	}
	if len(listed.Items) != 0 || listed.Total != 0 {
		t.Errorf("cluster-filtered ListRuns() = %#v, want no Runs", listed)
	}

	listed, err = database.ListRuns(ctx, run.RunListFilter{PlacementName: "other", Limit: 10})
	if err != nil {
		t.Fatalf("placement-filtered ListRuns() error = %v", err)
	}
	if len(listed.Items) != 0 || listed.Total != 0 {
		t.Errorf("placement-filtered ListRuns() = %#v, want no Runs", listed)
	}

	missingTargetID := uuid.New()
	listed, err = database.ListRuns(ctx, run.RunListFilter{TargetID: &missingTargetID, Limit: 10})
	if err != nil {
		t.Fatalf("empty ListRuns() error = %v", err)
	}
	if len(listed.Items) != 0 || listed.Total != 0 {
		t.Errorf("empty ListRuns() = %#v, want no Runs", listed)
	}

	claimedAt := second.CreatedAt.Add(time.Minute)
	claimed, err := database.claimQueuedRunAt(ctx, "colo", testSchedulingCapacity(), uuid.Nil, claimedAt)
	if err != nil {
		t.Fatalf("ClaimQueuedRun() error = %v", err)
	}
	if claimed.ID != record.ID || claimed.Phase != run.PhaseAssigned ||
		claimed.AssignedAt == nil || !claimed.AssignedAt.Equal(claimedAt) {
		t.Errorf("claimed Run = %#v", claimed)
	}

	assertCommandExecutionLifecycle(t, database, claimed.ID)

	redelivered, err := database.GetAssignedRunForCluster(ctx, "colo")
	if err != nil {
		t.Fatalf("GetAssignedRunForCluster() error = %v", err)
	}
	if redelivered.ID != record.ID {
		t.Errorf("redelivered Run ID = %s, want %s", redelivered.ID, record.ID)
	}

	jobUID := "f6ef8cb8-a838-4644-a8ec-b2e92bac0e80"
	preparingAt := claimedAt.Add(time.Minute)
	if err := database.ApplyRunObservation(
		ctx,
		run.Observation{
			ExecutionID: claimed.ExecutionID, ClusterName: "colo", Phase: run.PhasePreparing,
			JobUID: &jobUID, ObservedAt: preparingAt,
		},
	); err != nil {
		t.Fatalf("observe Run preparing: %v", err)
	}
	if err := database.ApplyRunObservation(
		ctx,
		run.Observation{
			ExecutionID: claimed.ExecutionID, ClusterName: "colo", Phase: run.PhasePreparing,
			JobUID: &jobUID, ObservedAt: preparingAt.Add(time.Second),
		},
	); err != nil {
		t.Fatalf("repeat preparing observation: %v", err)
	}
	otherJobUID := "152e047f-3665-4763-94fe-4a2b5494ee6d"
	if err := database.ApplyRunObservation(
		ctx,
		run.Observation{
			ExecutionID: claimed.ExecutionID, ClusterName: "colo", Phase: run.PhaseRunning,
			JobUID: &otherJobUID, ObservedAt: preparingAt.Add(time.Second),
		},
	); !errors.Is(err, run.ErrObservationConflict) {
		t.Fatalf("mismatched Job observation error = %v, want observation conflict", err)
	}

	runningAt := preparingAt.Add(time.Minute)
	actionImageID := "registry.example.com/terraform@sha256:action"
	checkoutImageID := "registry.example.com/slipramp-checkout@sha256:checkout"
	harnessImageID := "registry.example.com/slipramp-harness@sha256:harness"
	if err := database.ApplyRunObservation(
		ctx,
		run.Observation{
			ExecutionID: claimed.ExecutionID, ClusterName: "colo", Phase: run.PhaseRunning,
			JobUID: &jobUID,
			Images: run.ExecutionImages{
				Action: &actionImageID, Checkout: &checkoutImageID, Harness: &harnessImageID,
			},
			ObservedAt: runningAt,
		},
	); err != nil {
		t.Fatalf("observe Run running: %v", err)
	}
	conflictingActionImageID := "registry.example.com/terraform@sha256:different"
	if err := database.ApplyRunObservation(
		ctx,
		run.Observation{
			ExecutionID: claimed.ExecutionID, ClusterName: "colo", Phase: run.PhaseRunning,
			JobUID: &jobUID, Images: run.ExecutionImages{Action: &conflictingActionImageID},
			ObservedAt: runningAt.Add(time.Second),
		},
	); !errors.Is(err, run.ErrObservationConflict) {
		t.Fatalf("changed image observation error = %v, want observation conflict", err)
	}

	succeeded := run.OutcomeSucceeded
	if err := database.ApplyRunObservation(
		ctx,
		run.Observation{
			ExecutionID: claimed.ExecutionID, ClusterName: "edge", Phase: run.PhaseFinished,
			Outcome: &succeeded, JobUID: &jobUID, ObservedAt: runningAt.Add(time.Minute),
		},
	); !errors.Is(err, run.ErrRunNotFound) {
		t.Fatalf("wrong-cluster observation error = %v, want Run not found", err)
	}

	_, err = database.claimQueuedRunAt(ctx, "colo", testSchedulingCapacity(), uuid.Nil, claimedAt)
	if !errors.Is(err, run.ErrNoRunAssignment) {
		t.Errorf("second ClaimQueuedRun() error = %v, want no work", err)
	}

	completedAt := runningAt.Add(time.Minute)
	completedReason := "Completed"
	exitCode := int32(0)
	if err := database.ApplyRunObservation(
		ctx,
		run.Observation{
			ExecutionID: claimed.ExecutionID, ClusterName: "colo", Phase: run.PhaseFinished,
			Outcome: &succeeded, JobUID: &jobUID, Reason: &completedReason,
			ExitCode: &exitCode, ObservedAt: completedAt,
		},
	); err != nil {
		t.Fatalf("complete first Run: %v", err)
	}
	if err := database.ApplyRunObservation(
		ctx,
		run.Observation{
			ExecutionID: claimed.ExecutionID, ClusterName: "colo", Phase: run.PhaseRunning,
			JobUID: &jobUID, ObservedAt: completedAt.Add(time.Minute),
		},
	); !errors.Is(err, run.ErrObservationConflict) {
		t.Fatalf("backward transition error = %v, want observation conflict", err)
	}
	repeatedReason := "DifferentReason"
	repeatedExitCode := int32(1)
	if err := database.ApplyRunObservation(
		ctx,
		run.Observation{
			ExecutionID: claimed.ExecutionID, ClusterName: "colo", Phase: run.PhaseFinished,
			Outcome: &succeeded, JobUID: &jobUID, Reason: &repeatedReason,
			ExitCode:   &repeatedExitCode,
			ObservedAt: completedAt.Add(time.Second),
		},
	); err != nil {
		t.Fatalf("repeat finished observation: %v", err)
	}
	if err := database.ApplyRunObservation(
		ctx,
		run.Observation{
			ExecutionID: claimed.ExecutionID, ClusterName: "colo", Phase: run.PhaseFinished,
			Outcome: &succeeded, JobUID: &jobUID,
			ObservedAt: completedAt.Add(-time.Second),
		},
	); err != nil {
		t.Fatalf("repeat stale finished observation: %v", err)
	}
	var phase string
	var outcome *string
	var storedJobUID *string
	var storedReason *string
	var storedExitCode *int32
	var lastObservedAt time.Time
	if err := database.pool.QueryRow(
		ctx,
		`SELECT phase, outcome, job_uid, outcome_reason, exit_code, last_observed_at
		 FROM run_executions WHERE run_id = $1 AND kind = 'command'`,
		record.ID,
	).Scan(&phase, &outcome, &storedJobUID, &storedReason, &storedExitCode, &lastObservedAt); err != nil {
		t.Fatalf("load completed Run: %v", err)
	}
	if phase != "finished" || outcome == nil || *outcome != "succeeded" ||
		storedJobUID == nil || *storedJobUID != jobUID ||
		storedReason == nil || *storedReason != completedReason ||
		storedExitCode == nil || *storedExitCode != exitCode ||
		!lastObservedAt.Equal(completedAt.Add(time.Second)) {
		t.Errorf(
			"completed Run = (%q, %v, %v, %v, %v, %s)",
			phase,
			outcome,
			storedJobUID,
			storedReason,
			storedExitCode,
			lastObservedAt,
		)
	}
	assertCommandExecutionLifecycle(t, database, record.ID)
	stored, err := database.GetRun(ctx, record.ID)
	if err != nil {
		t.Fatalf("GetRun() with image provenance: %v", err)
	}
	if stored.Images.Action == nil || *stored.Images.Action != actionImageID ||
		stored.Images.Checkout == nil || *stored.Images.Checkout != checkoutImageID ||
		stored.Images.Harness == nil || *stored.Images.Harness != harnessImageID {
		t.Errorf("stored execution images = %#v", stored.Images)
	}

	claimed, err = database.claimQueuedRunAt(ctx, "colo", testSchedulingCapacity(), uuid.Nil, completedAt.Add(time.Minute))
	if err != nil {
		t.Fatalf("claim unblocked Run: %v", err)
	}
	if claimed.ID != second.ID || claimed.Phase != run.PhaseAssigned {
		t.Errorf("unblocked claimed Run = %#v", claimed)
	}

	assertRunCount(t, database, 2)
}

func TestTargetRunCommitHistoryIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	at := time.Now().UTC().Truncate(time.Second)
	repo, revision := uuid.New(), uuid.New()
	createGateTestRepository(t, database, repo, revision, at)
	target := activeTargetID(t, database, repo, "network")
	older, newer := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for i, sha := range []string{older, newer, older} {
		createdAt := at.Add(time.Duration(i) * time.Minute)
		createReconciliationRun(t, ctx, database, repo, target, revision, sha, newer, "preview", createdAt)
	}

	for offset, want := range []struct {
		sha    string
		count  int64
		latest time.Time
	}{
		{older, 2, at.Add(2 * time.Minute)},
		{newer, 1, at.Add(time.Minute)},
	} {
		page, err := database.ListTargetRunCommits(ctx, target, 1, int32(offset))
		if err != nil {
			t.Fatal(err)
		}
		if page.Total != 2 || len(page.Items) != 1 {
			t.Fatalf("commit page %d = %+v", offset, page)
		}
		group := page.Items[0]
		if group.Key.RepositoryID != repo || group.Key.SHA != want.sha ||
			group.RunCount != want.count || !group.LatestRunAt.Equal(want.latest) {
			t.Errorf("group = %+v, want %+v", group, want)
		}
	}
	empty, err := database.ListTargetRunCommits(ctx, uuid.New(), 1, 0)
	if err != nil || empty.Total != 0 || len(empty.Items) != 0 {
		t.Fatalf("other Target history = %+v, error = %v", empty, err)
	}
}

func TestRunAttributionPersistenceIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	createdAt := time.Date(2026, time.October, 19, 12, 0, 0, 0, time.UTC)
	creator := productidentity.Principal{
		ID:          uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1500"),
		Kind:        productidentity.KindUser,
		DisplayName: "Ada Lovelace",
		Role:        productidentity.RoleOperator,
		CreatedAt:   createdAt,
		UpdatedAt:   createdAt,
	}
	creator, err := database.CreatePrincipal(ctx, creator)
	if err != nil {
		t.Fatalf("create Run creator: %v", err)
	}
	canceler := productidentity.Principal{
		ID:          uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1501"),
		Kind:        productidentity.KindServiceAccount,
		DisplayName: "Automation",
		Role:        productidentity.RoleOperator,
		CreatedAt:   createdAt,
		UpdatedAt:   createdAt,
	}
	canceler, err = database.CreatePrincipal(ctx, canceler)
	if err != nil {
		t.Fatalf("create Run canceler: %v", err)
	}

	repositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1510")
	revisionID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1511")
	_, err = database.CreateRepository(ctx, repository.Repository{
		Name:           "attributed-infrastructure",
		CloneURL:       "https://github.com/example/infrastructure.git",
		Branch:         "main",
		CommitIndexing: repository.CommitIndexingObservedHeads,
		ID:             repositoryID,
		CreatedAt:      createdAt,
	})
	if err != nil {
		t.Fatalf("create attributed repository: %v", err)
	}
	refresh := successfulCatalogRefresh(
		"0123456789abcdef0123456789abcdef01234567",
		createdAt.Add(time.Minute),
		revisionID,
	)
	refresh.Revision.Catalog = persistedCatalog("1.14.3")
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, refresh); err != nil {
		t.Fatalf("record attributed catalog: %v", err)
	}

	creatorSnapshot, err := creator.ActorSnapshot()
	if err != nil {
		t.Fatalf("snapshot Run creator: %v", err)
	}
	idempotencyKey := "shared-key"
	first := run.Run{
		ID:                uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1520"),
		Phase:             run.PhaseQueued,
		Review:            run.Review{State: run.ReviewStateNotRequired},
		TargetID:          activeTargetID(t, database, repositoryID, "network"),
		RepositoryID:      repositoryID,
		CatalogRevisionID: revisionID,
		CommitSHA:         refresh.Commit.SHA,
		TargetName:        "network",
		ActionName:        "preview",
		Parameters:        map[string]any{},
		PlacementName:     "infrastructure",
		ClusterName:       "colo",
		Source:            run.Source{Type: run.SourceTypeAPI},
		IdempotencyKey:    &idempotencyKey,
		RequestDigest:     strings.Repeat("a", 64),
		Snapshot: run.Snapshot{
			Repository: run.RepositorySnapshot{
				Name:     "attributed-infrastructure",
				CloneURL: "https://github.com/example/infrastructure.git",
				Branch:   "main",
			},
			Target:  refresh.Revision.Catalog.Targets[0],
			Action:  catalog.EffectiveAction{Name: "preview", Intent: "preview"},
			Runtime: refresh.Revision.Catalog.Runtimes[0],
			Placement: run.PlacementSnapshot{
				Name:         "infrastructure",
				ClusterName:  "colo",
				JobNamespace: "slipramp-jobs",
			},
		},
		CreatedBy: &creatorSnapshot,
		CreatedAt: createdAt.Add(2 * time.Minute),
	}
	created, err := database.CreateRun(ctx, first, nil)
	if err != nil {
		t.Fatalf("create attributed Run: %v", err)
	}
	if created.CreatedBy == nil || created.CreatedBy.PrincipalID != creator.ID ||
		created.CreatedBy.DisplayName != creator.DisplayName {
		t.Errorf("created Run actor = %#v", created.CreatedBy)
	}

	retry := first
	retry.ID = uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1521")
	retried, err := database.CreateRun(ctx, retry, nil)
	if err != nil {
		t.Fatalf("retry attributed Run: %v", err)
	}
	if retried.ID != first.ID {
		t.Errorf("retried Run ID = %s, want %s", retried.ID, first.ID)
	}

	cancelerSnapshot, err := canceler.ActorSnapshot()
	if err != nil {
		t.Fatalf("snapshot Run canceler: %v", err)
	}
	second := first
	second.ID = uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1522")
	second.CreatedBy = &cancelerSnapshot
	second.CreatedAt = first.CreatedAt.Add(time.Minute)
	createdSecond, err := database.CreateRun(ctx, second, nil)
	if err != nil {
		t.Fatalf("reuse idempotency key for another principal: %v", err)
	}
	if createdSecond.ID != second.ID {
		t.Errorf("second principal Run ID = %s, want %s", createdSecond.ID, second.ID)
	}

	canceled, err := database.CancelRun(ctx, first.ID, createdAt.Add(4*time.Minute), &cancelerSnapshot)
	if err != nil {
		t.Fatalf("cancel attributed Run: %v", err)
	}
	if canceled.CanceledBy == nil || canceled.CanceledBy.PrincipalID != canceler.ID ||
		canceled.CanceledBy.DisplayName != canceler.DisplayName {
		t.Errorf("canceled Run actor = %#v", canceled.CanceledBy)
	}

	repeated, err := database.CancelRun(ctx, first.ID, createdAt.Add(5*time.Minute), &creatorSnapshot)
	if err != nil {
		t.Fatalf("repeat attributed cancellation: %v", err)
	}
	if repeated.CanceledBy == nil || repeated.CanceledBy.PrincipalID != canceler.ID {
		t.Errorf("repeat cancellation actor = %#v, want original", repeated.CanceledBy)
	}
}

func assertRunCount(t *testing.T, database *Database, want int) {
	t.Helper()

	var count int
	err := database.pool.QueryRow(t.Context(), `SELECT count(*) FROM runs`).Scan(&count)
	if err != nil {
		t.Fatalf("count Runs: %v", err)
	}
	if count != want {
		t.Errorf("Run count = %d, want %d", count, want)
	}
}
