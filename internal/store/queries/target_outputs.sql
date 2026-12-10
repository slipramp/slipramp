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

-- name: PublishRunOutputs :exec
WITH publishing AS (
    SELECT o.target_id, o.action_name, o.output_name, a.id AS artifact_id
    FROM runs r
    JOIN catalog_revisions rev ON rev.id = r.catalog_revision_id AND rev.commit_sha = r.commit_sha
    JOIN artifacts a ON a.run_id = r.id
    JOIN target_outputs o ON o.target_id = r.target_id AND o.action_name = r.action_name AND o.output_name = a.name
    WHERE r.id = sqlc.arg(run_id) AND a.state = 'sealed' AND a.kind = 'output'
      AND coalesce(r.snapshot #> '{action,Phases,plan,artifacts}', r.snapshot #> '{action,Artifacts}')
          -> a.name ->> 'publish' = 'true'
    ORDER BY o.target_id, o.action_name, o.output_name
    FOR UPDATE OF o
)
UPDATE target_outputs o
SET artifact_id = p.artifact_id
FROM publishing p
WHERE (o.target_id, o.action_name, o.output_name) = (p.target_id, p.action_name, p.output_name);

-- name: LockPublishedTargetOutputs :many
SELECT binding.key::text AS input_name, o.artifact_id
FROM jsonb_each(sqlc.arg(bindings)::jsonb) AS binding(key, value)
JOIN targets t ON t.repository_id = sqlc.arg(repository_id) AND t.name = binding.value->>'target'
JOIN target_outputs o ON o.target_id = t.id AND o.action_name = binding.value->>'action'
                     AND o.output_name = binding.value->>'name'
WHERE o.artifact_id IS NOT NULL
ORDER BY o.target_id, o.action_name, o.output_name
FOR SHARE OF o;

-- name: RemoveRepositoryTargetOutputs :exec
DELETE FROM target_outputs USING targets
WHERE target_outputs.target_id = targets.id AND targets.repository_id = sqlc.arg(repository_id);
