-- name: CreateCatalogHealth :exec
INSERT INTO catalog_health (catalog_snapshot_id, name, source_path, source_document, definition, definition_digest)
VALUES (
    sqlc.arg(catalog_snapshot_id),
    sqlc.arg(name),
    sqlc.arg(source_path),
    sqlc.arg(source_document),
    sqlc.arg(definition)::jsonb,
    encode(sha256(convert_to((sqlc.arg(definition)::jsonb->'spec')::text, 'UTF8')), 'hex')
);

-- name: ListCatalogHealth :many
SELECT h.definition
FROM catalog_revisions AS r
JOIN catalog_health AS h ON h.catalog_snapshot_id = r.catalog_snapshot_id
WHERE r.id = sqlc.arg(catalog_revision_id)
ORDER BY h.name;

-- name: ListHealthAttachments :many
-- Check uniqueness before looking up a definition. A missing catalog on a
-- second matching Repository must not make a Stage mapping unambiguous.
-- An empty subject_type lists active attachments for polling. A detail
-- read also returns a row for a known subject without an attachment.
WITH attachments AS (
    SELECT 'target'::text AS subject_type, t.id AS subject_id, r.id AS repository_id,
           r.active_catalog_revision_id AS revision_id, ct.definition->'spec'->>'health' AS health_name,
           ''::text AS integration, NULL::timestamptz AS observed_at
    FROM targets t
    JOIN repositories r ON r.id = t.repository_id
    LEFT JOIN catalog_revisions rev ON rev.id = r.active_catalog_revision_id
        AND r.removed_at IS NULL AND t.archived_at IS NULL
    LEFT JOIN catalog_targets ct ON ct.catalog_snapshot_id = rev.catalog_snapshot_id AND ct.name = t.name
    WHERE (sqlc.arg(subject_type)::text = '' AND ct.definition->'spec' ? 'health')
       OR (sqlc.arg(subject_type)::text = 'target' AND t.id = sqlc.arg(subject_id))
    UNION ALL
    SELECT 'stage'::text, s.id, mapped.id, mapped.active_catalog_revision_id, s.health_name,
           s.integration, s.last_observed_at
    FROM promotion_stages s
    LEFT JOIN LATERAL (
        SELECT r.id, r.active_catalog_revision_id, count(*) OVER () AS matches
        FROM repositories r
        WHERE r.removed_at IS NULL AND r.clone_url = s.repository_url
          AND sqlc.arg(integrations)::jsonb->s.integration->'repositories' ? r.name
    ) mapped ON mapped.matches = 1
    WHERE s.archived_at IS NULL
      AND sqlc.arg(integrations)::jsonb->s.integration->>'cluster' = s.cluster_name
      AND ((sqlc.arg(subject_type)::text = '' AND s.health_name IS NOT NULL)
           OR (sqlc.arg(subject_type)::text = 'stage' AND s.id = sqlc.arg(subject_id)))
)
SELECT a.subject_type, a.subject_id, a.repository_id, a.revision_id, coalesce(repo.name, '')::text AS repository_name, a.integration, a.observed_at,
       (a.health_name IS NOT NULL)::boolean AS attached, coalesce(a.health_name, '')::text AS health_name,
       h.definition, h.definition_digest
FROM attachments a
LEFT JOIN repositories repo ON repo.id = a.repository_id
LEFT JOIN catalog_revisions rev ON rev.id = a.revision_id
LEFT JOIN catalog_health h ON h.catalog_snapshot_id = rev.catalog_snapshot_id AND h.name = a.health_name
ORDER BY a.subject_type, a.subject_id;

-- name: ListHealthObservations :many
SELECT metric_name, evaluated_at, valid_until, value, diagnostic
FROM health_observations
WHERE repository_id = sqlc.arg(repository_id)
  AND catalog_revision_id = sqlc.arg(catalog_revision_id)
  AND health_name = sqlc.arg(health_name)
  AND definition_digest = sqlc.arg(definition_digest);

-- name: UpsertHealthObservation :exec
-- Serialize with catalog activation and discard responses from retired revisions.
INSERT INTO health_observations (
    repository_id, health_name, metric_name, catalog_revision_id, definition_digest,
    evaluated_at, valid_until, value, diagnostic
)
SELECT r.id, h.name, sqlc.arg(metric_name), rev.id, h.definition_digest,
       sqlc.arg(evaluated_at), sqlc.arg(valid_until), sqlc.narg(value), sqlc.narg(diagnostic)
FROM repositories r
JOIN catalog_revisions rev ON rev.id = r.active_catalog_revision_id
JOIN catalog_health h ON h.catalog_snapshot_id = rev.catalog_snapshot_id
WHERE r.id = sqlc.arg(repository_id) AND r.removed_at IS NULL
  AND r.active_catalog_revision_id = sqlc.arg(catalog_revision_id)
  AND h.name = sqlc.arg(health_name) AND h.definition_digest = sqlc.arg(definition_digest)
FOR SHARE OF r
ON CONFLICT (repository_id, health_name, metric_name) DO UPDATE
SET catalog_revision_id = EXCLUDED.catalog_revision_id,
    definition_digest = EXCLUDED.definition_digest,
    evaluated_at = EXCLUDED.evaluated_at,
    valid_until = EXCLUDED.valid_until,
    value = EXCLUDED.value,
    diagnostic = EXCLUDED.diagnostic
WHERE health_observations.evaluated_at < EXCLUDED.evaluated_at;

-- name: DeleteHealthObservations :exec
DELETE FROM health_observations WHERE repository_id = sqlc.arg(repository_id);

-- name: ListHealthMarkers :many
SELECT changes.id, changes.event_time, changes.outcome, changes.action
FROM (
    SELECT r.id, r.finished_at AS event_time, coalesce(r.outcome, '')::text AS outcome, r.action_name AS action
    FROM runs r
    WHERE sqlc.arg(subject_type)::text = 'target' AND r.target_id = sqlc.arg(subject_id)
      AND r.finished_at BETWEEN sqlc.arg(window_start) AND sqlc.arg(window_end)
      AND r.outcome IS NOT NULL
    UNION ALL
    SELECT p.id, p.kargo_outcome_observed_at, lower(p.kargo_outcome_phase), ''::text
    FROM promotions p
    WHERE sqlc.arg(subject_type)::text = 'stage' AND p.stage_id = sqlc.arg(subject_id)
      AND p.kargo_outcome_observed_at BETWEEN sqlc.arg(window_start) AND sqlc.arg(window_end)
      AND p.kargo_outcome_phase IS NOT NULL
) changes
ORDER BY changes.event_time DESC, changes.id DESC
LIMIT sqlc.arg(max_markers);
