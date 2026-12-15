-- name: EnqueueDependencyDeliveries :exec
-- Compare against the current publication before replacing it in this same
-- transaction. The Repository lock serializes sibling publications and dispatch.
WITH matched AS (
    SELECT DISTINCT d.consumer_id, d.action_name, tr.value AS trigger
    FROM runs r
    JOIN catalog_revisions rev ON rev.id = r.catalog_revision_id AND rev.commit_sha = r.commit_sha
    JOIN target_dependencies d ON d.producer_id = r.target_id
    CROSS JOIN LATERAL jsonb_array_elements(d.triggers) AS tr(value)
    LEFT JOIN target_output_sets s ON s.target_id = r.target_id AND d.output_key IS NOT NULL
    LEFT JOIN target_outputs f ON f.target_id = r.target_id AND f.action_name = r.action_name
        AND f.output_name = d.file_name
    LEFT JOIN artifacts old ON old.id = coalesce(s.artifact_id, f.artifact_id)
    LEFT JOIN artifacts a ON a.run_id = r.id AND a.kind = 'output' AND a.state = 'sealed'
        AND a.name = coalesce(d.file_name, 'target-outputs')
    WHERE r.id = sqlc.arg(run_id) AND r.source->>'type' <> 'pull-request'
      AND (r.action_name = d.producer_action OR r.action_name = ANY(s.publishers))
      AND (
        (d.input_name IS NULL AND tr.value->'dependency'->'targets' ? d.producer)
        OR (tr.value->'dependency'->'inputs' ? d.input_name AND (
          (d.output_key IS NOT NULL AND a.output_sensitivity ? d.output_key AND
            (tr.value->'dependency'->>'always' = 'true' OR
             a.output_fingerprints->d.output_key IS DISTINCT FROM old.output_fingerprints->d.output_key))
          OR (f.target_id IS NOT NULL AND a.id IS NOT NULL AND
              coalesce(r.snapshot #> '{action,Phases,plan,artifacts}',r.snapshot #> '{action,Artifacts}')
                  -> d.file_name ->> 'publish' = 'true' AND
              (tr.value->'dependency'->>'always' = 'true' OR a.sha256 IS DISTINCT FROM old.sha256))
        ))
      )
)
INSERT INTO git_trigger_deliveries (
    id, target_id, repository_id, catalog_revision_id, target_name, action_name, trigger_name,
    review_required, parameters, created_at, next_attempt_at, producer_run_id
)
SELECT gen_random_uuid(), t.id, t.repository_id, t.catalog_revision_id, t.name, m.action_name,
       m.trigger->>'name', coalesce(m.trigger->>'review' = 'required', false),
       coalesce(m.trigger->'parameters','{}'), sqlc.arg(attempted_at), sqlc.arg(attempted_at), sqlc.arg(run_id)
FROM matched m JOIN targets t ON t.id = m.consumer_id
WHERE NOT EXISTS (
    SELECT FROM git_trigger_deliveries pending
    WHERE pending.target_id = t.id AND pending.action_name = m.action_name
      AND pending.run_id IS NULL AND pending.failed_at IS NULL AND pending.superseded_at IS NULL
      AND NOT pending.per_commit
      AND (pending.trigger_name = m.trigger->>'name' OR (
           pending.producer_run_id IS NULL AND pending.parameters = coalesce(m.trigger->'parameters','{}')
           AND (pending.review_required OR m.trigger->>'review' IS DISTINCT FROM 'required')))
)
ORDER BY t.id, m.action_name, m.trigger->>'name';

-- name: DisableDependencyQueryJIT :exec
-- Expanding catalog JSON and following recursive dependencies inflates row
-- estimates. Compiling the resulting plan can take seconds for a few links.
SET LOCAL jit = off;

-- name: GetTargetDependencies :many
SELECT d.consumer_id, d.consumer, d.action_name::text AS action_name, d.producer_id, d.producer,
       coalesce(d.producer_action, '')::text AS producer_action, coalesce(d.input_name,'')::text AS input_name,
       coalesce(d.output_key,'')::text AS output_key, coalesce(d.file_name,'')::text AS file_name,
       d.producer_run_id, consumed.id AS consumer_run_id,
       CASE WHEN d.state <> 'current' THEN d.state
            WHEN EXISTS (
                SELECT FROM blocked_dependency_actions b
                LEFT JOIN target_output_sets s ON s.target_id = b.target_id AND d.output_key IS NOT NULL
                WHERE b.target_id = d.producer_id AND b.propagates
                  AND (b.action_name = d.producer_action OR b.action_name = ANY(s.publishers))
            ) THEN 'waiting'
            WHEN d.input_name IS NULL THEN 'current'
            WHEN d.artifact_id = bound.id AND consumed.input_key IS NOT DISTINCT FROM d.output_key THEN 'current'
            WHEN prior.target_id = d.producer_id AND
              ((d.output_key IS NULL AND bound.name = d.file_name AND prior.action_name = d.producer_action
                AND bound.sha256 = published.sha256)
               OR (d.output_key IS NOT NULL AND consumed.input_key = d.output_key
                AND bound.output_fingerprints->d.output_key = published.output_fingerprints->d.output_key))
              THEN 'current'
            ELSE 'outdated' END::text AS status
FROM target_dependency_state d
LEFT JOIN LATERAL (
    SELECT r.id, r.snapshot->'action'->'Inputs'->d.input_name->'targetOutput'->>'key' AS input_key
    FROM runs r WHERE r.target_id = d.consumer_id AND r.action_name = d.action_name
      AND r.outcome = 'succeeded' AND r.source->>'type' <> 'pull-request'
    ORDER BY r.finished_at DESC, r.queue_order DESC LIMIT 1
) consumed ON true
LEFT JOIN run_artifact_inputs i ON i.run_id = consumed.id AND i.input_name = d.input_name
LEFT JOIN artifacts bound ON bound.id = i.artifact_id
LEFT JOIN runs prior ON prior.id = bound.run_id
LEFT JOIN artifacts published ON published.id = d.artifact_id
WHERE d.consumer_id = sqlc.arg(target_id) OR d.producer_id = sqlc.arg(target_id)
ORDER BY d.consumer, d.action_name, d.producer, d.input_name;

-- name: IsDeliveryBlocked :one
SELECT EXISTS (
    SELECT FROM git_trigger_deliveries d
    JOIN blocked_dependency_actions b ON b.target_id = d.target_id AND b.action_name = d.action_name
    WHERE d.id = sqlc.arg(id) AND NOT d.per_commit
);

-- name: CheckOrderingDependency :one
SELECT coalesce((
    SELECT r.outcome = 'succeeded' FROM runs r JOIN targets t ON t.id = r.target_id
    WHERE t.repository_id = sqlc.arg(repository_id) AND t.name = sqlc.arg(target_name)
      AND t.archived_at IS NULL AND r.action_name = sqlc.arg(action_name)
      AND r.source->>'type' <> 'pull-request' AND r.outcome_reason IS DISTINCT FROM 'SupersededByGitChange'
    ORDER BY (r.phase <> 'finished') DESC, r.finished_at DESC, r.queue_order DESC LIMIT 1
),false)::boolean AS ready;

-- name: SupersedeRetiredDependencies :exec
UPDATE git_trigger_deliveries d SET superseded_at = greatest(sqlc.arg(superseded_at)::timestamptz, d.created_at)
WHERE d.repository_id = sqlc.arg(repository_id) AND d.producer_run_id IS NOT NULL
  AND d.run_id IS NULL AND d.superseded_at IS NULL AND d.failed_at IS NULL
  AND (NOT EXISTS (
      SELECT FROM targets t
      JOIN repositories repo ON repo.id = t.repository_id AND repo.removed_at IS NULL
      JOIN catalog_revisions current_rev ON current_rev.id = t.catalog_revision_id
      JOIN catalog_revisions original_rev ON original_rev.id = d.catalog_revision_id
      JOIN catalog_targets current_target ON current_target.catalog_snapshot_id = current_rev.catalog_snapshot_id
        AND current_target.name = t.name
      JOIN catalog_targets original ON original.catalog_snapshot_id = original_rev.catalog_snapshot_id
        AND original.name = t.name
      WHERE t.id = d.target_id AND t.archived_at IS NULL
        AND current_target.definition->'spec'->'actions'->d.action_name =
            original.definition->'spec'->'actions'->d.action_name
  ) OR EXISTS (
      SELECT FROM git_trigger_deliveries g
      WHERE g.target_id = d.target_id AND g.action_name = d.action_name
        AND g.run_id IS NULL AND g.failed_at IS NULL AND g.superseded_at IS NULL
        AND NOT g.per_commit AND g.producer_run_id IS NULL AND g.parameters = d.parameters
        AND (g.review_required OR NOT d.review_required)
  ));
