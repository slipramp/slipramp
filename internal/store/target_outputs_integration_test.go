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

func TestStructuredTargetOutputsIntegration(t *testing.T) {
	ctx, _, db := openIntegrationDatabase(t)
	defer db.Close()
	artifacts := artifact.NewService(artifact.Dependencies{
		Runs: db, Artifacts: db, Contents: integrationArtifactObjects(t, ctx),
	})
	runs, _ := newGitTriggerTestServices(t, db)
	repoID := createRefreshHistoryRepository(t, db, "structured-outputs", time.Now().UTC())
	definitions := persistedCatalog("1.14.3")
	producer := &definitions.Targets[0]
	producer.Spec.Actions = map[string]catalog.Action{
		"read": {Intent: "operation", Command: []string{"./outputs"}, Outputs: &catalog.ActionOutputs{}},
		"sync": {
			Intent: "reconcile", Outputs: &catalog.ActionOutputs{Path: "/slipramp/artifacts/applied.json"},
			Phases: &catalog.ActionPhases{
				Plan:  catalog.PlanPhase{Command: []string{"./plan"}},
				Apply: catalog.ApplyPhase{Command: []string{"./apply"}},
			},
		},
	}
	consumer := *producer
	consumer.Metadata.Name = "hosts"
	consumer.Source.Document = 4
	consumer.Spec.Actions = map[string]catalog.Action{
		"deploy": {
			Intent: "reconcile", Command: []string{"./deploy"},
			Inputs: map[string]catalog.Input{
				"hosts": {TargetOutput: &catalog.TargetOutputReference{Target: "network", Key: "host_ips"}},
				"auth":  {TargetOutput: &catalog.TargetOutputReference{Target: "network", Key: "token"}},
			},
		},
	}
	definitions.Targets = append(definitions.Targets, consumer)
	recordRunReviewHead(t, db, repoID, "a", time.Now().UTC(), definitions, false)
	producerID := activeTargetID(t, db, repoID, "network")
	consumerID := activeTargetID(t, db, repoID, "hosts")
	deploy := run.CreateRequest{TargetID: consumerID, ActionName: "deploy", Source: run.Source{Type: run.SourceTypeManual}}
	assertMissing := func() {
		t.Helper()
		_, err := runs.CreateRun(ctx, deploy)
		if !errors.Is(err, run.ErrInvalidInputs) || !strings.Contains(err.Error(), "token") {
			t.Fatalf("expected missing output key error, got %v", err)
		}
	}
	assertMissing()
	upload := func(r run.Run, value string) {
		t.Helper()
		if err := artifacts.Upload(ctx, artifact.UploadRequest{
			ExecutionID: r.ExecutionID, Name: catalog.TargetOutputsArtifact,
			Body: strings.NewReader(value), SizeBytes: int64(len(value)),
			SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(value))),
		}); err != nil {
			t.Fatal(err)
		}
	}
	assertCurrent := func(want uuid.UUID, count int) artifact.TargetOutputs {
		t.Helper()
		set, err := artifacts.GetTargetOutputs(ctx, producerID)
		if err != nil {
			t.Fatal(err)
		}
		var got uuid.UUID
		if set.Publication != nil {
			got = set.Publication.RunID
		}
		if got != want || len(set.Values) != count {
			t.Fatalf("current Run %s with %d keys, want %s with %d", got, len(set.Values), want, count)
		}
		return set
	}
	createManualTestRun(t, runs, producerID, "read")
	first := claimTestExecution(t, db)
	if file := first.ExecutionSpec().Artifacts[catalog.TargetOutputsArtifact]; !file.Sensitive ||
		file.Path != "/slipramp/artifacts/outputs.json" {
		t.Fatalf("invalid transfer declaration: %+v", file)
	}
	upload(first, `{
		"host_ips":{"value":["10.0.0.2"],"type":["list","string"],"sensitive":false},
		"token":{"value":"secret-123","type":"string","sensitive":true}
	}`)
	assertCurrent(uuid.Nil, 0)
	reportExecutionOutcome(t, runs, first, run.OutcomeSucceeded)
	current := assertCurrent(first.ID, 2)
	if !current.Values["token"].Sensitive || current.Values["token"].Value != nil ||
		string(current.Values["host_ips"].Value) != `["10.0.0.2"]` {
		t.Fatal("incorrect per-key sensitivity or public value")
	}
	raw, err := db.GetArtifact(ctx, current.Publication.ArtifactID)
	if err != nil || !raw.Sensitive || strings.Contains(string(raw.OutputSensitivity), "secret-123") {
		t.Fatal("output set metadata must contain only keys and flags and protect the source")
	}

	createManualTestRun(t, runs, producerID, "read")
	failed := claimTestExecution(t, db)
	upload(failed, "{}")
	reportExecutionOutcome(t, runs, failed, run.OutcomeFailed)
	assertCurrent(first.ID, 2)

	createManualTestRun(t, runs, producerID, "sync")
	plan := claimTestExecution(t, db)
	if _, found := plan.ExecutionSpec().Artifacts[catalog.TargetOutputsArtifact]; found {
		t.Fatal("plan should not collect the output set")
	}
	reportExecutionOutcome(t, runs, plan, run.OutcomeSucceeded)
	apply := claimTestExecution(t, db)
	if apply.ExecutionKind != run.ExecutionApply ||
		apply.ExecutionSpec().Artifacts[catalog.TargetOutputsArtifact].Path != "/slipramp/artifacts/applied.json" {
		t.Fatal("missing apply output set")
	}
	upload(apply, `{"host_ips":{"value":[],"sensitive":true}}`)
	queued := createManualTestRun(t, runs, consumerID, "deploy")
	if !queued.Snapshot.Inputs["auth"].Sensitive || queued.Snapshot.Inputs["hosts"].Sensitive {
		t.Fatal("consumer did not freeze per-key sensitivity")
	}
	reportExecutionOutcome(t, runs, apply, run.OutcomeSucceeded)
	reportExecutionOutcome(t, runs, first, run.OutcomeSucceeded)
	if _, err := db.ExpireArtifacts(ctx, time.Now().Add(time.Hour), 100); err != nil {
		t.Fatal(err)
	}
	latest := assertCurrent(apply.ID, 1)
	if !latest.Values["host_ips"].Sensitive || latest.Values["host_ips"].Value != nil {
		t.Fatal("the new publication did not replace the old sensitivity")
	}
	assertMissing()
	for name, want := range map[string]string{"auth": `"secret-123"`, "hosts": `["10.0.0.2"]`} {
		content, err := artifacts.OpenInput(ctx, queued.ExecutionID, name)
		if err != nil {
			t.Fatal(err)
		}
		body, readErr := io.ReadAll(content.Body)
		if err := errors.Join(readErr, content.Body.Close()); err != nil {
			t.Fatal(err)
		}
		if string(body) != want || int64(len(body)) != content.Artifact.SizeBytes ||
			*content.Artifact.SHA256 != fmt.Sprintf("%x", sha256.Sum256(body)) {
			t.Fatalf("incorrect frozen key or transfer digest for %s", name)
		}
	}
	if _, err := db.CancelRun(ctx, queued.ID, time.Now().UTC(), nil); err != nil {
		t.Fatal(err)
	}
	delete(definitions.Targets[0].Spec.Actions, "sync")
	recordRunReviewHead(t, db, repoID, "b", time.Now().UTC(), definitions, false)
	assertCurrent(uuid.Nil, 0)
	createManualTestRun(t, runs, producerID, "read")
	empty := claimTestExecution(t, db)
	upload(empty, "{}")
	reportExecutionOutcome(t, runs, empty, run.OutcomeSucceeded)
	assertCurrent(empty.ID, 0)
	if err := db.RemoveRepository(ctx, repoID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	assertCurrent(uuid.Nil, 0)
}

