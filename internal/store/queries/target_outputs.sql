-- name: SyncTargetOutputDeclarations :exec
WITH declared AS (
    SELECT t.id AS target_id, action.key AS action_name, artifact.key AS output_name
    FROM targets t
    JOIN catalog_revisions rev ON rev.id = t.catalog_revision_id
    JOIN catalog_targets ct ON ct.catalog_snapshot_id = rev.catalog_snapshot_id AND ct.name = t.name
    CROSS JOIN LATERAL jsonb_each(ct.definition->'spec'->'actions') AS action(key, value)
    CROSS JOIN LATERAL jsonb_each(coalesce(
        action.value #> '{phases,plan,artifacts}', action.value->'artifacts'
    )) AS artifact(key, value)
    WHERE t.repository_id = sqlc.arg(repository_id) AND t.archived_at IS NULL
      AND artifact.value->>'publish' = 'true'
), removed AS (
    DELETE FROM target_outputs o USING targets t
    WHERE t.id = o.target_id AND t.repository_id = sqlc.arg(repository_id)
      AND NOT EXISTS (SELECT 1 FROM declared d
                      WHERE (d.target_id, d.action_name, d.output_name) = (o.target_id, o.action_name, o.output_name))
)
INSERT INTO target_outputs (target_id, action_name, output_name)
SELECT target_id, action_name, output_name FROM declared
ORDER BY target_id, action_name, output_name
ON CONFLICT DO NOTHING;

-- name: SyncTargetOutputSets :exec
WITH declared AS (
    SELECT t.id AS target_id, array_agg(action.key ORDER BY action.key) AS publishers
    FROM targets t
    JOIN catalog_revisions rev ON rev.id = t.catalog_revision_id
    JOIN catalog_targets ct ON ct.catalog_snapshot_id = rev.catalog_snapshot_id AND ct.name = t.name
    CROSS JOIN LATERAL jsonb_each(ct.definition->'spec'->'actions') AS action(key, value)
    WHERE t.repository_id = sqlc.arg(repository_id) AND t.archived_at IS NULL
      AND action.value ? 'outputs'
    GROUP BY t.id
), removed AS (
    DELETE FROM target_output_sets s USING targets t
    WHERE t.id = s.target_id AND t.repository_id = sqlc.arg(repository_id)
      AND NOT EXISTS (SELECT 1 FROM declared d WHERE d.target_id = t.id)
)
INSERT INTO target_output_sets (target_id, publishers)
SELECT target_id, publishers FROM declared ORDER BY target_id
ON CONFLICT (target_id) DO UPDATE
SET publishers = excluded.publishers,
    artifact_id = CASE WHEN EXISTS (
        SELECT 1 FROM artifacts a JOIN runs r ON r.id = a.run_id
        WHERE a.id = target_output_sets.artifact_id AND r.action_name = ANY(excluded.publishers)
    ) THEN target_output_sets.artifact_id END
WHERE target_output_sets.publishers <> excluded.publishers;

-- name: PublishRunOutputs :exec
WITH successful AS (
    SELECT r.id, r.target_id, r.action_name, r.snapshot, r.source FROM runs r
    JOIN catalog_revisions rev ON rev.id = r.catalog_revision_id AND rev.commit_sha = r.commit_sha
    WHERE r.id = sqlc.arg(run_id)
), publishing AS (
    SELECT o.target_id, o.action_name, o.output_name, a.id AS artifact_id
    FROM successful r
    JOIN artifacts a ON a.run_id = r.id
    JOIN target_outputs o ON o.target_id = r.target_id AND o.action_name = r.action_name AND o.output_name = a.name
    WHERE a.state = 'sealed' AND a.kind = 'output'
      AND coalesce(r.snapshot #> '{action,Phases,plan,artifacts}', r.snapshot #> '{action,Artifacts}')
          -> a.name ->> 'publish' = 'true'
    ORDER BY o.target_id, o.action_name, o.output_name
    FOR UPDATE OF o
), published_set AS (
    UPDATE target_output_sets s SET artifact_id = a.id
    FROM successful r JOIN artifacts a ON a.run_id = r.id
    WHERE s.target_id = r.target_id AND r.action_name = ANY(s.publishers)
      AND r.source->>'type' <> 'pull-request'
      AND a.state = 'sealed' AND a.output_sensitivity IS NOT NULL
)
UPDATE target_outputs o
SET artifact_id = p.artifact_id
FROM publishing p
WHERE (o.target_id, o.action_name, o.output_name) = (p.target_id, p.action_name, p.output_name);

-- name: LockPublishedTargetOutputs :many
WITH bindings AS (
    SELECT binding.key AS input_name, binding.value AS ref, t.id AS target_id
    FROM jsonb_each(sqlc.arg(bindings)::jsonb) AS binding(key, value)
    JOIN targets t ON t.repository_id = sqlc.arg(repository_id) AND t.name = binding.value->>'target'
), files AS (
    SELECT b.input_name, o.artifact_id
    FROM bindings b JOIN target_outputs o ON o.target_id = b.target_id
      AND o.action_name = b.ref->>'action' AND o.output_name = b.ref->>'name'
    WHERE o.artifact_id IS NOT NULL
    ORDER BY o.target_id, o.action_name, o.output_name
    FOR SHARE OF o
), sets AS (
    SELECT b.input_name, b.ref->>'key' AS output_key, s.artifact_id
    FROM bindings b JOIN target_output_sets s ON s.target_id = b.target_id
    WHERE s.artifact_id IS NOT NULL AND b.ref ? 'key'
    ORDER BY s.target_id
    FOR SHARE OF s
)
SELECT f.input_name::text AS input_name, f.artifact_id, a.sensitive
FROM files f JOIN artifacts a ON a.id = f.artifact_id
UNION ALL
SELECT s.input_name::text, s.artifact_id, (a.output_sensitivity->>s.output_key)::boolean AS sensitive
FROM sets s JOIN artifacts a ON a.id = s.artifact_id
WHERE a.output_sensitivity ? s.output_key;

-- name: GetTargetOutputSet :one
SELECT t.repository_id, s.artifact_id, r.id AS run_id, r.action_name, r.finished_at, r.commit_sha
FROM targets t
LEFT JOIN target_output_sets s ON s.target_id = t.id
LEFT JOIN artifacts a ON a.id = s.artifact_id
LEFT JOIN runs r ON r.id = a.run_id
WHERE t.id = sqlc.arg(target_id);

-- name: RemoveRepositoryTargetOutputs :exec
WITH removed AS (
    DELETE FROM target_output_sets USING targets
    WHERE target_output_sets.target_id = targets.id AND targets.repository_id = sqlc.arg(repository_id)
)
DELETE FROM target_outputs USING targets
WHERE target_outputs.target_id = targets.id AND targets.repository_id = sqlc.arg(repository_id);
