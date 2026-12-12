-- name: GetArtifactExecution :one
SELECT r.id AS run_id, e.kind, r.cluster_name
FROM runs r JOIN run_executions e ON e.run_id = r.id
WHERE e.id = sqlc.arg(execution_id);

-- name: CreateArtifact :one
INSERT INTO artifacts (
    id,
    run_id,
    execution_kind,
    name,
    kind,
    state,
    media_type,
    size_bytes,
    sha256,
    sensitive,
    output_sensitivity,
    output_fingerprints,
    content_object_key,
    retention_state,
    created_at,
    sealed_at
) VALUES (
    sqlc.arg(id),
    sqlc.arg(run_id),
    sqlc.arg(execution_kind),
    sqlc.arg(name),
    sqlc.arg(kind),
    sqlc.arg(state),
    sqlc.arg(media_type),
    sqlc.arg(size_bytes),
    sqlc.narg(sha256),
    sqlc.arg(sensitive),
    sqlc.narg(output_sensitivity),
    sqlc.narg(output_fingerprints),
    sqlc.narg(content_object_key),
    sqlc.arg(retention_state),
    sqlc.arg(created_at),
    sqlc.narg(sealed_at)
)
RETURNING *;

-- name: GetArtifact :one
SELECT *
FROM artifacts
WHERE id = sqlc.arg(id);

-- name: GetArtifactByRunAndName :one
SELECT *
FROM artifacts
WHERE run_id = sqlc.arg(run_id)
  AND name = sqlc.arg(name);

-- name: ListArtifactsForRun :many
SELECT *
FROM artifacts
WHERE run_id = sqlc.arg(run_id)
ORDER BY created_at, id;

-- name: GetArtifactStorageUsage :one
SELECT
    COUNT(*)::bigint AS artifact_count,
    COALESCE(SUM(
        artifacts.size_bytes + COALESCE(artifact_reports.projection_size_bytes, 0)
    ), 0)::bigint AS recorded_bytes
FROM artifacts
LEFT JOIN artifact_reports ON artifact_reports.artifact_id = artifacts.id
WHERE retention_state <> 'deleted';

-- name: GetArtifactProvenance :one
SELECT
    repository_id,
    catalog_revision_id,
    commit_sha,
    target_name,
    action_name
FROM runs
WHERE id = sqlc.arg(run_id);

-- name: GetRunArtifactContext :one
SELECT current_execution_kind, cluster_name, (snapshot -> 'action')::jsonb AS action
FROM runs
WHERE id = sqlc.arg(run_id);

-- name: GetExecutionArtifactContext :one
SELECT r.id AS run_id, e.kind, r.cluster_name, (r.snapshot -> 'action')::jsonb AS action
FROM runs r
JOIN run_executions e ON e.run_id = r.id WHERE e.id = sqlc.arg(execution_id);

-- name: GetExecutionInputArtifact :one
SELECT artifacts.*
FROM run_artifact_inputs
JOIN artifacts ON artifacts.id = run_artifact_inputs.artifact_id
JOIN run_executions e ON e.run_id = run_artifact_inputs.run_id AND e.kind = run_artifact_inputs.execution_kind
WHERE e.id = sqlc.arg(execution_id) AND artifacts.sha256 = run_artifact_inputs.sha256
  AND run_artifact_inputs.input_name = sqlc.arg(input_name);

-- name: CreateArtifactLogChunk :one
INSERT INTO artifact_log_chunks (
    artifact_id,
    offset_bytes,
    size_bytes,
    sha256,
    object_key,
    created_at
) SELECT
    sqlc.arg(artifact_id),
    sqlc.arg(offset_bytes),
    sqlc.arg(size_bytes),
    sqlc.arg(sha256),
    sqlc.arg(object_key),
    sqlc.arg(created_at)
FROM artifacts
WHERE id = sqlc.arg(artifact_id)
  AND kind = 'log'
RETURNING *;

-- name: LockArtifactForLogAppend :one
SELECT *
FROM artifacts
WHERE id = sqlc.arg(id)
  AND kind = 'log'
FOR UPDATE;

-- name: AdvanceArtifactLogSize :exec
UPDATE artifacts
SET size_bytes = sqlc.arg(next_offset_bytes)
WHERE id = sqlc.arg(id);

-- name: SealArtifact :one
UPDATE artifacts
SET state = 'sealed',
    size_bytes = sqlc.arg(size_bytes),
    sha256 = sqlc.arg(sha256),
    sealed_at = sqlc.arg(sealed_at)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: FailArtifact :one
UPDATE artifacts
SET state = 'failed'
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: GetArtifactLogChunk :one
SELECT *
FROM artifact_log_chunks
WHERE artifact_id = sqlc.arg(artifact_id)
  AND offset_bytes = sqlc.arg(offset_bytes);

