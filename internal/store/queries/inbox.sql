-- name: ListInboxProblemAcknowledgements :many
SELECT problem_id
FROM inbox_problem_acknowledgements
WHERE principal_id = sqlc.arg(principal_id)
ORDER BY problem_id;

-- name: InsertInboxProblemAcknowledgements :exec
INSERT INTO inbox_problem_acknowledgements (
    principal_id,
    problem_id,
    acknowledged_at
)
SELECT
    sqlc.arg(principal_id),
    problem_id,
    sqlc.arg(acknowledged_at)
FROM unnest(sqlc.arg(problem_ids)::text[]) AS problem_id
ON CONFLICT DO NOTHING;

-- name: ListInboxActiveRuns :many
SELECT
    id,
    phase,
    outcome,
    outcome_reason,
    target_name,
    action_name,
    cluster_name,
    created_at,
    review_state,
    assigned_at,
    finished_at,
    last_observed_at,
    cancellation_requested_at,
    canceled_by_principal_id
FROM run_details
WHERE phase IN ('queued', 'assigned', 'preparing', 'running')
ORDER BY created_at, id;

-- name: ListInboxPromotions :many
SELECT
    id,
    stage_snapshot,
    candidate_branch,
    target_branch,
    status,
    message,
    dispatched_at,
    dispatch_failed_at,
    dispatch_diagnostic,
    kargo_outcome_phase,
    kargo_outcome_observed_at,
    kargo_outcome_diagnostic,
    created_at,
    updated_at
FROM promotions
WHERE (cancellation_requested_at IS NULL AND status IN ('pending', 'error'))
   OR dispatch_failed_at IS NOT NULL
   OR (cancellation_confirmed_at IS NULL AND kargo_outcome_phase IN ('Failed', 'Errored', 'Aborted'))
ORDER BY created_at DESC, id DESC;

-- name: ListInboxFailedGitTriggerDeliveries :many
SELECT
    delivery.*,
    repositories.name AS repository_name,
    catalog_revisions.commit_sha
FROM git_trigger_deliveries AS delivery
JOIN repositories ON repositories.id = delivery.repository_id
JOIN catalog_revisions ON catalog_revisions.id = delivery.catalog_revision_id
WHERE delivery.failed_at IS NOT NULL
ORDER BY delivery.failed_at DESC, delivery.id DESC;
