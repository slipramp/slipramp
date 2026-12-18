-- name: CreateRun :one
INSERT INTO runs (
    id,
    current_execution_kind,
    phase,
    target_id,
    repository_id,
    catalog_revision_id,
    commit_sha,
    target_relevance_commit_sha,
    target_name,
    action_name,
    parameters,
    placement_name,
    cluster_name,
    source,
    idempotency_key,
    request_digest,
    rerun_of_run_id,
    rerun_mode,
    snapshot,
    created_by_principal_id,
    created_by_snapshot,
    review_state,
    created_at
) VALUES (
    sqlc.arg(id),
    sqlc.arg(current_execution_kind),
    sqlc.arg(phase),
    sqlc.arg(target_id),
    sqlc.arg(repository_id),
    sqlc.arg(catalog_revision_id),
    sqlc.arg(commit_sha),
    sqlc.narg(target_relevance_commit_sha),
    sqlc.arg(target_name),
    sqlc.arg(action_name),
    sqlc.arg(parameters),
    sqlc.arg(placement_name),
    sqlc.arg(cluster_name),
    sqlc.arg(source),
    sqlc.narg(idempotency_key),
    sqlc.arg(request_digest),
    sqlc.narg(rerun_of_run_id),
    sqlc.narg(rerun_mode),
    sqlc.arg(snapshot),
    sqlc.narg(created_by_principal_id),
    sqlc.narg(created_by_snapshot),
    sqlc.arg(review_state),
    sqlc.arg(created_at)
)
ON CONFLICT DO NOTHING
RETURNING id;

-- name: CreateInitialExecution :exec
INSERT INTO run_executions (id, run_id, kind, phase, created_at)
SELECT CASE WHEN r.current_execution_kind = 'command' THEN r.id ELSE gen_random_uuid() END,
       r.id, r.current_execution_kind, r.phase, r.created_at FROM runs r WHERE r.id = sqlc.arg(run_id);

-- name: CreateRunGate :exec
INSERT INTO run_gates (
    run_id,
    repository_id,
    gate_name,
    attachment_order
) VALUES (
    sqlc.arg(run_id),
    sqlc.arg(repository_id),
    sqlc.arg(gate_name),
    sqlc.arg(attachment_order)
);

-- name: GetRunByIdempotencyKey :one
SELECT *
FROM run_details
WHERE idempotency_key = sqlc.arg(idempotency_key)
  AND (
      (
          sqlc.narg(principal_id)::uuid IS NOT NULL
          AND created_by_principal_id = sqlc.narg(principal_id)
      )
      OR (
          sqlc.narg(principal_id)::uuid IS NULL
          AND created_by_principal_id IS NULL
          AND source->>'type' = sqlc.arg(source_type)::text
      )
  );

-- name: GetRun :one
SELECT *
FROM run_details
WHERE id = sqlc.arg(id);

-- name: ListTargetRunCommits :many
SELECT repository_id, commit_sha, count(*) AS run_count, max(created_at)::timestamptz AS latest_run_at
FROM runs
WHERE target_id = sqlc.arg(target_id)
GROUP BY repository_id, commit_sha
ORDER BY latest_run_at DESC, commit_sha
LIMIT sqlc.arg(result_limit)::integer OFFSET sqlc.arg(result_offset)::integer;

-- name: CountTargetRunCommits :one
SELECT count(DISTINCT commit_sha)
FROM runs
WHERE target_id = sqlc.arg(target_id);

