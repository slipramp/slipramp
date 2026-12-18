package store

import (
	"errors"
	"testing"
	"time"

	"github.com/slipramp/slipramp/internal/artifact"
	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/run"
	"github.com/slipramp/slipramp/internal/runreport/infrastructure"
)

func TestTargetDependencyPresence(t *testing.T) {
	ctx, _, db := openIntegrationDatabase(t)
	defer db.Close()

	repo := createRefreshHistoryRepository(t, db, "dependency-presence", time.Now().UTC())
	defs := persistedCatalog("1.14.3")
	consumer := defs.Targets[0]
	consumer.Metadata.Name = "hosts"
	consumer.Source.Document = 4
	consumer.Spec.Actions = map[string]catalog.Action{
		"deploy": {
			Intent:    "reconcile",
			Command:   []string{"./deploy"},
			DependsOn: []catalog.ActionDependency{{Target: "network", Action: "preview"}},
		},
	}
	independent := defs.Targets[0]
	independent.Metadata.Name = "storage"
	independent.Source.Document = 5
	defs.Targets = append(defs.Targets, consumer, independent)
	recordRunReviewHead(t, db, repo, "a", time.Now().UTC(), defs, false)

	check := func(name string, want bool) {
		t.Helper()
		target, err := db.GetTarget(ctx, activeTargetID(t, db, repo, name))
		if err != nil {
			t.Fatal(err)
		}
		if target.HasDependencies != want {
			t.Errorf("%s has dependencies = %v, want %v", name, target.HasDependencies, want)
		}
	}
	check("network", true)
	check("hosts", true)
	check("storage", false)

	// A producer with only downstream links must be able to load its Dependencies tab.
	links, err := db.GetTargetDependencies(ctx, activeTargetID(t, db, repo, "network"))
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 || links[0].Consumer != "hosts" || links[0].Action != "deploy" || links[0].Status != "missing" {
		t.Fatalf("network downstream dependencies = %+v", links)
	}

	defs.Targets = defs.Targets[:1]
	recordRunReviewHead(t, db, repo, "b", time.Now().UTC(), defs, false)
	check("network", false)
}

