-- name: GetSealedPlanOutput :one
SELECT id, sha256 FROM artifacts
WHERE run_id = sqlc.arg(run_id) AND execution_kind = 'plan' AND kind = 'output' AND name = sqlc.arg(name)
  AND state = 'sealed' AND retention_state = 'retained'
FOR SHARE;

-- name: CreateApplyExecution :exec
INSERT INTO run_executions (id, run_id, kind, phase, created_at)
VALUES (gen_random_uuid(), sqlc.arg(run_id), 'apply', 'queued', sqlc.arg(created_at));

-- name: BindPlanOutput :exec
INSERT INTO run_artifact_inputs (run_id, execution_kind, input_name, artifact_id, sha256)
VALUES (sqlc.arg(run_id), 'apply', sqlc.arg(input_name), sqlc.arg(artifact_id), sqlc.arg(sha256));

-- name: QueueRunApply :exec
UPDATE runs SET current_execution_kind = 'apply', phase = 'queued', assigned_at = NULL, review_state = sqlc.arg(review_state)
WHERE id = sqlc.arg(run_id);

-- name: FinishRunAfterPlan :exec
UPDATE runs SET phase = 'finished', outcome = sqlc.arg(outcome), outcome_reason = sqlc.arg(reason),
    finished_at = sqlc.arg(finished_at)
WHERE id = sqlc.arg(run_id);
