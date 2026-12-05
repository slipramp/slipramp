package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/api/handler"
	"github.com/slipramp/slipramp/internal/artifact"
	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/gate"
	"github.com/slipramp/slipramp/internal/harness"
	"github.com/slipramp/slipramp/internal/objectstore"
	"github.com/slipramp/slipramp/internal/run"
)

type planTestContents map[string][]byte

func (s planTestContents) Put(_ context.Context, key string, r io.Reader, _ int64, _ objectstore.PutOptions) (int64, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return 0, err
	}
	s[key] = data
	return int64(len(data)), nil
}

func (s planTestContents) Open(_ context.Context, key string) (objectstore.Object, error) {
	data, ok := s[key]
	if !ok {
		return objectstore.Object{}, artifact.ErrNotFound
	}
	return objectstore.Object{Size: int64(len(data)), Body: io.NopCloser(bytes.NewReader(data))}, nil
}

func TestReviewedPlanApplyIntegration(t *testing.T) {
	ctx := t.Context()
	planPath := filepath.Join(t.TempDir(), "saved.plan")
	applyPath := filepath.Join(t.TempDir(), "inputs", "approved")
	db, runs, targetID := newPlanApplyTarget(t, catalog.ActionPhases{
		Plan: catalog.PlanPhase{
			Command:   []string{"./plan"},
			Artifacts: map[string]catalog.Artifact{"saved-plan": {Path: planPath, Sensitive: true, Description: "Saved plan"}},
		},
		Apply: catalog.ApplyPhase{
			Command: []string{"./apply", applyPath}, Review: catalog.ReviewRequired,
			Inputs: map[string]catalog.ApplyInput{"approved": {FromPlan: "saved-plan", MountPath: applyPath}},
		},
	})
	r := createManualTestRun(t, runs, targetID, "sync")
	plan := claimTestExecution(t, db)
	if plan.ID != r.ID || plan.ExecutionKind != run.ExecutionPlan || plan.ExecutionID == r.ID {
		t.Fatalf("plan assignment = %+v", plan)
	}
	transfers := artifact.NewService(artifact.Dependencies{Runs: db, Artifacts: db, LogChunks: db, Contents: planTestContents{}})
	payload := []byte("frozen plan")
	digest := fmt.Sprintf("%x", sha256.Sum256(payload))
	server := httptest.NewServer(handler.NewHTTP(handler.Dependencies{Artifacts: transfers}, handler.HTTPOptions{}))
	defer server.Close()
	if err := os.WriteFile(planPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	upload := harness.ArtifactConfig{
		ServerURL: server.URL, Client: server.Client(), ExecutionID: plan.ExecutionID.String(),
		Token:     transfers.ExecutionToken(plan.ExecutionID),
		Artifacts: map[string]harness.ArtifactDeclaration{"saved-plan": {Path: planPath}},
	}
	if err := upload.UploadArtifacts(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := transfers.GetLogCursor(ctx, plan.ExecutionID, "colo"); err != nil {
		t.Fatal(err)
	}
	reportExecutionOutcome(t, runs, plan, run.OutcomeSucceeded)
	pending := getTestRun(t, db, r.ID)
	if pending.ExecutionKind != run.ExecutionApply || pending.ExecutionID == plan.ExecutionID ||
		pending.Phase != run.PhaseQueued || pending.Review.State != run.ReviewStatePending || pending.AssignedAt != nil {
		t.Fatalf("pending apply = %+v", pending)
	}
	next := createManualTestRun(t, runs, targetID, "sync")
	requireNoRunAssignment(t, db)
	principal := createRunReviewPrincipal(t, db, "Operator", time.Now().UTC())
	actor, err := principal.ActorSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	targetScope := gate.Scope{Kind: gate.TargetScope, ID: targetID}
	if _, err := db.ChangeServerGateLock(ctx, targetScope, actor, &gate.LockRequest{Reason: "maintenance"}); err != nil {
		t.Fatal(err)
	}
	decision := run.ReviewDecisionRequest{RunID: r.ID, Decision: run.ReviewDecisionApproved, Actor: &principal}
	if _, err := runs.DecideRunReview(ctx, decision); err != nil {
		t.Fatal(err)
	}
	requireNoRunAssignment(t, db)
	if _, err := db.ChangeServerGateLock(ctx, targetScope, actor, nil); err != nil {
		t.Fatal(err)
	}
	apply := claimTestExecution(t, db)
	if apply.ExecutionID != pending.ExecutionID || apply.CommitSHA != plan.CommitSHA ||
		apply.CatalogRevisionID != plan.CatalogRevisionID {
		t.Fatalf("apply assignment = %+v", apply)
	}
	reportExecutionOutcome(t, runs, plan, run.OutcomeSucceeded)
	if getTestRun(t, db, r.ID).Phase != run.PhaseAssigned {
		t.Fatal("duplicate plan completion changed apply")
	}
	if _, err := transfers.OpenInput(ctx, plan.ExecutionID, "approved"); !errors.Is(err, artifact.ErrNotFound) {
		t.Fatalf("plan input = %v", err)
	}
	download := harness.ArtifactConfig{
		ServerURL: server.URL, Client: server.Client(), ExecutionID: apply.ExecutionID.String(),
		Token:  transfers.ExecutionToken(plan.ExecutionID),
		Inputs: map[string]harness.InputDeclaration{"approved": {MountPath: apply.ExecutionSpec().InputMounts["approved"]}},
	}
	if err := download.MaterializeInputs(ctx); err == nil {
		t.Fatal("plan credential downloaded apply input")
	}
	download.Token = transfers.ExecutionToken(apply.ExecutionID)
	if err := download.MaterializeInputs(ctx); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(applyPath)
	if err != nil || !bytes.Equal(contents, payload) {
		t.Fatalf("materialized plan = %q, error = %v", contents, err)
	}
	bound, err := db.GetExecutionInputArtifact(ctx, apply.ExecutionID, "approved")
	if err != nil || bound.SHA256 == nil || *bound.SHA256 != digest || bound.RunID != r.ID || bound.Name != "saved-plan" {
		t.Fatalf("bound plan = %+v, error = %v", bound, err)
	}
	if _, err := transfers.GetLogCursor(ctx, apply.ExecutionID, "colo"); err != nil {
		t.Fatal(err)
	}
	records, err := transfers.List(ctx, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	descriptions := map[string]string{}
	for _, record := range records {
		descriptions[record.Name] = record.Description
	}
	if !maps.Equal(descriptions, map[string]string{"saved-plan": "Saved plan", "plan-log": "", "apply-log": ""}) {
		t.Fatalf("Run artifacts during apply = %v", descriptions)
	}
	reportExecutionOutcome(t, runs, apply, run.OutcomeSucceeded)
	if done := getTestRun(t, db, r.ID); done.Outcome == nil || *done.Outcome != run.OutcomeSucceeded {
		t.Fatalf("finished Run = %+v", done)
	}
	if nextPlan := claimTestExecution(t, db); nextPlan.ID != next.ID {
		t.Fatalf("next plan = %s, want %s", nextPlan.ID, next.ID)
	}
}

func TestPlanCompletionIntegration(t *testing.T) {
	for _, tc := range []struct {
		name        string
		inputs      map[string]catalog.ApplyInput
		cancel      bool
		wantOutcome run.Outcome
		wantReason  string
	}{
		{name: "apply without review"},
		{
			name:        "missing saved plan",
			inputs:      map[string]catalog.ApplyInput{"approved": {FromPlan: "saved", MountPath: "/inputs/saved"}},
			wantOutcome: run.OutcomeFailed, wantReason: run.ReasonPlanArtifactMissing,
		},
		{name: "canceled during plan", cancel: true, wantOutcome: run.OutcomeCanceled, wantReason: run.ReasonCancelRequested},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, runs, targetID := newPlanApplyTarget(t, catalog.ActionPhases{
				Plan:  catalog.PlanPhase{Command: []string{"plan"}, Artifacts: map[string]catalog.Artifact{"saved": {Path: "/saved"}}},
				Apply: catalog.ApplyPhase{Command: []string{"apply"}, Inputs: tc.inputs},
			})
			created := createManualTestRun(t, runs, targetID, "sync")
			plan := claimTestExecution(t, db)
			if tc.cancel {
				principal := createRunReviewPrincipal(t, db, "Operator", time.Now().UTC())
				if _, err := runs.CancelRun(t.Context(), run.CancelRequest{RunID: created.ID, Actor: &principal}); err != nil {
					t.Fatal(err)
				}
			}
			reportExecutionOutcome(t, runs, plan, run.OutcomeSucceeded)
			if tc.wantOutcome == "" {
				apply := claimTestExecution(t, db)
				if apply.ID != created.ID || apply.ExecutionKind != run.ExecutionApply || apply.Review.State != run.ReviewStateNotRequired {
					t.Fatalf("unreviewed apply = %+v", apply)
				}
				return
			}
			// A replay of the Job's success must preserve the terminal Run outcome.
			reportExecutionOutcome(t, runs, plan, run.OutcomeSucceeded)
			done := getTestRun(t, db, created.ID)
			if done.ExecutionKind != run.ExecutionPlan || done.Outcome == nil || *done.Outcome != tc.wantOutcome ||
				done.OutcomeReason == nil || *done.OutcomeReason != tc.wantReason {
				t.Fatalf("finished Run = %+v", done)
			}
		})
	}
}

func newPlanApplyTarget(t *testing.T, phases catalog.ActionPhases) (*Database, *run.Service, uuid.UUID) {
	t.Helper()
	_, _, db := openIntegrationDatabase(t)
	t.Cleanup(db.Close)
	now := time.Now().UTC()
	repoID := createRefreshHistoryRepository(t, db, "plan-apply", now)
	definitions := gitTriggeredCatalog()
	definitions.Targets[0].Spec.Actions = map[string]catalog.Action{
		"sync": {Intent: catalog.ActionIntentReconcile, Phases: &phases},
	}
	recordRunReviewHead(t, db, repoID, "a", now, definitions, false)
	runs, _ := newGitTriggerTestServices(t, db)
	return db, runs, activeTargetID(t, db, repoID, "network")
}

func createManualTestRun(t *testing.T, runs *run.Service, targetID uuid.UUID, action string) run.Run {
	t.Helper()
	r, err := runs.CreateRun(t.Context(), run.CreateRequest{
		TargetID: targetID, ActionName: action, Source: run.Source{Type: run.SourceTypeManual},
	})
	if err != nil {
		t.Fatalf("create manual %s Run: %v", action, err)
	}
	return r
}

func claimTestExecution(t *testing.T, db *Database) run.Run {
	t.Helper()
	r, err := db.ClaimQueuedRun(t.Context(), "colo", testSchedulingCapacity(), uuid.Nil)
	if err != nil {
		t.Fatalf("claim queued execution: %v", err)
	}
	return r
}

func requireNoRunAssignment(t *testing.T, db *Database) {
	t.Helper()
	r, err := db.ClaimQueuedRun(t.Context(), "colo", testSchedulingCapacity(), uuid.Nil)
	if !errors.Is(err, run.ErrNoRunAssignment) {
		t.Fatalf("expected no assignment, got Run %s, error %v", r.ID, err)
	}
}

func reportExecutionOutcome(t *testing.T, runs *run.Service, r run.Run, outcome run.Outcome) {
	t.Helper()
	err := runs.ReportObservation(t.Context(), run.Observation{
		ExecutionID: r.ExecutionID, ClusterName: r.ClusterName, Phase: run.PhaseFinished, Outcome: &outcome,
	})
	if err != nil {
		t.Fatalf("finish %s execution %s: %v", r.ExecutionKind, r.ExecutionID, err)
	}
}

func getTestRun(t *testing.T, db *Database, id uuid.UUID) run.Run {
	t.Helper()
	r, err := db.GetRun(t.Context(), id)
	if err != nil {
		t.Fatalf("get Run %s: %v", id, err)
	}
	return r
}