func TestTargetDependencyDeliveries(t *testing.T) {
	ctx, _, db := openIntegrationDatabase(t)
	defer db.Close()
	runs, dispatcher := newGitTriggerTestServices(t, db)
	objects := artifact.NewService(artifact.Dependencies{Runs: db, Artifacts: db, Contents: planTestContents{}})
	repo := createRefreshHistoryRepository(t, db, "dependencies", time.Now().UTC())
	defs := persistedCatalog("1.14.3")
	git := catalog.Trigger{Name: "on-change", Git: &catalog.GitTrigger{}}
	producer := defs.Targets[0]
	producer.Spec.Actions = map[string]catalog.Action{
		"apply": {Intent: "reconcile", Command: []string{"./apply"}, Outputs: &catalog.ActionOutputs{}, Triggers: []catalog.Trigger{git}},
	}
	storage := producer
	storage.Metadata.Name = "storage"
	storage.Source.Document = 4
	storage.Spec.Actions = map[string]catalog.Action{
		"apply": {Intent: "reconcile", Command: []string{"./apply"}, Triggers: []catalog.Trigger{git},
			Artifacts: map[string]catalog.Artifact{"mounts": {Publish: true}}},
	}
	consumer := producer
	consumer.Metadata.Name = "hosts"
	consumer.Source.Document = 5
	consumer.Spec.Actions = map[string]catalog.Action{
		"deploy": {Intent: "reconcile", Command: []string{"./deploy"},
			Inputs: map[string]catalog.Input{
				"hosts": {TargetOutput: &catalog.TargetOutputReference{Target: "network", Key: "inventory"}},
				"paths": {TargetOutput: &catalog.TargetOutputReference{Target: "storage", Action: "apply", Name: "mounts"}},
			},
			Triggers: []catalog.Trigger{git, {Name: "on-input", Dependency: &catalog.DependencyTrigger{Inputs: []string{"hosts", "paths"}}}},
		},
	}
	last := producer
	last.Metadata.Name = "monitoring"
	last.Source.Document = 6
	last.Spec.Actions = map[string]catalog.Action{
		"configure": {Intent: "reconcile", Command: []string{"./configure"},
			DependsOn: []catalog.ActionDependency{{Target: "hosts", Action: "deploy"}},
			Triggers:  []catalog.Trigger{{Name: "after-deploy", Dependency: &catalog.DependencyTrigger{Targets: []string{"hosts"}}}},
		},
	}
	defs.Targets = []catalog.Target{consumer, producer, storage, last}
	recordRunReviewHead(t, db, repo, "a", time.Now().UTC(), defs, false)
	networkID := activeTargetID(t, db, repo, "network")
	storageID := activeTargetID(t, db, repo, "storage")
	hostsID := activeTargetID(t, db, repo, "hosts")
	monitorID := activeTargetID(t, db, repo, "monitoring")
	dispatch := func(want bool) {
		t.Helper()
		if processed, err := dispatcher.ProcessNext(ctx); err != nil || processed != want {
			t.Fatalf("dispatch = %v, %v, want %v", processed, err, want)
		}
	}
	status := func(input, want string) {
		t.Helper()
		rows, err := db.GetTargetDependencies(ctx, hostsID)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if row.Input == input && row.Status == want {
				return
			}
		}
		t.Fatalf("expected %s %s, got %+v", input, want, rows)
	}
	status("hosts", "missing")
	_, err := runs.CreateRun(ctx, run.CreateRequest{TargetID: monitorID, ActionName: "configure", Source: run.Source{Type: run.SourceTypeManual}})
	if !errors.Is(err, run.ErrInvalidInputs) {
		t.Fatalf("missing ordering dependency: %v", err)
	}
	recordRunReviewHead(t, db, repo, "b", time.Now().UTC(), defs, true)
	status("hosts", "waiting")
	dispatch(true)
	dispatch(true)
	dispatch(false)
	first, second := claimTestExecution(t, db), claimTestExecution(t, db)
	if first.TargetID != networkID {
		first, second = second, first
	}
	if first.TargetID != networkID || second.TargetID != storageID {
		t.Fatal("dependent work admitted too early")
	}
	const original = `{"inventory":{"value":{"a":1,"b":2},"sensitive":true}}`
	uploadTestOutput(t, objects, first, catalog.TargetOutputsArtifact, original)
	reportExecutionOutcome(t, runs, first, run.OutcomeSucceeded)
	dispatch(false)
	reportExecutionOutcome(t, runs, second, run.OutcomeFailed)
	status("paths", "blocked")
	dispatch(false)
	createManualTestRun(t, runs, storageID, "apply")
	recovered := claimTestExecution(t, db)
	uploadTestOutput(t, objects, recovered, "mounts", "/data")
	reportExecutionOutcome(t, runs, recovered, run.OutcomeSucceeded)
	dispatch(true)
	dispatch(false)
	initial := claimTestExecution(t, db)
	if initial.Source.Git == nil || initial.TargetID != hostsID || initial.Snapshot.Inputs["paths"].ProducerRunID != recovered.ID ||
		initial.Snapshot.Inputs["hosts"].ProducerRunID != first.ID {
		t.Fatal("expected one Git Run with both publications")
	}
	reportExecutionOutcome(t, runs, initial, run.OutcomeSucceeded)
	status("hosts", "current")
	dispatch(true)
	monitor := claimTestExecution(t, db)
	if monitor.TargetID != monitorID || monitor.Source.Dependency == nil || monitor.Source.Dependency.ProducerRunID != initial.ID {
		t.Fatal("ordering-only trigger did not retain the upstream Run")
	}
	reportExecutionOutcome(t, runs, monitor, run.OutcomeSucceeded)
	dispatch(false)

	publish := func(body string) run.Run {
		t.Helper()
		createManualTestRun(t, runs, networkID, "apply")
		r := claimTestExecution(t, db)
		uploadTestOutput(t, objects, r, catalog.TargetOutputsArtifact, body)
		reportExecutionOutcome(t, runs, r, run.OutcomeSucceeded)
		return r
	}
	publish(`{"inventory":{"value":{"b":2,"a":1},"sensitive":true},"other":{"value":true,"sensitive":false}}`)
	status("hosts", "current")
	dispatch(false)
	publish("{}")
	status("hosts", "missing")
	dispatch(false)
	changed := publish(original)
	reportExecutionOutcome(t, runs, changed, run.OutcomeSucceeded)
	updated := publish(`{"inventory":{"value":{"a":3},"sensitive":true}}`)
	status("hosts", "outdated")
	dispatch(true)
	dispatch(false)
	deploy := claimTestExecution(t, db)
	if deploy.Source.Dependency == nil || deploy.Source.Dependency.ProducerRunID != changed.ID ||
		deploy.Snapshot.Inputs["hosts"].ProducerRunID != updated.ID || !deploy.Snapshot.Inputs["hosts"].Sensitive {
		t.Fatal("coalesced delivery did not bind latest publication or retain trigger cause")
	}
	history, err := runs.ListRuns(ctx, run.RunListFilter{SourceType: run.SourceTypeDependency, TriggerName: "on-input"})
	if err != nil || history.Total != 1 {
		t.Fatalf("filtered dependency history = %d, %v", history.Total, err)
	}
}