-- name: ListArtifactLogChunks :many
SELECT chunk.*
FROM artifact_log_chunks AS chunk
WHERE chunk.artifact_id = sqlc.arg(artifact_id)
  -- Seek to the chunk containing the cursor, including a resume partway through a chunk.
  AND chunk.offset_bytes >= COALESCE((
      SELECT previous.offset_bytes
      FROM artifact_log_chunks AS previous
      WHERE previous.artifact_id = sqlc.arg(artifact_id)
        AND previous.offset_bytes <= sqlc.arg(from_offset_bytes)
      ORDER BY previous.offset_bytes DESC
      LIMIT 1
  ), sqlc.arg(from_offset_bytes))
  AND chunk.offset_bytes + chunk.size_bytes > sqlc.arg(from_offset_bytes)
ORDER BY chunk.offset_bytes;

-- name: ExpireArtifacts :many
WITH candidates AS (
    SELECT artifacts.id
    FROM artifacts
    JOIN runs AS producer_run ON producer_run.id = artifacts.run_id
    WHERE artifacts.retention_state = 'retained'
      AND producer_run.phase = 'finished'
      AND (
          (
              artifacts.state = 'sealed'
              AND artifacts.sealed_at <= sqlc.arg(retained_before)
          )
          OR (
              artifacts.kind = 'log'
              AND artifacts.state = 'failed'
              AND producer_run.finished_at <= sqlc.arg(retained_before)
          )
      )
      AND NOT EXISTS (SELECT 1 FROM target_outputs WHERE target_outputs.artifact_id = artifacts.id)
      AND NOT EXISTS (SELECT 1 FROM target_output_sets WHERE target_output_sets.artifact_id = artifacts.id)
      AND NOT EXISTS (
          SELECT 1
          FROM run_artifact_inputs
          JOIN runs ON runs.id = run_artifact_inputs.run_id
          WHERE run_artifact_inputs.artifact_id = artifacts.id
            AND runs.phase <> 'finished'
      )
      AND NOT EXISTS (
          SELECT 1
          FROM promotions
          WHERE promotions.cancellation_requested_at IS NULL
            AND promotions.status IN ('preparing', 'pending')
            AND artifacts.id IN (
                promotions.git_diff_artifact_id,
                promotions.argo_diff_artifact_id
            )
      )
      AND NOT EXISTS (
          SELECT 1
          FROM runs AS promotion_run
          JOIN promotions
            ON promotions.id::text =
               promotion_run.source->'promotion'->>'promotionId'
          WHERE promotion_run.id = artifacts.run_id
            AND promotion_run.source->>'type' = 'promotion'
            AND promotions.cancellation_requested_at IS NULL
            AND promotions.status IN ('preparing', 'pending')
      )
    ORDER BY artifacts.sealed_at, artifacts.id
    LIMIT sqlc.arg(result_limit)
    FOR UPDATE SKIP LOCKED
)
UPDATE artifacts
SET retention_state = 'expired'
FROM candidates
WHERE artifacts.id = candidates.id
RETURNING artifacts.*;

-- name: ListExpiredArtifacts :many
SELECT *
FROM artifacts
WHERE retention_state = 'expired'
ORDER BY sealed_at, id;

-- name: ListArtifactObjectKeys :many
SELECT COALESCE(content_object_key, '') AS object_key
FROM artifacts
WHERE id = sqlc.arg(artifact_id)
  AND content_object_key IS NOT NULL
UNION ALL
SELECT object_key
FROM artifact_log_chunks
WHERE artifact_id = sqlc.arg(artifact_id)
UNION ALL
SELECT projection_object_key
FROM artifact_reports
WHERE artifact_id = sqlc.arg(artifact_id)
ORDER BY object_key;

-- name: MarkArtifactDeleted :one
WITH deleted_artifact AS (
    UPDATE artifacts
    SET retention_state = 'deleted',
        content_object_key = NULL
    WHERE id = sqlc.arg(id)
      AND retention_state = 'expired'
    RETURNING *
), deleted_log_chunks AS (
    DELETE FROM artifact_log_chunks
    WHERE artifact_id IN (SELECT id FROM deleted_artifact)
)
SELECT * FROM deleted_artifact;

-- name: ListOrphanArtifactObjectKeys :many
SELECT candidate.object_key::text AS object_key
FROM unnest(sqlc.arg(candidate_keys)::text[]) AS candidate(object_key)
EXCEPT (
    SELECT content_object_key
    FROM artifacts
    WHERE retention_state <> 'deleted'
      AND content_object_key = ANY(sqlc.arg(candidate_keys)::text[])
    UNION ALL
    SELECT artifact_log_chunks.object_key
    FROM artifact_log_chunks
    JOIN artifacts ON artifacts.id = artifact_log_chunks.artifact_id
    WHERE artifacts.retention_state <> 'deleted'
      AND artifact_log_chunks.object_key = ANY(sqlc.arg(candidate_keys)::text[])
    UNION ALL
    SELECT artifact_reports.projection_object_key
    FROM artifact_reports
    JOIN artifacts ON artifacts.id = artifact_reports.artifact_id
    WHERE artifacts.retention_state <> 'deleted'
      AND artifact_reports.projection_object_key = ANY(sqlc.arg(candidate_keys)::text[])
);
