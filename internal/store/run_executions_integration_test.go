package store

import (
	"io/fs"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/slipramp/slipramp/internal/run"
)

func TestRunExecutionMigrationPreservesJobHistoryIntegration(t *testing.T) {
	ctx, _, db := openIntegrationDatabase(t)
	defer db.Close()

	first, queued := createCapacityTestRuns(t, ctx, db)
	active := first
	active.ID = uuid.New()
	if _, err := db.CreateRun(ctx, active, nil); err != nil {
		t.Fatal(err)
	}
	migrations, err := fs.Sub(embeddedMigrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	adapter := stdlib.OpenDBFromPool(db.pool)
	defer func() {
		if err := adapter.Close(); err != nil {
			t.Error(err)
		}
	}()
	provider, err := goose.NewProvider(goose.DialectPostgres, adapter, migrations, goose.WithTableName(migrationTable))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 87); err != nil {
		t.Fatal(err)
	}

	_, err = db.pool.Exec(ctx, `UPDATE runs
		SET phase = 'finished', outcome = 'failed', outcome_reason = 'ProcessExited', outcome_message = 'command failed',
		    assigned_at = created_at + interval '1 minute', preparing_at = created_at + interval '2 minutes',
		    started_at = created_at + interval '3 minutes', finished_at = created_at + interval '4 minutes',
		    last_observed_at = created_at + interval '5 minutes', job_uid = 'job-uid', exit_code = 42,
		    action_image_id = 'action-image', checkout_image_id = 'checkout-image', harness_image_id = 'harness-image'
		WHERE id = $1`, first.ID)
	if err != nil {
		t.Fatal(err)
	}

	_, err = db.pool.Exec(ctx, `UPDATE runs SET phase = 'assigned', assigned_at = created_at + interval '1 minute'
		WHERE id = $1`, active.ID)
	if err != nil {
		t.Fatal(err)
	}

	// Compare all fields, including NULLs on the queued Run and distinct completion and observation times.
	var original string
	if err := db.pool.QueryRow(ctx, `SELECT jsonb_agg(to_jsonb(r) ORDER BY id)::text FROM runs r`).Scan(&original); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(ctx, 88); err != nil {
		t.Fatal(err)
	}
	var migrated string
	if err := db.pool.QueryRow(ctx, `
		SELECT jsonb_agg(to_jsonb(d) - 'current_execution_kind' ORDER BY id)::text FROM run_details d`,
	).Scan(&migrated); err != nil {
		t.Fatal(err)
	}
	if migrated != original {
		t.Fatalf("migrated Run history differs from original:\n%s\nwant:\n%s", migrated, original)
	}
	assertCommandExecutionLifecycle(t, db, first.ID)
	assertCommandExecutionLifecycle(t, db, queued.ID)
	assertCommandExecutionLifecycle(t, db, active.ID)

	if _, err := provider.DownTo(ctx, 87); err != nil {
		t.Fatal(err)
	}
	var restored string
	if err := db.pool.QueryRow(ctx, `SELECT jsonb_agg(to_jsonb(r) ORDER BY id)::text FROM runs r`).Scan(&restored); err != nil {
		t.Fatal(err)
	}
	if restored != original {
		t.Fatal("rollback lost historical Job metadata")
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatal(err)
	}

	redelivered, err := db.GetAssignedRunForCluster(ctx, active.ClusterName)
	if err != nil || redelivered.ID != active.ID {
		t.Fatalf("redeliver pre-upgrade assignment: got Run %s, error %v", redelivered.ID, err)
	}

	before, err := db.GetRun(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	replayedAt := before.LastObservedAt.Add(time.Minute)
	if err := db.ApplyRunObservation(ctx, run.Observation{
		ExecutionID: first.ExecutionID, ClusterName: first.ClusterName, Phase: run.PhaseFinished,
		JobUID: before.JobUID, Outcome: before.Outcome, ObservedAt: replayedAt,
	}); err != nil {
		t.Fatalf("replay pre-upgrade terminal observation: %v", err)
	}
	after, err := db.GetRun(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.LastObservedAt == nil || !after.LastObservedAt.Equal(replayedAt) {
		t.Fatal("terminal redelivery did not refresh observation time")
	}
	before.LastObservedAt = after.LastObservedAt
	if !reflect.DeepEqual(before, after) {
		t.Fatal("terminal redelivery changed the migrated Job result")
	}
}

func assertCommandExecutionLifecycle(t *testing.T, db *Database, id uuid.UUID) {
	t.Helper()
	var matches bool
	err := db.pool.QueryRow(t.Context(), `
		SELECT e.id = r.id AND
		    (e.phase, e.outcome, e.outcome_reason, e.created_at, e.assigned_at, e.finished_at)
		    IS NOT DISTINCT FROM (r.phase, r.outcome, r.outcome_reason, r.created_at, r.assigned_at, r.finished_at)
		FROM runs r JOIN run_executions e ON e.run_id = r.id AND e.kind = 'command'
		WHERE r.id = $1`, id).Scan(&matches)
	if err != nil || !matches {
		t.Fatalf("Run %s and command execution lifecycle differ: %v", id, err)
	}
}