func TestTargetDependencyAlwaysReviewAndRetirement(t *testing.T) {
	ctx, _, db := openIntegrationDatabase(t)
	defer db.Close()
	runs, dispatcher := newGitTriggerTestServices(t, db)
	objects := artifact.NewService(artifact.Dependencies{Runs: db, Artifacts: db, Contents: planTestContents{}})
	repo := createRefreshHistoryRepository(t, db, "always", time.Now().UTC())
	defs := persistedCatalog("1.14.3")
	defs.Targets[0].Spec.Actions = map[string]catalog.Action{
		"publish": {Intent: "operation", Command: []string{"./export"}, Outputs: &catalog.ActionOutputs{}},
	}
	consumer := defs.Targets[0]
	consumer.Metadata.Name = "servers"
	consumer.Source.Document = 4
	deploy := catalog.Action{
		Intent: "reconcile", Command: []string{"./deploy"},
		Inputs: map[string]catalog.Input{"inventory": {TargetOutput: &catalog.TargetOutputReference{Target: "network", Key: "hosts"}}},
		Triggers: []catalog.Trigger{{Name: "always", Review: catalog.ReviewRequired, Dependency: &catalog.DependencyTrigger{
			Inputs: []string{"inventory"}, Always: true,
		}}},
	}
	consumer.Spec.Actions = map[string]catalog.Action{"deploy": deploy}
	defs.Targets = append(defs.Targets, consumer)
	recordRunReviewHead(t, db, repo, "a", time.Now().UTC(), defs, false)
	id := activeTargetID(t, db, repo, "network")
	publish := func() {
		t.Helper()
		createManualTestRun(t, runs, id, "publish")
		r := claimTestExecution(t, db)
		uploadTestOutput(t, objects, r, catalog.TargetOutputsArtifact, `{"hosts":{"value":[],"sensitive":false}}`)
		reportExecutionOutcome(t, runs, r, run.OutcomeSucceeded)
	}
	for range 2 {
		publish()
		if processed, err := dispatcher.ProcessNext(ctx); !processed || err != nil {
			t.Fatalf("dispatch = %v, %v", processed, err)
		}
		requireNoRunAssignment(t, db)
		latest, err := runs.ListRuns(ctx, run.RunListFilter{SourceType: run.SourceTypeDependency, Limit: 1})
		if err != nil || len(latest.Items) != 1 || latest.Items[0].Review.State != run.ReviewStatePending {
			t.Fatalf("expected a new review request, got %v", err)
		}
		if _, err := db.CancelRun(ctx, latest.Items[0].ID, time.Now().UTC(), nil); err != nil {
			t.Fatal(err)
		}
	}
	publish()
	deploy.Triggers = nil
	consumer.Spec.Actions["deploy"] = deploy
	recordRunReviewHead(t, db, repo, "b", time.Now().UTC(), defs, false)
	if processed, err := dispatcher.ProcessNext(ctx); processed || err != nil {
		t.Fatalf("retired trigger = %v, %v", processed, err)
	}
	publish()
	if processed, err := dispatcher.ProcessNext(ctx); processed || err != nil {
		t.Fatalf("passive input triggered work: %v, %v", processed, err)
	}
}

