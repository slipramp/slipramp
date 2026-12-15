package store

import (
	"reflect"
	"testing"
	"time"

	"github.com/slipramp/slipramp/internal/run"
)

func TestPreparationDiagnosticIntegration(t *testing.T) {
	ctx, _, db := openIntegrationDatabase(t)
	defer db.Close()
	createCapacityTestRuns(t, ctx, db)
	first := claimTestExecution(t, db)
	second := claimTestExecution(t, db)
	now := time.Now().UTC()
	missing := &run.PreparationDiagnostic{
		Container: new("action"), Reason: "CreateContainerConfigError", ObservedAt: now,
		Message: `Secret "aws-iam" in namespace "slipramp-dev-runs" was not found.`,
	}
	pull := &run.PreparationDiagnostic{
		Container: new("checkout"), Reason: "ErrImagePull", ObservedAt: now.Add(time.Second),
		Message: run.PreparationMessage("ErrImagePull"),
	}
	report := func(r run.Run, observation run.Observation, want *run.PreparationDiagnostic) run.Run {
		t.Helper()
		observation.ExecutionID = r.ExecutionID
		observation.ClusterName = r.ClusterName
		observation.JobUID = new(r.ExecutionID.String())
		observation.ObservedAt = time.Now().UTC()
		if err := db.ApplyRunObservation(ctx, observation); err != nil {
			t.Fatal(err)
		}
		got := getTestRun(t, db, r.ID)
		if !reflect.DeepEqual(got.PreparationDiagnostic, want) {
			t.Fatalf("%s diagnostic = %#v, want %#v", got.Phase, got.PreparationDiagnostic, want)
		}
		return got
	}

	preparing := run.Observation{Phase: run.PhasePreparing, PreparationDiagnostic: pull}
	got := report(first, preparing, pull)
	if got.OutcomeReason != nil || got.OutcomeMessage != nil || got.Outcome != nil {
		t.Fatal("preparation set terminal details")
	}
	report(first, run.Observation{Phase: run.PhasePreparing}, nil)
	report(first, preparing, pull)
	report(first, run.Observation{Phase: run.PhasePreparing, PreparationDiagnostic: missing}, missing)
	report(second, preparing, pull)
	report(second, run.Observation{Phase: run.PhaseRunning}, nil)

	timeout := run.Observation{
		Phase: run.PhaseFinished, Outcome: new(run.OutcomeTimedOut), Reason: new("DeadlineExceeded"),
		Message: new("Job was active longer than specified deadline"),
	}
	got = report(first, timeout, missing)
	if got.OutcomeReason == nil || *got.OutcomeReason != *timeout.Reason ||
		got.OutcomeMessage == nil || *got.OutcomeMessage != *timeout.Message {
		t.Fatal("preparation diagnostic replaced the terminal result")
	}
	report(second, timeout, nil)
	timeout.PreparationDiagnostic = pull
	report(first, timeout, missing)
	timeout.PreparationDiagnostic = nil
	timeout.ExitCode = new(int32(137))
	if got := report(first, timeout, missing); got.ExitCode != nil {
		t.Fatal("duplicate timeout attached an Action exit code to a preparation failure")
	}
}