func TestPublishedInputsReachPlanOnly(t *testing.T) {
	ctx, _, db := openIntegrationDatabase(t)
	defer db.Close()
	runs, _ := newGitTriggerTestServices(t, db)
	repo := createRefreshHistoryRepository(t, db, "plan-inputs", time.Now().UTC())
	definitions := persistedCatalog("1.14.3")
	definitions.Targets[0].Spec.Actions = map[string]catalog.Action{
		"publish": {Intent: "reconcile", Command: []string{"./network"}, Outputs: &catalog.ActionOutputs{}},
	}
	compute := definitions.Targets[0]
	compute.Metadata.Name = "compute"
	compute.Source.Document++
	compute.Spec.Actions = map[string]catalog.Action{
		"sync": {
			Intent: "reconcile",
			Inputs: map[string]catalog.Input{
				"subnets": {TargetOutput: &catalog.TargetOutputReference{Target: "network", Key: "subnets"}},
			},
			Phases: &catalog.ActionPhases{
				Plan:  catalog.PlanPhase{Command: []string{"./plan"}},
				Apply: catalog.ApplyPhase{Command: []string{"./apply"}},
			},
		},
	}
	definitions.Targets = append(definitions.Targets, compute)
	recordRunReviewHead(t, db, repo, "a", time.Now().UTC(), definitions, false)
	transfers := artifact.NewService(artifact.Dependencies{Runs: db, Artifacts: db, Contents: planTestContents{}})
	createManualTestRun(t, runs, activeTargetID(t, db, repo, "network"), "publish")
	producer := claimTestExecution(t, db)
	uploadTestOutput(t, transfers, producer, catalog.TargetOutputsArtifact,
		`{"subnets":{"value":["a"],"sensitive":true}}`)
	reportExecutionOutcome(t, runs, producer, run.OutcomeSucceeded)
	createManualTestRun(t, runs, activeTargetID(t, db, repo, "compute"), "sync")
	plan := claimTestExecution(t, db)
	if plan.ExecutionSpec().InputMounts["subnets"] != "/slipramp/inputs/subnets" {
		t.Fatal("plan is missing its published input")
	}
	stored, err := db.GetArtifact(ctx, plan.Snapshot.Inputs["subnets"].ArtifactID)
	if err != nil || !strings.Contains(string(stored.OutputFingerprints), `"subnets"`) {
		t.Fatalf("missing persisted fingerprint: %v", err)
	}
	input, err := transfers.OpenInput(ctx, plan.ExecutionID, "subnets")
	if err != nil {
		t.Fatal(err)
	}
	value, err := io.ReadAll(input.Body)
	if err := errors.Join(err, input.Body.Close()); err != nil || string(value) != `["a"]` {
		t.Fatalf("unexpected plan input or read error: %v", err)
	}
	reportExecutionOutcome(t, runs, plan, run.OutcomeSucceeded)
	apply := claimTestExecution(t, db)
	if _, err := transfers.OpenInput(ctx, apply.ExecutionID, "subnets"); !errors.Is(err, artifact.ErrNotFound) {
		t.Fatalf("apply has access to a plan input: %v", err)
	}
}

func uploadTestOutput(t *testing.T, transfers *artifact.Service, producer run.Run, name, value string) {
	t.Helper()
	if err := transfers.Upload(t.Context(), artifact.UploadRequest{
		ExecutionID: producer.ExecutionID, Name: name, Body: strings.NewReader(value),
		SizeBytes: int64(len(value)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(value))),
	}); err != nil {
		t.Fatal(err)
	}
}
