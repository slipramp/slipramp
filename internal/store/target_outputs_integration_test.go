package store

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/artifact"
	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/placement"
	"github.com/slipramp/slipramp/internal/repository"
	"github.com/slipramp/slipramp/internal/run"
)

func TestPublishedTargetOutputsIntegration(t *testing.T) {
	ctx, _, db := openIntegrationDatabase(t)
	defer db.Close()
	objects := integrationArtifactObjects(t, ctx)
	artifacts := artifact.NewService(artifact.Dependencies{Runs: db, Artifacts: db, Contents: objects})

	repositoryID := uuid.New()
	_, err := db.CreateRepository(ctx, repository.Repository{
		ID: repositoryID, Name: "outputs", CloneURL: "https://example.com/ops.git", Branch: "main",
		CommitIndexing: repository.CommitIndexingObservedHeads, CreatedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}

	definitions := persistedCatalog("1.14.3")
	producer := definitions.Targets[0]
	producer.Metadata.Name = "iam"
	output := catalog.Artifact{MediaType: "text/plain", Publish: true, Sensitive: true}
	producer.Spec.Actions = map[string]catalog.Action{
		"apply": {
			Intent: "reconcile", Command: []string{"./apply.sh"},
			Artifacts: map[string]catalog.Artifact{"user-arn": output},
		},
	}
	consumer := producer
	consumer.Metadata.Name = "hosts"
	consumer.Source.Document++
	consumer.Spec.Placement = "remote"
	consumer.Spec.Actions = map[string]catalog.Action{
		"deploy": {
			Intent: "reconcile", Command: []string{"./deploy.sh"},
			Inputs: map[string]catalog.Input{
				"user-arn": {
					TargetOutput: &catalog.TargetOutputReference{Target: "iam", Action: "apply"},
				},
			},
		},
	}
	definitions.Targets = []catalog.Target{producer, consumer}
	refresh := func(char string) uuid.UUID {
		t.Helper()
		revision := successfulCatalogRefresh(strings.Repeat(char, 40), time.Now().UTC(), uuid.New())
		revision.Revision.Catalog = definitions
		if err := db.RecordRepositoryRefresh(ctx, repositoryID, revision); err != nil {
			t.Fatal(err)
		}
		return revision.Revision.ID
	}
	producerRevision := refresh("a")
	placements, err := placement.NewSet(map[string]placement.Config{
		"infrastructure": {ClusterName: "colo", JobNamespace: "jobs"},
		"remote":         {ClusterName: "remote", JobNamespace: "jobs"},
	})
	if err != nil {
		t.Fatal(err)
	}
	runs := run.NewService(run.Dependencies{
		Creation: db, History: db, Repositories: db, Observations: db,
		Catalogs: catalog.NewService(db, placements, nil), Placements: placements,
	})
	source := run.Source{Type: run.SourceTypeManual}
	producerID := activeTargetID(t, db, repositoryID, "iam")
	deploy := run.CreateRequest{TargetID: activeTargetID(t, db, repositoryID, "hosts"), ActionName: "deploy", Source: source}
	_, err = runs.CreateRun(ctx, deploy)
	if !errors.Is(err, run.ErrInvalidInputs) || !strings.Contains(err.Error(), "iam/apply/user-arn") {
		t.Fatalf("unpublished output: %v", err)
	}
	uploadOutput := func(value string) run.Run {
		t.Helper()
		created := createManualTestRun(t, runs, producerID, "apply")
		record := claimTestExecution(t, db)
		if record.ID != created.ID {
			t.Fatal("claimed a different producer Run")
		}
		if path := record.ExecutionSpec().Artifacts["user-arn"].Path; path != "/slipramp/artifacts/user-arn" {
			t.Fatalf("producer output path = %q", path)
		}
		upload := artifact.UploadRequest{
			ExecutionID: record.ExecutionID, Name: "user-arn", Body: strings.NewReader(value), SizeBytes: int64(len(value)),
			SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(value))),
		}
		if err := artifacts.Upload(ctx, upload); err != nil {
			t.Fatal(err)
		}
		return record
	}
	assertInput := func(record run.Run, value string, producerRunID uuid.UUID, sensitive bool) {
		t.Helper()
		if path := record.ExecutionSpec().InputMounts["user-arn"]; path != "/slipramp/inputs/user-arn" {
			t.Fatalf("consumer mount path = %q", path)
		}
		binding := record.Snapshot.Inputs["user-arn"]
		if binding.ProducerRunID != producerRunID || binding.Sensitive != sensitive {
			t.Fatalf("Run %s input producer = %s, sensitive = %t", record.ID, binding.ProducerRunID, binding.Sensitive)
		}
		content, err := artifacts.OpenInput(ctx, record.ExecutionID, "user-arn")
		if err != nil {
			t.Fatal(err)
		}
		got, readErr := io.ReadAll(content.Body)
		err = errors.Join(readErr, content.Body.Close())
		if err != nil {
			t.Fatal(err)
		}
		if content.Artifact.Sensitive != sensitive || string(got) != value {
			t.Fatalf("Run %s received incorrect input contents or sensitivity", record.ID)
		}
	}
	arnA := "arn:aws:iam::123456789012:user/a"
	arnB := "arn:aws:iam::123456789012:user/b"
	first := uploadOutput(arnA)
	reportExecutionOutcome(t, runs, first, run.OutcomeSucceeded)
	output.Sensitive = false
	producer.Spec.Actions["apply"] = catalog.Action{Intent: "reconcile", Phases: &catalog.ActionPhases{
		Plan:  catalog.PlanPhase{Command: []string{"./plan.sh"}, Artifacts: map[string]catalog.Artifact{"user-arn": output}},
		Apply: catalog.ApplyPhase{Command: []string{"./apply.sh"}},
	}}
	consumerRevision := refresh("b")
	plan := uploadOutput(arnB)
	reportExecutionOutcome(t, runs, plan, run.OutcomeSucceeded)
	before := deploy
	before.IdempotencyKey = new("deploy-before-rotation")
	queued, err := runs.CreateRun(ctx, before)
	if err != nil {
		t.Fatal(err)
	}
	if queued.CatalogRevisionID != consumerRevision || queued.Snapshot.Inputs["user-arn"].CatalogRevisionID != producerRevision {
		t.Fatal("consumer or producer Git revision changed")
	}
	second := claimTestExecution(t, db)
	if second.ID != plan.ID || second.ExecutionKind != run.ExecutionApply {
		t.Fatal("expected the producing Run's apply execution")
	}
	reportExecutionOutcome(t, runs, second, run.OutcomeSucceeded)
	failed := uploadOutput("failed-apply")
	reportExecutionOutcome(t, runs, failed, run.OutcomeSucceeded)
	reportExecutionOutcome(t, runs, claimTestExecution(t, db), run.OutcomeFailed)
	reportExecutionOutcome(t, runs, first, run.OutcomeSucceeded)
	if _, err := db.ExpireArtifacts(ctx, time.Now().Add(time.Hour), 100); err != nil {
		t.Fatal(err)
	}
	assertInput(queued, arnA, first.ID, true)
	retry, err := runs.CreateRun(ctx, before)
	if err != nil || retry.ID != queued.ID {
		t.Fatalf("idempotent retry = %s, %v", retry.ID, err)
	}
	after, err := runs.CreateRun(ctx, deploy)
	if err != nil {
		t.Fatal(err)
	}
	assertInput(after, arnB, second.ID, false)
	if _, err := db.CancelRun(ctx, queued.ID, time.Now().UTC(), nil); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []run.RerunMode{run.RerunModeExact, run.RerunModeLatest} {
		rerun, err := runs.RerunRun(ctx, run.RerunRequest{Source: source, RunID: queued.ID, Mode: mode})
		if err != nil {
			t.Fatal(err)
		}
		if mode == run.RerunModeExact {
			assertInput(rerun, arnA, first.ID, true)
		} else {
			assertInput(rerun, arnB, second.ID, false)
		}
		if _, err := db.CancelRun(ctx, rerun.ID, time.Now().UTC(), nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.CancelRun(ctx, after.ID, time.Now().UTC(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExpireArtifacts(ctx, time.Now().Add(time.Hour), 100); err != nil {
		t.Fatal(err)
	}
	_, err = runs.RerunRun(ctx, run.RerunRequest{Source: source, RunID: queued.ID, Mode: run.RerunModeExact})
	if !errors.Is(err, run.ErrRerunInputsMissing) {
		t.Fatalf("exact rerun after expiry = %v", err)
	}
	definitions.Targets = nil
	refresh("c")
	expired, err := db.ExpireArtifacts(ctx, time.Now().Add(time.Hour), 100)
	if err != nil || len(expired) != 1 || expired[0].RunID != second.ID {
		t.Fatalf("retired publication = %+v, %v", expired, err)
	}
}