-- name: ListRuns :many
SELECT *
FROM run_details
WHERE (
    sqlc.narg(repository_id)::uuid IS NULL
    OR repository_id = sqlc.narg(repository_id)
)
AND (
    sqlc.narg(commit_sha)::text IS NULL
    OR commit_sha = sqlc.narg(commit_sha)
)
AND (
    sqlc.narg(input_artifact_id)::uuid IS NULL
    OR EXISTS (
        SELECT 1
        FROM run_artifact_inputs
        WHERE run_artifact_inputs.run_id = run_details.id
          AND run_artifact_inputs.artifact_id = sqlc.narg(input_artifact_id)
    )
)
AND (
    sqlc.narg(target_id)::uuid IS NULL
    OR target_id = sqlc.narg(target_id)
)
AND (
    sqlc.narg(action_name)::text IS NULL
    OR action_name = sqlc.narg(action_name)
)
AND (
    sqlc.narg(source_type)::text IS NULL
    OR source->>'type' = sqlc.narg(source_type)
)
AND (
    sqlc.narg(trigger_name)::text IS NULL
    OR source->'git'->>'triggerName' = sqlc.narg(trigger_name)
    OR source->'dependency'->>'triggerName' = sqlc.narg(trigger_name)
    OR source->'pullRequest'->>'triggerName' = sqlc.narg(trigger_name)
    OR source->'schedule'->>'triggerName' = sqlc.narg(trigger_name)
)
AND (
    sqlc.narg(cluster_name)::text IS NULL
    OR cluster_name = sqlc.narg(cluster_name)
)
AND (
    sqlc.narg(placement_name)::text IS NULL
    OR placement_name = sqlc.narg(placement_name)
)
AND (
    sqlc.narg(phase)::text IS NULL
    OR phase = sqlc.narg(phase)
)
AND (
    sqlc.narg(activity)::text IS NULL
    OR (phase <> 'finished' AND CASE
        WHEN cancellation_requested_at IS NOT NULL THEN 'canceling'
        WHEN phase IN ('assigned', 'preparing') THEN 'starting'
        ELSE phase
    END = sqlc.narg(activity))
)
AND (
    sqlc.narg(review_state)::text IS NULL
    OR review_state = sqlc.narg(review_state)
)
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(result_limit)
OFFSET sqlc.arg(result_offset);

-- name: CountRuns :one
SELECT count(*)
FROM runs
WHERE (
    sqlc.narg(repository_id)::uuid IS NULL
    OR repository_id = sqlc.narg(repository_id)
)
AND (
    sqlc.narg(commit_sha)::text IS NULL
    OR commit_sha = sqlc.narg(commit_sha)
)
AND (
    sqlc.narg(input_artifact_id)::uuid IS NULL
    OR EXISTS (
        SELECT 1
        FROM run_artifact_inputs
        WHERE run_artifact_inputs.run_id = runs.id
          AND run_artifact_inputs.artifact_id = sqlc.narg(input_artifact_id)
    )
)
AND (
    sqlc.narg(target_id)::uuid IS NULL
    OR target_id = sqlc.narg(target_id)
)
AND (
    sqlc.narg(action_name)::text IS NULL
    OR action_name = sqlc.narg(action_name)
)
AND (
    sqlc.narg(source_type)::text IS NULL
    OR source->>'type' = sqlc.narg(source_type)
)
AND (
    sqlc.narg(trigger_name)::text IS NULL
    OR source->'git'->>'triggerName' = sqlc.narg(trigger_name)
    OR source->'dependency'->>'triggerName' = sqlc.narg(trigger_name)
    OR source->'pullRequest'->>'triggerName' = sqlc.narg(trigger_name)
    OR source->'schedule'->>'triggerName' = sqlc.narg(trigger_name)
)
AND (
    sqlc.narg(cluster_name)::text IS NULL
    OR cluster_name = sqlc.narg(cluster_name)
)
AND (
    sqlc.narg(placement_name)::text IS NULL
    OR placement_name = sqlc.narg(placement_name)
)
AND (
    sqlc.narg(phase)::text IS NULL
    OR phase = sqlc.narg(phase)
)
AND (
    sqlc.narg(activity)::text IS NULL
    OR (phase <> 'finished' AND CASE
        WHEN cancellation_requested_at IS NOT NULL THEN 'canceling'
        WHEN phase IN ('assigned', 'preparing') THEN 'starting'
        ELSE phase
    END = sqlc.narg(activity))
)
AND (
    sqlc.narg(review_state)::text IS NULL
    OR review_state = sqlc.narg(review_state)
);

