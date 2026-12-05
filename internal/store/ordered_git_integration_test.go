package store

import (
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/gittrigger"
	"github.com/slipramp/slipramp/internal/placement"
	"github.com/slipramp/slipramp/internal/repository"
	"github.com/slipramp/slipramp/internal/run"
)

const orderedGitCatalog = `apiVersion: slipramp.com/v1alpha1
kind: Runtime
metadata: {name: shell}
spec: {image: alpine}
---
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata: {name: network}
spec:
  runtime: shell
  placement: infrastructure
  queue: strict-fifo
  watch: ["work/**"]
  actions:
    sync:
      intent: reconcile
      triggers:
        - name: commits
          git: {delivery: per-commit}
      phases:
        plan: {command: [echo, plan]}
        apply: {command: [echo, apply], review: required}
`

type orderedGitFixture struct {
	db        *Database
	repo      repository.Repository
	refresher *repository.Refresher
	dir       string
}

func newOrderedGitFixture(t *testing.T, definitions string) orderedGitFixture {
	t.Helper()
	ctx, _, db := openIntegrationDatabase(t)
	t.Cleanup(db.Close)
	f := orderedGitFixture{db: db, dir: t.TempDir()}
	f.git(t, "init", "--quiet", "--initial-branch=main")
	f.write(t, ".slipramp/targets.yaml", definitions)
	f.write(t, "work/state", "baseline")
	f.commit(t, "baseline")
	const cloneURL = "https://example.org/test.git"
	config := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(config, []byte("[url \"file://"+f.dir+"\"]\n insteadOf = "+cloneURL+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	credential := "fixture"
	repo, err := db.CreateRepository(ctx, repository.Repository{ID: uuid.New(), Name: "ordered", Branch: "main",
		CloneURL: cloneURL, RefreshCredentialName: &credential, CommitIndexing: repository.CommitIndexingObservedHeads, CreatedAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	f.repo = repo
	placements, err := placement.NewSet(map[string]placement.Config{"infrastructure": {ClusterName: "colo", JobNamespace: "slipramp-runs"}})
	if err != nil {
		t.Fatal(err)
	}
	f.refresher = repository.NewRefresher(db, repository.NewGitFetcher(repository.RefreshCredentials{credential: config}), placements, time.Minute, time.Minute, slog.Default())
	f.refresh(t, nil, repository.RefreshOutcomeAccepted)
	assertGitTriggerDeliveryCount(t, db, 0)
	return f
}

func (f orderedGitFixture) git(t *testing.T, args ...string) string {
	t.Helper()
	args = append([]string{"-C", f.dir, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.org", "-c", "commit.gpgsign=false"}, args...)
	out, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s: %v", args, out, err)
	}
	return strings.TrimSpace(string(out))
}

func (f orderedGitFixture) write(t *testing.T, name, value string) {
	t.Helper()
	path := filepath.Join(f.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}

func (f orderedGitFixture) commit(t *testing.T, message string) string {
	t.Helper()
	f.git(t, "add", "--all")
	f.git(t, "commit", "--quiet", "-m", message)
	return f.git(t, "rev-parse", "HEAD")
}

func (f orderedGitFixture) refresh(t *testing.T, rebaseline *string, want repository.RefreshOutcome) repository.RefreshAttempt {
	t.Helper()
	attempt, err := f.refresher.RefreshRepository(t.Context(), f.repo.ID, rebaseline)
	if err != nil {
		t.Fatal(err)
	}
	if attempt.Outcome != want {
		var reason string
		if attempt.Diagnostic != nil {
			reason = *attempt.Diagnostic
		}
		t.Fatalf("refresh outcome %s, want %s: %s", attempt.Outcome, want, reason)
	}
	return attempt
}

func TestOrderedGitPlanApplyIntegration(t *testing.T) {
	f := newOrderedGitFixture(t, orderedGitCatalog)
	f.write(t, "work/state", "A")
	a := f.commit(t, "A")
	f.write(t, "work/state", "baseline")
	f.write(t, ".slipramp/targets.yaml", strings.Replace(orderedGitCatalog, "[echo, plan]", "[echo, B]", 1))
	b := f.commit(t, "B reverts the watched change")
	f.write(t, "unrelated", "C")
	f.commit(t, "unrelated tip")
	f.refresh(t, nil, repository.RefreshOutcomeAccepted)
	f.refresh(t, nil, repository.RefreshOutcomeAccepted)
	assertGitTriggerDeliveryCount(t, f.db, 2)
	ctx := t.Context()
	var desired string
	err := f.db.pool.QueryRow(ctx, "SELECT desired_commit_sha FROM targets WHERE repository_id=$1 AND name='network'", f.repo.ID).Scan(&desired)
	if err != nil || desired != b {
		t.Fatalf("desired = %s, want %s: %v", desired, b, err)
	}

	runs, dispatcher := newGitTriggerTestServices(t, f.db)
	first, err := f.db.GetEligibleGitTriggerDelivery(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	_, recorded, err := f.db.RecordGitTriggerDeliveryFailure(ctx, first.ID, 0, time.Now(), gittrigger.CreationFailure{Diagnostic: "temporary failure"})
	if err != nil || !recorded {
		t.Fatalf("backoff = %v, %v", recorded, err)
	}
	dispatch := func() {
		t.Helper()
		if ok, err := dispatcher.ProcessNext(ctx); err != nil || !ok {
			t.Fatalf("dispatch = %v, %v", ok, err)
		}
	}
	dispatch()
	var bID uuid.UUID
	if err := f.db.pool.QueryRow(ctx, "SELECT id FROM runs WHERE commit_sha=$1", b).Scan(&bID); err != nil {
		t.Fatal(err)
	}
	checkBlocker := func(delivery, earlierRun *uuid.UUID) {
		t.Helper()
		rows, err := f.db.GetRunSchedulingSnapshots(ctx, []uuid.UUID{bID}, uuid.Nil, time.Now(), []byte(`{"colo":8}`), []byte("{}"))
		if err != nil || len(rows) != 1 {
			t.Fatalf("scheduling snapshots: %v %v", rows, err)
		}
		row := rows[0]
		if !row.WaitingForHead || row.EligiblePosition != nil || optionalUUID(row.BlockingDeliveryID) != optionalUUID(delivery) ||
			optionalUUID(row.BlockingRunID) != optionalUUID(earlierRun) {
			t.Fatalf("B scheduling = %+v", row)
		}
	}
	checkBlocker(&first.ID, nil)
	requireNoRunAssignment(t, f.db)
	if _, err := f.db.pool.Exec(ctx, "UPDATE git_trigger_deliveries SET next_attempt_at=clock_timestamp() WHERE id=$1", first.ID); err != nil {
		t.Fatal(err)
	}
	dispatch()
	claim := func(sha string, kind run.ExecutionKind) run.Run {
		t.Helper()
		r := claimTestExecution(t, f.db)
		if r.CommitSHA != sha || r.ExecutionKind != kind {
			t.Fatalf("claimed %s %s, want %s %s", r.CommitSHA, r.ExecutionKind, sha, kind)
		}
		return r
	}
	plan := claim(a, run.ExecutionPlan)
	if plan.ExecutionSpec().Command[1] != "plan" {
		t.Fatalf("A plan = %v", plan.ExecutionSpec().Command)
	}
	checkBlocker(nil, &plan.ID)
	reportExecutionOutcome(t, runs, plan, run.OutcomeSucceeded)
	checkBlocker(nil, &plan.ID)
	requireNoRunAssignment(t, f.db)
	principal := createRunReviewPrincipal(t, f.db, "Operator", time.Now().UTC())
	if _, err := runs.DecideRunReview(ctx, run.ReviewDecisionRequest{RunID: plan.ID, Decision: run.ReviewDecisionApproved, Actor: &principal}); err != nil {
		t.Fatal(err)
	}
	apply := claim(a, run.ExecutionApply)
	if apply.ID != plan.ID || apply.CatalogRevisionID != plan.CatalogRevisionID {
		t.Fatal("apply lost A's snapshot")
	}
	requireNoRunAssignment(t, f.db)
	reportExecutionOutcome(t, runs, apply, run.OutcomeSucceeded)
	next := claim(b, run.ExecutionPlan)
	if next.ID != bID || next.ExecutionSpec().Command[1] != "B" {
		t.Fatalf("B plan = %+v", next)
	}
}

func TestOrderedGitIntermediateCatalogAndRewriteIntegration(t *testing.T) {
	// The ordered Target exists only between the two accepted heads.
	runtime, _, _ := strings.Cut(orderedGitCatalog, "---")
	f := newOrderedGitFixture(t, runtime)
	base := f.git(t, "rev-parse", "HEAD")
	f.write(t, ".slipramp/targets.yaml", "broken: [")
	f.write(t, "work/state", "invalid")
	invalid := f.commit(t, "invalid catalog")
	f.write(t, ".slipramp/targets.yaml", orderedGitCatalog)
	f.git(t, "switch", "-c", "feature")
	f.write(t, "work/state", "feature change")
	f.commit(t, "side branch change")
	f.git(t, "switch", "main")
	f.git(t, "merge", "--quiet", "--no-ff", "feature", "-m", "merge the ordered Target")
	merge := f.git(t, "rev-parse", "HEAD")
	f.write(t, ".slipramp/targets.yaml", runtime)
	f.commit(t, "remove ordered Target")
	f.refresh(t, nil, repository.RefreshOutcomeAccepted)
	assertGitTriggerDeliveryCount(t, f.db, 1)
	attempts, err := f.db.ListRepositoryRefreshAttempts(t.Context(), f.repo.ID, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	rejected := false
	for _, attempt := range attempts.Items {
		if attempt.Outcome == repository.RefreshOutcomeCatalogRejected && attempt.CommitSHA != nil && *attempt.CommitSHA == invalid && attempt.Diagnostic != nil {
			rejected = true
		}
	}
	if !rejected {
		t.Fatalf("missing intermediate rejection: %+v", attempts.Items)
	}
	_, dispatch := newGitTriggerTestServices(t, f.db)
	if ok, err := dispatch.ProcessNext(t.Context()); !ok || err != nil {
		t.Fatalf("dispatch = %v, %v", ok, err)
	}
	r := claimTestExecution(t, f.db)
	if r.CommitSHA != merge {
		t.Fatalf("archived Target plan = %s, want %s", r.CommitSHA, merge)
	}
	// Re-enable ordered delivery, then make the previously accepted base unreachable on main.
	f.write(t, ".slipramp/targets.yaml", orderedGitCatalog)
	f.commit(t, "restore target")
	f.refresh(t, nil, repository.RefreshOutcomeAccepted)
	f.git(t, "checkout", "-B", "main", base)
	f.write(t, "work/state", "new line of history")
	f.write(t, ".slipramp/targets.yaml", orderedGitCatalog)
	head := f.commit(t, "rewritten main")
	rejectedAttempt := f.refresh(t, nil, repository.RefreshOutcomeCatalogRejected)
	if rejectedAttempt.Diagnostic == nil || !strings.Contains(*rejectedAttempt.Diagnostic, "rebaseline") {
		t.Fatal(rejectedAttempt)
	}
	f.refresh(t, &base, repository.RefreshOutcomeCatalogRejected)
	f.refresh(t, &head, repository.RefreshOutcomeAccepted)
	assertGitTriggerDeliveryCount(t, f.db, 1)
	f.write(t, "work/state", "next")
	next := f.commit(t, "after rebaseline")
	f.refresh(t, nil, repository.RefreshOutcomeAccepted)
	assertGitTriggerDeliveryCount(t, f.db, 2)
	// Replaying an already admitted commit reuses its revision and delivery.
	f.git(t, "checkout", "-B", "main", head)
	f.refresh(t, &head, repository.RefreshOutcomeAccepted)
	f.git(t, "checkout", "-B", "main", next)
	f.refresh(t, nil, repository.RefreshOutcomeAccepted)
	assertGitTriggerDeliveryCount(t, f.db, 2)
}

func TestStrictTargetAdmissionAndTerminalDeliveryIntegration(t *testing.T) {
	const unrelatedTarget = `---
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata: {name: other}
spec:
  runtime: shell
  placement: infrastructure
  actions:
    check: {intent: preview, command: [echo, check]}
`
	f := newOrderedGitFixture(t, orderedGitCatalog+unrelatedTarget)
	ctx := t.Context()
	runs, dispatch := newGitTriggerTestServices(t, f.db)
	network := activeTargetID(t, f.db, f.repo.ID, "network")
	otherTarget := activeTargetID(t, f.db, f.repo.ID, "other")
	older := createManualTestRun(t, runs, network, "sync")
	f.write(t, "work/state", "changed")
	f.commit(t, "after manual admission")
	f.refresh(t, nil, repository.RefreshOutcomeAccepted)
	newer := createManualTestRun(t, runs, network, "sync")
	other := createManualTestRun(t, runs, otherTarget, "check")
	claim := func(want uuid.UUID) {
		t.Helper()
		r := claimTestExecution(t, f.db)
		if r.ID != want {
			t.Fatalf("claimed Run %s, want %s", r.ID, want)
		}
	}
	claim(older.ID)
	claim(other.ID)
	reportExecutionOutcome(t, runs, older, run.OutcomeFailed)
	requireNoRunAssignment(t, f.db)
	first, err := f.db.GetEligibleGitTriggerDelivery(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	_, ok, err := f.db.RecordGitTriggerDeliveryFailure(ctx, first.ID, 0, time.Now(), gittrigger.CreationFailure{Permanent: true, Diagnostic: "frozen definition unavailable"})
	if err != nil || !ok {
		t.Fatalf("terminal failure = %v %v", ok, err)
	}
	if worked, err := dispatch.ProcessNext(ctx); err != nil || worked {
		t.Fatalf("dispatch after terminal failure = %v %v", worked, err)
	}
	claim(newer.ID)
}
