-- +goose Up
LOCK TABLE runs IN ACCESS EXCLUSIVE MODE;

CREATE TABLE run_executions (
    id uuid PRIMARY KEY,
    run_id uuid NOT NULL REFERENCES runs (id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind = 'command'),
    phase text NOT NULL CHECK (phase IN ('queued', 'assigned', 'preparing', 'running', 'finished')),
    outcome text CHECK (outcome IN ('succeeded', 'failed', 'canceled', 'timed-out')),
    created_at timestamptz NOT NULL,
    assigned_at timestamptz,
    preparing_at timestamptz,
    started_at timestamptz,
    finished_at timestamptz,
    last_observed_at timestamptz,
    job_uid text,
    action_image_id text CHECK (length(action_image_id) BETWEEN 1 AND 2048),
    checkout_image_id text CHECK (length(checkout_image_id) BETWEEN 1 AND 2048),
    harness_image_id text CHECK (length(harness_image_id) BETWEEN 1 AND 2048),
    outcome_reason text,
    outcome_message text,
    exit_code integer CHECK (exit_code >= 0),
    UNIQUE (run_id, kind),
    CHECK ((phase = 'finished') = (outcome IS NOT NULL))
);

-- Command Jobs already use the Run UUID as their deterministic identity.
INSERT INTO run_executions (
    id, run_id, kind, phase, outcome, created_at, assigned_at, preparing_at, started_at, finished_at,
    last_observed_at, job_uid, action_image_id, checkout_image_id, harness_image_id,
    outcome_reason, outcome_message, exit_code
)
SELECT id, id, 'command', phase, outcome, created_at, assigned_at, preparing_at, started_at, finished_at,
       last_observed_at, job_uid, action_image_id, checkout_image_id, harness_image_id,
       outcome_reason, outcome_message, exit_code
FROM runs;

ALTER TABLE runs
    ADD COLUMN current_execution_kind text NOT NULL DEFAULT 'command',
    ADD CONSTRAINT runs_current_execution_fk FOREIGN KEY (id, current_execution_kind)
        REFERENCES run_executions (run_id, kind) DEFERRABLE INITIALLY DEFERRED,
    DROP COLUMN preparing_at,
    DROP COLUMN started_at,
    DROP COLUMN last_observed_at,
    DROP COLUMN job_uid,
    DROP COLUMN action_image_id,
    DROP COLUMN checkout_image_id,
    DROP COLUMN harness_image_id,
    DROP COLUMN outcome_message,
    DROP COLUMN exit_code;

CREATE VIEW run_details AS
SELECT r.*, e.preparing_at, e.started_at, e.last_observed_at, e.job_uid,
       e.action_image_id, e.checkout_image_id, e.harness_image_id, e.outcome_message, e.exit_code
FROM runs r
JOIN run_executions e ON e.run_id = r.id AND e.kind = r.current_execution_kind;

-- +goose Down
DROP VIEW run_details;
ALTER TABLE runs
    DROP COLUMN current_execution_kind,
    ADD COLUMN preparing_at timestamptz,
    ADD COLUMN started_at timestamptz,
    ADD COLUMN last_observed_at timestamptz,
    ADD COLUMN job_uid text,
    ADD COLUMN action_image_id text CONSTRAINT runs_action_image_id_valid
        CHECK (length(action_image_id) BETWEEN 1 AND 2048),
    ADD COLUMN checkout_image_id text CONSTRAINT runs_checkout_image_id_valid
        CHECK (length(checkout_image_id) BETWEEN 1 AND 2048),
    ADD COLUMN harness_image_id text CONSTRAINT runs_harness_image_id_valid
        CHECK (length(harness_image_id) BETWEEN 1 AND 2048),
    ADD COLUMN outcome_message text,
    ADD COLUMN exit_code integer CONSTRAINT runs_exit_code_valid CHECK (exit_code >= 0);

UPDATE runs r
SET preparing_at = e.preparing_at, started_at = e.started_at, last_observed_at = e.last_observed_at,
    job_uid = e.job_uid, action_image_id = e.action_image_id, checkout_image_id = e.checkout_image_id,
    harness_image_id = e.harness_image_id, outcome_message = e.outcome_message, exit_code = e.exit_code
FROM run_executions e
WHERE e.run_id = r.id AND e.kind = 'command';

DROP TABLE run_executions;
