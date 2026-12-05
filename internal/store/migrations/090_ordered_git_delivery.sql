-- +goose Up
CREATE SEQUENCE target_queue_order;
-- Keep intermediate diagnostics in branch order when they share the refresh start time.
ALTER TABLE repository_refresh_attempts ADD COLUMN range_position bigint NOT NULL DEFAULT 0;
ALTER TABLE targets ADD COLUMN strict_fifo boolean NOT NULL DEFAULT false;
ALTER TABLE repositories ADD COLUMN per_commit_git boolean NOT NULL DEFAULT false;
ALTER TABLE git_trigger_deliveries ADD COLUMN per_commit boolean NOT NULL DEFAULT false,
    ADD COLUMN strict_fifo boolean NOT NULL DEFAULT false, ADD COLUMN queue_order bigint;
ALTER TABLE runs ADD COLUMN strict_fifo boolean NOT NULL DEFAULT false, ADD COLUMN queue_order bigint;

-- Preserve existing creation order when a Target first opts in.
CREATE TEMP TABLE initial_target_queue ON COMMIT DROP AS
SELECT id, is_run, row_number() OVER (ORDER BY created_at, id) AS position FROM (
    SELECT id, created_at, true AS is_run FROM runs
    UNION ALL SELECT id, created_at, false FROM git_trigger_deliveries WHERE run_id IS NULL
) admitted;
UPDATE runs r SET queue_order = q.position FROM initial_target_queue q WHERE q.is_run AND q.id = r.id;
UPDATE git_trigger_deliveries d SET queue_order = q.position FROM initial_target_queue q WHERE NOT q.is_run AND q.id = d.id;
UPDATE git_trigger_deliveries d SET queue_order = r.queue_order FROM runs r WHERE r.id = d.run_id;
SELECT setval('target_queue_order', COALESCE(max(position), 0) + 1, false) FROM initial_target_queue;
ALTER TABLE runs ALTER COLUMN queue_order SET NOT NULL;
ALTER TABLE git_trigger_deliveries ALTER COLUMN queue_order SET NOT NULL;

-- Allocate only after locking the Target, so concurrent admissions cannot publish out of order.
-- +goose StatementBegin
CREATE FUNCTION admit_target_work() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE target_strict boolean;
BEGIN
    SELECT strict_fifo INTO STRICT target_strict FROM targets WHERE id = NEW.target_id FOR NO KEY UPDATE;
    NEW.strict_fifo := target_strict;
    IF TG_TABLE_NAME = 'runs' THEN
        IF NEW.source->>'type' = 'git' THEN
            SELECT queue_order, strict_fifo INTO NEW.queue_order, NEW.strict_fifo FROM git_trigger_deliveries
            WHERE id = (NEW.source->'git'->>'deliveryId')::uuid AND target_id = NEW.target_id;
        END IF;
    ELSE
        NEW.strict_fifo := NEW.per_commit OR target_strict;
    END IF;
    NEW.strict_fifo := coalesce(NEW.strict_fifo, target_strict);
    NEW.queue_order := coalesce(NEW.queue_order, nextval('target_queue_order'));
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER admit_run BEFORE INSERT ON runs FOR EACH ROW EXECUTE FUNCTION admit_target_work();
CREATE TRIGGER admit_git_delivery BEFORE INSERT ON git_trigger_deliveries FOR EACH ROW EXECUTE FUNCTION admit_target_work();
CREATE UNIQUE INDEX git_per_commit_identity ON git_trigger_deliveries(repository_id, catalog_revision_id,target_id,action_name,trigger_name)
    WHERE per_commit;
CREATE INDEX unfinished_run_order ON runs(target_id,queue_order) WHERE phase <> 'finished';
CREATE INDEX pending_delivery_order ON git_trigger_deliveries(target_id,queue_order)
    WHERE run_id IS NULL AND superseded_at IS NULL AND failed_at IS NULL;

CREATE VIEW strict_target_heads AS
WITH strict_targets AS (
    SELECT id FROM targets WHERE strict_fifo
    UNION SELECT target_id FROM runs WHERE strict_fifo AND phase <> 'finished'
    UNION SELECT target_id FROM git_trigger_deliveries WHERE strict_fifo
        AND run_id IS NULL AND superseded_at IS NULL AND failed_at IS NULL
), entries AS (
    SELECT r.target_id, r.queue_order, r.id AS run_id, NULL::uuid AS delivery_id,
           (r.phase <> 'queued' OR r.current_execution_kind = 'apply') AS started
    FROM runs r JOIN strict_targets t ON t.id = r.target_id WHERE r.phase <> 'finished'
    UNION ALL
    SELECT d.target_id, d.queue_order, NULL::uuid, d.id, false
    FROM git_trigger_deliveries d JOIN strict_targets t ON t.id = d.target_id
    WHERE d.run_id IS NULL AND d.superseded_at IS NULL AND d.failed_at IS NULL
)
SELECT DISTINCT ON (target_id) target_id, run_id, delivery_id FROM entries
ORDER BY target_id, started DESC, queue_order;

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
      AND NOT EXISTS (SELECT FROM strict_target_heads h
                      WHERE h.target_id = queued.target_id AND h.run_id IS DISTINCT FROM queued.id)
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
      AND (queued.current_execution_kind = 'apply' OR (
          SELECT count(*) FROM target_run_occupants occupied WHERE occupied.target_id = queued.target_id
      ) < target_state.maximum_active_runs);
$$;
-- +goose StatementEnd
DROP VIEW strict_target_heads;
DROP TRIGGER admit_run ON runs;
DROP TRIGGER admit_git_delivery ON git_trigger_deliveries;
DROP FUNCTION admit_target_work();
ALTER TABLE runs DROP COLUMN strict_fifo, DROP COLUMN queue_order;
ALTER TABLE git_trigger_deliveries DROP COLUMN strict_fifo, DROP COLUMN queue_order, DROP COLUMN per_commit;
ALTER TABLE targets DROP COLUMN strict_fifo;
ALTER TABLE repositories DROP COLUMN per_commit_git;
ALTER TABLE repository_refresh_attempts DROP COLUMN range_position;
DROP SEQUENCE target_queue_order;
