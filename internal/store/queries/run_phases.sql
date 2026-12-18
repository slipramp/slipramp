-- name: ListSealedPlanOutputs :many
SELECT a.id, a.name, a.sha256, r.kind AS report_kind,
       coalesce(r.summary->'noOp' = 'true'::jsonb, false)::boolean AS no_op
FROM artifacts a
LEFT JOIN artifact_reports r ON r.artifact_id = a.id
WHERE a.run_id = sqlc.arg(run_id) AND a.execution_kind = 'plan' AND a.kind = 'output'
  AND a.state = 'sealed' AND a.retention_state = 'retained'
FOR SHARE OF a;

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