-- name: ListActiveRunStatesForMetrics :many
SELECT phase,
       outcome,
       outcome_reason,
       created_at,
       finished_at,
       cancellation_requested_at,
       canceled_by_principal_id
FROM runs
WHERE phase IN ('assigned', 'preparing', 'running');

-- name: CountPendingRunReviews :one
SELECT count(*)
FROM runs
WHERE phase = 'queued'
  AND review_state = 'pending';

-- name: GetOldestEligibleRunCreatedAt :one
SELECT min(queued.created_at)::timestamptz AS created_at
FROM runs AS queued
JOIN targets AS target_state
  ON target_state.id = queued.target_id
WHERE queued.phase = 'queued'
  AND NOT EXISTS (SELECT FROM strict_target_heads h
                      WHERE h.target_id = queued.target_id AND h.run_id IS DISTINCT FROM queued.id)
  AND queued.review_state IN ('not-required', 'approved')
  AND queued.id NOT IN (
      SELECT run_id FROM runs_awaiting_gates(sqlc.arg(evaluator_process_id)::uuid, sqlc.arg(checked_at)::timestamptz)
  )
  AND (queued.current_execution_kind = 'apply' OR (
      SELECT count(*) FROM target_run_occupants occupied WHERE occupied.target_id = queued.target_id
  ) < target_state.maximum_active_runs);

-- name: CreateRunArtifactInput :execrows
INSERT INTO run_artifact_inputs (run_id, execution_kind, input_name, artifact_id, sha256)
SELECT sqlc.arg(run_id), sqlc.arg(execution_kind), sqlc.arg(input_name), artifacts.id, artifacts.sha256
FROM artifacts
WHERE artifacts.id = sqlc.arg(artifact_id)
  AND artifacts.state = 'sealed'
  AND artifacts.retention_state = 'retained'
FOR SHARE OF artifacts;