// A and C match the Git change. B is only triggered by a publication from A.
// C must not bind B's old publication while A is still waiting to run.
func TestTargetDependencyChain(t *testing.T) {
	ctx, _, db := openIntegrationDatabase(t)
	defer db.Close()
	runs, dispatcher := newGitTriggerTestServices(t, db)
	objects := artifact.NewService(artifact.Dependencies{Runs: db, Artifacts: db, Contents: planTestContents{}})
	repo := createRefreshHistoryRepository(t, db, "chain", time.Now().UTC())
	defs := persistedCatalog("1.14.3")
	root := defs.Targets[0]
	compute, baseline := root, root
	compute.Metadata.Name = "compute"
	compute.Source.Document = 4
	baseline.Metadata.Name = "baseline"
	baseline.Source.Document = 5
	git := catalog.Trigger{Name: "on-change", Git: &catalog.GitTrigger{}}
	root.Spec.Actions = map[string]catalog.Action{
		"apply": {Intent: "reconcile", Command: []string{"./apply"}, Outputs: &catalog.ActionOutputs{}, Triggers: []catalog.Trigger{git}},
	}
	compute.Spec.Actions = map[string]catalog.Action{
		"apply": {
			Intent:  "reconcile",
			Inputs:  map[string]catalog.Input{"subnets": {TargetOutput: &catalog.TargetOutputReference{Target: "network", Key: "subnets"}}},
			Outputs: &catalog.ActionOutputs{},
			Phases: &catalog.ActionPhases{
				Plan: catalog.PlanPhase{
					Command: []string{"./plan"},
					Artifacts: map[string]catalog.Artifact{
						"report": {MediaType: infrastructure.OpenTofuPlanMediaType, Sensitive: true},
					},
				},
				Apply: catalog.ApplyPhase{Command: []string{"./apply"}},
			},
			Triggers: []catalog.Trigger{{Name: "on-subnet", Dependency: &catalog.DependencyTrigger{Inputs: []string{"subnets"}}}},
		},
	}
	baseline.Spec.Actions = map[string]catalog.Action{
		"deploy": {
			Intent: "reconcile", Command: []string{"./deploy"},
			Inputs:   map[string]catalog.Input{"hosts": {TargetOutput: &catalog.TargetOutputReference{Target: "compute", Key: "hosts"}}},
			Triggers: []catalog.Trigger{git},
		},
	}
	defs.Targets = []catalog.Target{baseline, compute, root}
	recordRunReviewHead(t, db, repo, "a", time.Now().UTC(), defs, false)
	dispatch := func(want bool) {
		t.Helper()
		if processed, err := dispatcher.ProcessNext(ctx); err != nil || processed != want {
			t.Fatalf("dispatch = %v, %v, want %v", processed, err, want)
		}
	}
	var lastApply run.Run
	for _, head := range []string{"b", "c", "d"} {
		recordRunReviewHead(t, db, repo, head, time.Now().UTC(), defs, true)
		if head == "c" {
			baselineID := activeTargetID(t, db, repo, "baseline")
			deps, err := db.GetTargetDependencies(ctx, baselineID)
			if err != nil || len(deps) != 1 || deps[0].Status != "waiting" {
				t.Fatalf("expected baseline to wait on the pending network change: %+v, %v", deps, err)
			}
		}
		dispatch(true)
		dispatch(false)
		network := claimTestExecution(t, db)
		if network.TargetName != "network" {
			t.Fatalf("first Run = %s", network.TargetName)
		}
		uploadTestOutput(t, objects, network, catalog.TargetOutputsArtifact, `{"subnets":{"value":"`+head+`","sensitive":false}}`)
		reportExecutionOutcome(t, runs, network, run.OutcomeSucceeded)
		dispatch(true)
		dispatch(false)
		plan := claimTestExecution(t, db)
		if plan.ExecutionKind != run.ExecutionPlan || plan.Snapshot.Inputs["subnets"].ProducerRunID != network.ID {
			t.Fatal("plan used the wrong upstream Run")
		}
		if head == "d" {
			// A no-op releases baseline with the previous apply's output set.
			uploadTestOutput(t, objects, plan, "report", `{"format_version":"1.2","resource_changes":[]}`)
			reportExecutionOutcome(t, runs, plan, run.OutcomeSucceeded)
		} else {
			const changed = `{"format_version":"1.2","output_changes":{"hosts":{"actions":["update"]}}}`
			uploadTestOutput(t, objects, plan, "report", changed)
			reportExecutionOutcome(t, runs, plan, run.OutcomeSucceeded)
			dispatch(false)
			lastApply = claimTestExecution(t, db)
			hosts := `{"hosts":{"value":["` + head + `"],"sensitive":false}}`
			uploadTestOutput(t, objects, lastApply, catalog.TargetOutputsArtifact, hosts)
			reportExecutionOutcome(t, runs, lastApply, run.OutcomeSucceeded)
		}
		dispatch(true)
		deploy := claimTestExecution(t, db)
		if deploy.TargetName != "baseline" || deploy.Snapshot.Inputs["hosts"].ProducerRunID != lastApply.ID {
			t.Fatal("baseline did not bind compute's latest publication")
		}
		reportExecutionOutcome(t, runs, deploy, run.OutcomeSucceeded)
		dispatch(false)
	}
}
