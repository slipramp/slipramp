-- name: CreateGitTriggerDelivery :exec
INSERT INTO git_trigger_deliveries (
    id,
    target_id,
    repository_id,
    catalog_revision_id,
    target_name,
    action_name,
    trigger_name,
    per_commit,
    review_required,
    parameters,
    created_at,
    next_attempt_at
) SELECT
    sqlc.arg(id),
    targets.id,
    sqlc.arg(repository_id),
    sqlc.arg(catalog_revision_id),
    sqlc.arg(target_name),
    sqlc.arg(action_name),
    sqlc.arg(trigger_name),
    sqlc.arg(per_commit),
    sqlc.arg(review_required),
    sqlc.arg(parameters),
    sqlc.arg(created_at),
    sqlc.arg(created_at)
FROM targets
WHERE targets.repository_id = sqlc.arg(repository_id)
  AND targets.name = sqlc.arg(target_name)
  AND (sqlc.arg(per_commit) OR targets.archived_at IS NULL)
ON CONFLICT (repository_id, catalog_revision_id, target_id, action_name, trigger_name) WHERE per_commit
DO NOTHING;

-- name: GetEligibleGitTriggerDelivery :one
SELECT *
FROM git_trigger_deliveries
-- StatePendingEligible: no durable outcome and the retry boundary is due.
WHERE run_id IS NULL
  AND superseded_at IS NULL
  AND failed_at IS NULL
  AND next_attempt_at <= sqlc.arg(attempted_at)
  AND (per_commit OR NOT EXISTS (
      SELECT FROM blocked_dependency_actions b
      WHERE b.target_id = git_trigger_deliveries.target_id AND b.action_name = git_trigger_deliveries.action_name
  ))
ORDER BY created_at, queue_order, id
LIMIT 1;

-- name: GetGitTriggerDelivery :one
SELECT *
FROM git_trigger_deliveries
WHERE id = sqlc.arg(id);

-- name: LinkGitTriggerRun :execrows
UPDATE git_trigger_deliveries
SET run_id = sqlc.arg(run_id)
WHERE id = sqlc.arg(id)
  AND repository_id = sqlc.arg(repository_id)
  AND target_id = sqlc.arg(target_id)
  AND catalog_revision_id = sqlc.arg(catalog_revision_id)
  AND target_name = sqlc.arg(target_name)
  AND action_name = sqlc.arg(action_name)
  AND trigger_name = sqlc.arg(trigger_name)
  AND producer_run_id IS NOT DISTINCT FROM sqlc.narg(producer_run_id)::uuid
  AND review_required = sqlc.arg(review_required)
  AND superseded_at IS NULL
  AND failed_at IS NULL
  AND (run_id = sqlc.arg(run_id) OR (
      run_id IS NULL AND next_attempt_at <= sqlc.arg(attempted_at)
  ));

-- name: RecordGitTriggerDeliveryFailure :one
UPDATE git_trigger_deliveries
SET failure_count = failure_count + 1,
    diagnostic = sqlc.arg(diagnostic),
    next_attempt_at = sqlc.arg(attempted_at)::timestamptz + make_interval(secs =>
        LEAST(sqlc.arg(max_delay_seconds)::double precision,
              sqlc.arg(initial_delay_seconds)::double precision * power(2, failure_count))),
    failed_at = CASE WHEN sqlc.arg(permanent)::boolean
                          OR failure_count + 1 >= sqlc.arg(failure_limit)::integer
        THEN sqlc.arg(attempted_at)::timestamptz ELSE NULL END
WHERE id = sqlc.arg(id)
  AND run_id IS NULL AND superseded_at IS NULL AND failed_at IS NULL
  AND failure_count = sqlc.arg(expected_failure_count)
  AND failure_count < sqlc.arg(failure_limit)::integer
  AND next_attempt_at <= sqlc.arg(attempted_at)
RETURNING *;

-- name: ListFailedGitTriggerDeliveries :many
SELECT delivery.*, repositories.name AS repository_name, catalog_revisions.commit_sha
FROM git_trigger_deliveries AS delivery
JOIN repositories ON repositories.id = delivery.repository_id
JOIN catalog_revisions ON catalog_revisions.id = delivery.catalog_revision_id
WHERE delivery.failed_at IS NOT NULL
ORDER BY delivery.failed_at DESC, delivery.id DESC
LIMIT sqlc.arg(result_limit) OFFSET sqlc.arg(result_offset);

-- name: CountFailedGitTriggerDeliveries :one
SELECT count(*) FROM git_trigger_deliveries WHERE failed_at IS NOT NULL;

-- name: SupersedeGitTriggerDelivery :execrows
UPDATE git_trigger_deliveries
SET superseded_at = sqlc.arg(superseded_at)
WHERE id = sqlc.arg(id)
  AND run_id IS NULL
  AND superseded_at IS NULL
  AND failed_at IS NULL;

-- name: SupersedePendingGitTriggerDeliveries :exec
UPDATE git_trigger_deliveries AS delivery
SET superseded_at = sqlc.arg(superseded_at)
WHERE delivery.target_id = ANY(sqlc.arg(target_ids)::uuid[])
  AND NOT delivery.per_commit
  AND delivery.producer_run_id IS NULL
  AND delivery.run_id IS NULL
  AND delivery.superseded_at IS NULL
  AND delivery.failed_at IS NULL;

-- name: LockTargetStateForGitRun :one
SELECT desired_commit_sha, archived_at
FROM targets
WHERE id = sqlc.arg(target_id)
FOR UPDATE;

-- name: FinishSupersededQueuedGitRuns :exec
WITH superseded AS (
    UPDATE runs
    SET phase = 'finished',
        outcome = 'canceled',
        finished_at = sqlc.arg(finished_at),
        outcome_reason = 'SupersededByGitChange'
    FROM targets
    WHERE runs.target_id = targets.id
      AND targets.id = ANY(sqlc.arg(target_ids)::uuid[])
      AND runs.phase = 'queued'
      AND runs.source->>'type' = 'git'
      AND NOT EXISTS (SELECT FROM git_trigger_deliveries d WHERE d.run_id = runs.id AND d.per_commit)
      AND (targets.archived_at IS NOT NULL OR runs.commit_sha <> targets.desired_commit_sha)
    RETURNING runs.id, runs.current_execution_kind, runs.outcome, runs.outcome_reason, runs.finished_at
)
UPDATE run_executions e
SET phase = 'finished', outcome = superseded.outcome, outcome_reason = superseded.outcome_reason,
    finished_at = superseded.finished_at
FROM superseded
WHERE e.run_id = superseded.id AND e.kind = superseded.current_execution_kind;