-- name: GetArtifactInputCandidate :one
SELECT
    artifacts.id AS artifact_id,
    artifacts.run_id AS producer_run_id,
    artifacts.name,
    coalesce(coalesce(runs.snapshot #> '{action,Phases,plan,artifacts}', runs.snapshot #> '{action,Artifacts}')
        -> artifacts.name ->> 'description', '')::text AS description,
    artifacts.state,
    artifacts.media_type,
    artifacts.size_bytes,
    artifacts.sha256,
    artifacts.sensitive,
    artifacts.retention_state,
    runs.target_id,
    runs.repository_id,
    runs.catalog_revision_id,
    runs.commit_sha,
    runs.target_relevance_commit_sha,
    runs.target_name,
    runs.action_name
FROM artifacts
JOIN runs ON runs.id = artifacts.run_id
WHERE artifacts.id = sqlc.arg(artifact_id);

-- name: GetRunForUpdate :one
SELECT *
FROM run_details
WHERE id = sqlc.arg(id)
FOR UPDATE;

-- name: DecideRunReview :execrows
UPDATE runs
SET review_state = sqlc.arg(review_state),
    review_decided_by_principal_id = sqlc.arg(review_decided_by_principal_id),
    review_decided_by_snapshot = sqlc.arg(review_decided_by_snapshot),
    review_decided_at = sqlc.arg(review_decided_at),
    review_comment = sqlc.narg(review_comment),
    phase = CASE
        WHEN sqlc.arg(review_state)::text = 'rejected' THEN 'finished'
        ELSE phase
    END,
    outcome = CASE
        WHEN sqlc.arg(review_state)::text = 'rejected' THEN 'canceled'
        ELSE outcome
    END,
    finished_at = CASE
        WHEN sqlc.arg(review_state)::text = 'rejected' THEN sqlc.arg(review_decided_at)
        ELSE finished_at
    END,
    outcome_reason = CASE
        WHEN sqlc.arg(review_state)::text = 'rejected' THEN 'ReviewRejected'
        ELSE outcome_reason
    END
WHERE id = sqlc.arg(id);

-- name: RequestActiveRunCancellation :execrows
UPDATE runs
SET cancellation_requested_at = sqlc.arg(requested_at),
    canceled_by_principal_id = sqlc.narg(canceled_by_principal_id),
    canceled_by_snapshot = sqlc.narg(canceled_by_snapshot)
WHERE id = sqlc.arg(id)
  AND phase IN ('assigned', 'preparing', 'running')
  AND cancellation_requested_at IS NULL;

-- name: FinishQueuedRunCancellation :execrows
UPDATE runs
SET cancellation_requested_at = sqlc.arg(requested_at),
    canceled_by_principal_id = sqlc.narg(canceled_by_principal_id),
    canceled_by_snapshot = sqlc.narg(canceled_by_snapshot),
    phase = 'finished',
    outcome = 'canceled',
    finished_at = sqlc.arg(requested_at),
    outcome_reason = 'CancelRequested'
WHERE id = sqlc.arg(id)
  AND phase = 'queued'
  AND cancellation_requested_at IS NULL;

-- name: FinishQueuedExecution :execrows
UPDATE run_executions e
SET phase = r.phase, outcome = r.outcome, finished_at = r.finished_at, outcome_reason = r.outcome_reason
FROM runs r
WHERE r.id = sqlc.arg(run_id) AND r.phase = 'finished'
  AND e.run_id = r.id AND e.kind = r.current_execution_kind AND e.phase = 'queued';

-- name: GetRunToCancelForCluster :one
SELECT *
FROM run_details
WHERE cluster_name = sqlc.arg(cluster_name)
  AND cancellation_requested_at IS NOT NULL
  AND phase IN ('assigned', 'preparing', 'running')
ORDER BY cancellation_requested_at, id
LIMIT 1;

-- name: GetExecutionObservationStateForUpdate :one
SELECT r.id AS run_id, r.repository_id, (r.snapshot -> 'action')::jsonb AS action,
       r.current_execution_kind, e.kind, r.target_id, r.action_name, r.created_at,
       r.cancellation_requested_at, r.canceled_by_principal_id,
       e.id AS execution_id, e.phase, e.outcome, e.outcome_reason, e.finished_at, e.job_uid,
       e.action_image_id, e.checkout_image_id, e.harness_image_id
FROM runs r
JOIN run_executions e ON e.run_id = r.id
WHERE e.id = sqlc.arg(execution_id) AND r.cluster_name = sqlc.arg(cluster_name)
FOR UPDATE OF r, e;

-- name: UpdateExecutionObservation :exec
UPDATE run_executions
SET phase = sqlc.arg(phase),
    outcome = sqlc.narg(outcome),
    job_uid = COALESCE(job_uid, sqlc.narg(job_uid)),
    action_image_id = COALESCE(action_image_id, sqlc.narg(action_image_id)),
    checkout_image_id = COALESCE(checkout_image_id, sqlc.narg(checkout_image_id)),
    harness_image_id = COALESCE(harness_image_id, sqlc.narg(harness_image_id)),
    preparation_diagnostic = CASE
        WHEN phase = 'finished' THEN preparation_diagnostic
        -- The deadline can remove the Pod before the Controller sees the failed Job.
        WHEN phase = 'preparing' AND sqlc.narg(outcome)::text = 'timed-out' AND sqlc.narg(exit_code)::integer IS NULL
            THEN COALESCE(sqlc.narg(preparation_diagnostic)::jsonb, preparation_diagnostic)
        ELSE sqlc.narg(preparation_diagnostic)::jsonb
    END,
    last_observed_at = GREATEST(last_observed_at, sqlc.arg(observed_at)),
    preparing_at = CASE
        WHEN sqlc.arg(phase) IN ('preparing', 'running', 'finished')
             AND (job_uid IS NOT NULL OR sqlc.narg(job_uid) IS NOT NULL)
            THEN COALESCE(preparing_at, sqlc.arg(observed_at))
        ELSE preparing_at
    END,
    started_at = CASE
        WHEN sqlc.arg(phase) = 'running'
            THEN COALESCE(started_at, sqlc.arg(observed_at))
        ELSE started_at
    END,
    finished_at = CASE
        WHEN sqlc.arg(phase) = 'finished'
            THEN COALESCE(finished_at, sqlc.arg(observed_at))
        ELSE finished_at
    END,
    outcome_reason = CASE
        WHEN sqlc.arg(phase) = 'finished'
            THEN COALESCE(outcome_reason, sqlc.narg(reason))
        ELSE outcome_reason
    END,
    outcome_message = CASE
        WHEN sqlc.arg(phase) = 'finished'
            THEN COALESCE(outcome_message, sqlc.narg(message))
        ELSE outcome_message
    END,
    exit_code = CASE
        WHEN phase = 'finished' AND preparation_diagnostic IS NOT NULL THEN exit_code
        WHEN sqlc.arg(phase) = 'finished'
            THEN COALESCE(exit_code, sqlc.narg(exit_code))
        ELSE exit_code
    END
WHERE id = sqlc.arg(execution_id);

-- name: UpdateRunFromExecution :exec
UPDATE runs r
SET phase = e.phase, outcome = e.outcome, finished_at = e.finished_at, outcome_reason = e.outcome_reason
FROM run_executions e
WHERE e.id = sqlc.arg(execution_id) AND r.id = e.run_id AND r.current_execution_kind = e.kind
  AND (r.phase, r.outcome, r.finished_at, r.outcome_reason)
      IS DISTINCT FROM (e.phase, e.outcome, e.finished_at, e.outcome_reason);

-- name: RecordTargetSyncAttempt :execrows
UPDATE targets
SET last_attempted_sync_run_id = sqlc.arg(run_id)
WHERE id = sqlc.arg(target_id);

-- name: RecordTargetSyncSuccess :execrows
UPDATE targets
SET last_successful_sync_run_id = sqlc.arg(run_id),
    last_attempted_sync_run_id = CASE WHEN sqlc.arg(plan_only)::boolean
        THEN sqlc.arg(run_id) ELSE last_attempted_sync_run_id END
WHERE id = sqlc.arg(target_id);

-- name: GetAssignedRunForCluster :one
SELECT *
FROM run_details
WHERE cluster_name = sqlc.arg(cluster_name)
  AND phase = 'assigned'
ORDER BY assigned_at, id
LIMIT 1;

-- name: LockRunAssignmentCandidate :one
SELECT queued.* FROM run_details queued JOIN targets ON targets.id = queued.target_id
WHERE queued.phase = 'queued' AND queued.id IN (
    SELECT run_id FROM assignable_cluster_runs(sqlc.arg(cluster_name)::text, sqlc.arg(cluster_maximum_active_runs)::integer,
        sqlc.arg(placement_maximum_active_runs)::jsonb, sqlc.arg(evaluator_process_id)::uuid, sqlc.arg(checked_at)::timestamptz)
)
ORDER BY queued.created_at, queued.id
FOR NO KEY UPDATE OF queued, targets SKIP LOCKED
LIMIT 1;

-- name: AssignEligibleRun :execrows
WITH assigned AS (
    UPDATE runs SET phase = 'assigned', assigned_at = sqlc.arg(checked_at)::timestamptz,
        server_gate_release_evidence = sqlc.narg(evidence)::jsonb
    WHERE runs.id = sqlc.arg(id) AND runs.phase = 'queued' AND runs.id IN (
        SELECT run_id FROM assignable_cluster_runs(sqlc.arg(cluster_name)::text, sqlc.arg(cluster_maximum_active_runs)::integer,
            sqlc.arg(placement_maximum_active_runs)::jsonb, sqlc.arg(evaluator_process_id)::uuid, sqlc.arg(checked_at)::timestamptz)
    )
    RETURNING runs.id, runs.current_execution_kind, runs.assigned_at
)
UPDATE run_executions e
SET phase = 'assigned', assigned_at = assigned.assigned_at
FROM assigned
WHERE e.run_id = assigned.id AND e.kind = assigned.current_execution_kind AND e.phase = 'queued';

-- name: GetRunSchedulingSnapshots :many
WITH active AS (
    SELECT id, target_id, cluster_name, placement_name, assigned_at
    FROM runs
    WHERE phase IN ('assigned', 'preparing', 'running')
), target_activity AS (
    -- A Target shares one capacity limit across all Clusters.
    SELECT target_id, count(*) AS total, (array_agg(id ORDER BY assigned_at, id))[1] AS first_run_id
    FROM target_run_occupants
    GROUP BY target_id
), cluster_activity AS (
    SELECT cluster_name, count(*) AS total
    FROM active
    GROUP BY cluster_name
), placement_activity AS (
    SELECT cluster_name, placement_name, count(*) AS total
    FROM active
    GROUP BY cluster_name, placement_name
), requested_clusters AS (
    -- Later Runs cannot affect the requested FIFO positions.
    SELECT cluster_name, max(created_at) AS latest_requested_at
    FROM runs
    WHERE id = ANY(sqlc.arg(run_ids)::uuid[]) AND phase = 'queued'
    GROUP BY cluster_name
), queue AS (
    SELECT queued.id, queued.cluster_name, queued.placement_name, queued.created_at, queued.review_state,
           (queued.id NOT IN (
               SELECT run_id FROM runs_awaiting_gates(sqlc.arg(evaluator_process_id)::uuid, sqlc.arg(checked_at)::timestamptz)
           ))::boolean AS gates_ready,
           (head.target_id IS NOT NULL AND head.run_id IS DISTINCT FROM queued.id)::boolean AS waiting_for_head,
           CASE
               WHEN head.run_id <> queued.id THEN head.run_id
               WHEN queued.current_execution_kind <> 'apply' AND target_load.total >= target.maximum_active_runs
               THEN target_load.first_run_id
           END AS blocking_run_id,
           head.delivery_id AS blocking_delivery_id,
           coalesce(cluster_load.total, 0)::bigint AS cluster_active_runs,
           coalesce(placement_load.total, 0)::bigint AS placement_active_runs
    FROM runs AS queued
    JOIN requested_clusters AS requested ON requested.cluster_name = queued.cluster_name
                                        AND queued.created_at <= requested.latest_requested_at
    JOIN targets AS target ON target.id = queued.target_id
    LEFT JOIN strict_target_heads AS head ON head.target_id = queued.target_id
    LEFT JOIN target_activity AS target_load ON target_load.target_id = queued.target_id
    LEFT JOIN cluster_activity AS cluster_load ON cluster_load.cluster_name = queued.cluster_name
    LEFT JOIN placement_activity AS placement_load ON placement_load.cluster_name = queued.cluster_name
                                                  AND placement_load.placement_name = queued.placement_name
    WHERE queued.phase = 'queued'
), eligibility AS (
    SELECT queue.*,
           review_state IN ('not-required', 'approved') AND gates_ready AND blocking_run_id IS NULL AND blocking_delivery_id IS NULL
           AND cluster_active_runs < (sqlc.arg(cluster_maximum_active_runs)::jsonb ->> cluster_name)::bigint
           AND (NOT (sqlc.arg(placement_maximum_active_runs)::jsonb ? placement_name)
                OR placement_active_runs < (sqlc.arg(placement_maximum_active_runs)::jsonb ->> placement_name)::bigint)
           AS eligible
    FROM queue
), ranked AS (
    SELECT eligibility.*,
           count(*) FILTER (WHERE eligible) OVER (PARTITION BY cluster_name ORDER BY created_at, id) AS position
    FROM eligibility
)
SELECT id, gates_ready, waiting_for_head, blocking_run_id::uuid, blocking_delivery_id::uuid, cluster_active_runs, placement_active_runs,
       (CASE WHEN eligible THEN position ELSE 0 END)::integer AS eligible_position
FROM ranked
WHERE id = ANY(sqlc.arg(run_ids)::uuid[]);
