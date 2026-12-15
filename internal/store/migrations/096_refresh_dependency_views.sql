-- +goose Up
-- Some databases reached version 95 before the dependency views exposed
-- propagates. Rebuild the whole chain because PostgreSQL expands d.* when
-- target_dependency_state is created.
DROP VIEW blocked_dependency_actions, target_dependency_state, target_dependencies;

-- File publications belong to an Action. A structured key can be published
-- by any of the Actions sharing a Target's current output set.
CREATE VIEW target_dependencies AS
SELECT t.repository_id, t.id AS consumer_id, t.name AS consumer, act.key AS action_name,
       p.id AS producer_id, p.name AS producer, ref.value->>'action' AS producer_action,
       ref.input_name, ref.value->>'key' AS output_key,
       CASE WHEN NOT (ref.value ? 'key') THEN coalesce(ref.value->>'name', ref.input_name) END AS file_name,
       act.value->'triggers' AS triggers,
       EXISTS (
           SELECT FROM jsonb_array_elements(act.value->'triggers') AS tr(value)
           WHERE tr.value->'dependency'->'inputs' ? ref.input_name
              OR (ref.input_name IS NULL AND tr.value->'dependency'->'targets' ? p.name)
       ) AS propagates
FROM targets t
JOIN repositories repo ON repo.id = t.repository_id AND repo.removed_at IS NULL
JOIN catalog_revisions rev ON rev.id = t.catalog_revision_id
JOIN catalog_targets ct ON ct.catalog_snapshot_id = rev.catalog_snapshot_id AND ct.name = t.name
CROSS JOIN LATERAL jsonb_each(ct.definition->'spec'->'actions') AS act(key, value)
CROSS JOIN LATERAL (
    SELECT i.key AS input_name, i.value->'targetOutput' AS value
    FROM jsonb_each(act.value->'inputs') AS i(key, value) WHERE i.value ? 'targetOutput'
    UNION ALL
    SELECT NULL::text, dep.value FROM jsonb_array_elements(act.value->'dependsOn') AS dep(value)
) ref
JOIN targets p ON p.repository_id = t.repository_id AND p.name = ref.value->>'target'
WHERE t.archived_at IS NULL AND p.archived_at IS NULL;

CREATE VIEW target_dependency_state AS
SELECT d.*, latest.id AS producer_run_id, a.id AS artifact_id,
       CASE
         WHEN latest.phase <> 'finished' OR pending.waiting THEN 'waiting'
         WHEN latest.outcome <> 'succeeded' OR pending.failed_at > coalesce(latest.finished_at,'-infinity')
           THEN 'blocked'
         WHEN d.input_name IS NULL AND latest.id IS NULL THEN 'missing'
         WHEN d.input_name IS NOT NULL AND (a.id IS NULL OR
              (d.output_key IS NOT NULL AND NOT (a.output_sensitivity ? d.output_key))) THEN 'missing'
         ELSE 'current'
       END AS state
FROM target_dependencies d
LEFT JOIN target_output_sets s ON d.output_key IS NOT NULL AND s.target_id = d.producer_id
LEFT JOIN target_outputs f ON f.target_id = d.producer_id AND f.action_name = d.producer_action AND f.output_name = d.file_name
LEFT JOIN artifacts a ON a.id = coalesce(f.artifact_id,s.artifact_id)
LEFT JOIN LATERAL (
    SELECT r.id, r.phase, r.outcome, r.finished_at FROM runs r
    WHERE r.target_id = d.producer_id AND r.source->>'type' <> 'pull-request'
      AND (r.action_name = d.producer_action OR r.action_name = ANY(s.publishers))
      AND r.outcome_reason IS DISTINCT FROM 'SupersededByGitChange'
    ORDER BY (r.phase <> 'finished') DESC, r.finished_at DESC, r.queue_order DESC LIMIT 1
) latest ON true
LEFT JOIN LATERAL (
    SELECT bool_or(g.failed_at IS NULL) AS waiting, max(g.failed_at) AS failed_at
    FROM git_trigger_deliveries g
    WHERE g.target_id = d.producer_id AND g.run_id IS NULL AND g.superseded_at IS NULL
      AND (g.action_name = d.producer_action OR g.action_name = ANY(s.publishers))
) pending ON true;

-- A grandparent may still be running before the intermediate trigger has a
-- delivery of its own. Follow only edges that can propagate that event.
CREATE VIEW blocked_dependency_actions AS
WITH RECURSIVE blocked(target_id, action_name, propagates) AS (
    SELECT consumer_id, action_name, propagates FROM target_dependency_state WHERE state <> 'current'
    UNION
    SELECT d.consumer_id, d.action_name, d.propagates
    FROM blocked b JOIN target_dependencies d ON d.producer_id = b.target_id
    LEFT JOIN target_output_sets s ON s.target_id = d.producer_id AND d.output_key IS NOT NULL
    WHERE b.propagates AND (b.action_name = d.producer_action OR b.action_name = ANY(s.publishers))
)
SELECT * FROM blocked;

-- +goose Down
-- These definitions already match the version 95 schema.
SELECT 1;
