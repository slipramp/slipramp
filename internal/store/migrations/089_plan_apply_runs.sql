-- +goose Up
ALTER TABLE run_executions DROP CONSTRAINT run_executions_kind_check,
    ADD CONSTRAINT run_executions_kind_check CHECK (kind IN ('command','plan','apply'));
ALTER TABLE runs DROP CONSTRAINT runs_review_git_source,
    ADD CONSTRAINT runs_review_source CHECK (
        review_state = 'not-required' OR source->>'type' = 'git' OR current_execution_kind = 'apply'
    );

ALTER TABLE artifacts ADD COLUMN execution_kind text NOT NULL DEFAULT 'command',
    ADD FOREIGN KEY (run_id, execution_kind) REFERENCES run_executions (run_id, kind);
ALTER TABLE run_artifact_inputs ADD COLUMN execution_kind text NOT NULL DEFAULT 'command',
    ADD FOREIGN KEY (run_id, execution_kind) REFERENCES run_executions (run_id, kind),
    ADD COLUMN sha256 text;
UPDATE run_artifact_inputs i SET sha256 = a.sha256 FROM artifacts a WHERE i.artifact_id = a.id;
ALTER TABLE run_artifact_inputs ALTER COLUMN sha256 SET NOT NULL;

CREATE VIEW target_run_occupants AS
SELECT id, target_id, assigned_at FROM runs
WHERE phase IN ('assigned','preparing','running') OR (current_execution_kind = 'apply' AND phase = 'queued');

CREATE OR REPLACE VIEW run_details AS
SELECT r.*, e.preparing_at, e.started_at, e.last_observed_at, e.job_uid,
       e.action_image_id, e.checkout_image_id, e.harness_image_id, e.outcome_message, e.exit_code, e.id AS execution_id
FROM runs r
JOIN run_executions e ON e.run_id = r.id AND e.kind = r.current_execution_kind;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION run_server_gate_checks(checked_at timestamptz)
RETURNS TABLE(run_id uuid, scope_id uuid, gate_type text, version bigint, passing boolean, overridden boolean)
LANGUAGE sql STABLE AS $$
    SELECT r.id, c.scope_id, c.gate_type, c.version, c.passing,
        EXISTS (SELECT FROM server_gate_overrides o WHERE o.subject_type = 'run' AND o.subject_id = r.id
                AND (o.scope_id, o.gate_type, o.version) = (c.scope_id, c.gate_type, c.version))
    FROM runs r JOIN current_server_gate_checks(checked_at) c ON c.kind = 'global' OR c.target_id = r.target_id
    WHERE r.phase = 'queued' AND r.current_execution_kind <> 'plan' AND r.snapshot #>> '{action,Intent}' IN ('operation','reconcile');
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION assignable_cluster_runs(wanted_cluster text, cluster_limit integer, placement_limits jsonb,
    process_id uuid, checked_at timestamptz)
RETURNS TABLE(run_id uuid) LANGUAGE sql STABLE AS $$
WITH active_runs AS (
    SELECT active.placement_name
    FROM runs AS active
    WHERE active.cluster_name = wanted_cluster
      AND active.phase IN ('assigned', 'preparing', 'running')
)
    SELECT queued.id
    FROM runs AS queued
    JOIN targets AS target_state
      ON target_state.id = queued.target_id
    WHERE queued.cluster_name = wanted_cluster
      AND queued.phase = 'queued'
      AND queued.review_state IN ('not-required', 'approved')
      AND queued.id NOT IN (
          SELECT run_id FROM runs_awaiting_gates(process_id, checked_at)
      )
      AND (
          SELECT count(*)
          FROM active_runs
      ) < cluster_limit
      AND (
          NOT (placement_limits ? queued.placement_name)
          OR COALESCE((
              SELECT count(*)
              FROM active_runs
              WHERE placement_name = queued.placement_name
          ), 0) < (placement_limits ->> queued.placement_name)::bigint
      )
      AND (queued.current_execution_kind = 'apply' OR (
          SELECT count(*) FROM target_run_occupants occupied WHERE occupied.target_id = queued.target_id
      ) < target_state.maximum_active_runs);
$$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION assignable_cluster_runs(wanted_cluster text, cluster_limit integer, placement_limits jsonb,
    process_id uuid, checked_at timestamptz)
RETURNS TABLE(run_id uuid) LANGUAGE sql STABLE AS $$
WITH active_runs AS (
    SELECT active.placement_name
    FROM runs AS active
    WHERE active.cluster_name = wanted_cluster
      AND active.phase IN ('assigned', 'preparing', 'running')
)
    SELECT queued.id
    FROM runs AS queued
    JOIN targets AS target_state
      ON target_state.id = queued.target_id
    WHERE queued.cluster_name = wanted_cluster
      AND queued.phase = 'queued'
      AND queued.review_state IN ('not-required', 'approved')
      AND queued.id NOT IN (
          SELECT run_id FROM runs_awaiting_gates(process_id, checked_at)
      )
      AND (
          SELECT count(*)
          FROM active_runs
      ) < cluster_limit
      AND (
          NOT (placement_limits ? queued.placement_name)
          OR COALESCE((
              SELECT count(*)
              FROM active_runs
              WHERE placement_name = queued.placement_name
          ), 0) < (placement_limits ->> queued.placement_name)::bigint
      )
      AND (
          SELECT count(*)
          FROM runs AS active
          WHERE active.target_id = queued.target_id
            AND active.phase IN ('assigned', 'preparing', 'running')
      ) < target_state.maximum_active_runs;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION run_server_gate_checks(checked_at timestamptz)
RETURNS TABLE(run_id uuid, scope_id uuid, gate_type text, version bigint, passing boolean, overridden boolean)
LANGUAGE sql STABLE AS $$
    SELECT r.id, c.scope_id, c.gate_type, c.version, c.passing,
        EXISTS (SELECT FROM server_gate_overrides o WHERE o.subject_type = 'run' AND o.subject_id = r.id
                AND (o.scope_id, o.gate_type, o.version) = (c.scope_id, c.gate_type, c.version))
    FROM runs r JOIN current_server_gate_checks(checked_at) c ON c.kind = 'global' OR c.target_id = r.target_id
    WHERE r.phase = 'queued' AND r.snapshot #>> '{action,Intent}' IN ('operation','reconcile');
$$;
-- +goose StatementEnd

DROP VIEW target_run_occupants;
DROP VIEW run_details;
CREATE VIEW run_details AS
SELECT r.*, e.preparing_at, e.started_at, e.last_observed_at, e.job_uid,
       e.action_image_id, e.checkout_image_id, e.harness_image_id, e.outcome_message, e.exit_code
FROM runs r
JOIN run_executions e ON e.run_id = r.id AND e.kind = r.current_execution_kind;

ALTER TABLE run_artifact_inputs DROP COLUMN sha256, DROP COLUMN execution_kind;
ALTER TABLE artifacts DROP COLUMN execution_kind;
ALTER TABLE runs DROP CONSTRAINT runs_review_source,
    ADD CONSTRAINT runs_review_git_source CHECK (review_state = 'not-required' OR source->>'type' = 'git');
ALTER TABLE run_executions DROP CONSTRAINT run_executions_kind_check,
    ADD CONSTRAINT run_executions_kind_check CHECK (kind = 'command');
