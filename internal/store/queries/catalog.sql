-- name: LockActiveRepository :one
SELECT id, active_catalog_revision_id, commit_indexing_mode,
    coalesce((SELECT v.commit_sha FROM catalog_revisions v WHERE v.id = repositories.active_catalog_revision_id), '')::text AS base_sha
FROM repositories
WHERE repositories.id = sqlc.arg(id)
  AND removed_at IS NULL
FOR NO KEY UPDATE;

-- name: FindCatalogRevisionID :one
SELECT id
FROM catalog_revisions
WHERE repository_id = sqlc.arg(repository_id)
  AND commit_sha = sqlc.arg(commit_sha);

-- name: CreateCatalogRevision :exec
INSERT INTO catalog_revisions (
    id,
    repository_id,
    commit_sha,
    catalog_snapshot_id,
    created_at
) VALUES (
    sqlc.arg(id),
    sqlc.arg(repository_id),
    sqlc.arg(commit_sha),
    sqlc.arg(catalog_snapshot_id),
    sqlc.arg(created_at)
);

-- name: CatalogSnapshotID :one
SELECT encode(
    sha256(convert_to(sqlc.arg(contents)::jsonb::text, 'UTF8')),
    'hex'
)::text;

-- name: CreateCatalogSnapshot :execrows
INSERT INTO catalog_snapshots (
    id,
    created_at
) VALUES (
    sqlc.arg(id),
    sqlc.arg(created_at)
)
ON CONFLICT (id) DO NOTHING;

-- name: CreateCatalogRuntime :exec
INSERT INTO catalog_runtimes (
    catalog_snapshot_id,
    name,
    source_path,
    source_document,
    definition
) VALUES (
    sqlc.arg(catalog_snapshot_id),
    sqlc.arg(name),
    sqlc.arg(source_path),
    sqlc.arg(source_document),
    sqlc.arg(definition)
);

-- name: CreateCatalogTarget :exec
INSERT INTO catalog_targets (
    catalog_snapshot_id,
    name,
    source_path,
    source_document,
    definition
) VALUES (
    sqlc.arg(catalog_snapshot_id),
    sqlc.arg(name),
    sqlc.arg(source_path),
    sqlc.arg(source_document),
    sqlc.arg(definition)
);

-- name: CreateCatalogGate :exec
INSERT INTO catalog_gates (
    catalog_snapshot_id,
    name,
    source_path,
    source_document,
    definition,
    definition_digest,
    subject_scoped
) VALUES (
    sqlc.arg(catalog_snapshot_id),
    sqlc.arg(name),
    sqlc.arg(source_path),
    sqlc.arg(source_document),
    sqlc.arg(definition),
    sqlc.arg(definition_digest),
    sqlc.arg(subject_scoped)
);

-- name: ActivateCatalogRevision :exec
UPDATE repositories
SET per_commit_git = sqlc.arg(per_commit_git),
    refresh_status = 'succeeded',
    observed_commit_sha = sqlc.arg(commit_sha),
    last_refresh_attempted_at = sqlc.arg(attempted_at),
    last_refresh_succeeded_at = sqlc.arg(attempted_at),
    last_refresh_error = NULL,
    refresh_failure_started_at = NULL,
    active_catalog_revision_id = sqlc.arg(catalog_revision_id)
WHERE id = sqlc.arg(repository_id)
  AND removed_at IS NULL;

-- name: GetActiveCatalogRevision :one
SELECT
    catalog_revisions.id,
    catalog_revisions.commit_sha,
    catalog_revisions.created_at
FROM repositories
JOIN catalog_revisions
  ON catalog_revisions.id = repositories.active_catalog_revision_id
WHERE repositories.id = sqlc.arg(repository_id)
  AND repositories.removed_at IS NULL;

-- name: GetCatalogRevision :one
SELECT id, commit_sha, created_at
FROM catalog_revisions
WHERE id = sqlc.arg(id)
  AND repository_id = sqlc.arg(repository_id);

-- name: ListCatalogRuntimes :many
SELECT catalog_runtimes.definition
FROM catalog_revisions
JOIN catalog_runtimes
  ON catalog_runtimes.catalog_snapshot_id = catalog_revisions.catalog_snapshot_id
WHERE catalog_revisions.id = sqlc.arg(catalog_revision_id)
ORDER BY name;

-- name: ListCatalogTargets :many
SELECT catalog_targets.definition
FROM catalog_revisions
JOIN catalog_targets
  ON catalog_targets.catalog_snapshot_id = catalog_revisions.catalog_snapshot_id
WHERE catalog_revisions.id = sqlc.arg(catalog_revision_id)
ORDER BY name;

-- name: ListCatalogGates :many
SELECT catalog_gates.definition
FROM catalog_revisions
JOIN catalog_gates
  ON catalog_gates.catalog_snapshot_id = catalog_revisions.catalog_snapshot_id
WHERE catalog_revisions.id = sqlc.arg(catalog_revision_id)
ORDER BY name;

-- name: ListRepositoryTargetStates :many
SELECT id, name, desired_commit_sha, archived_at
FROM targets
WHERE repository_id = sqlc.arg(repository_id)
ORDER BY name;

-- name: ArchiveMissingTargets :many
UPDATE targets
SET updated_at = sqlc.arg(updated_at),
    archived_at = sqlc.arg(updated_at)
WHERE repository_id = sqlc.arg(repository_id)
  AND archived_at IS NULL
  AND NOT (name = ANY(sqlc.arg(active_names)::text[]))
RETURNING id;

-- name: UpsertTargetState :exec
INSERT INTO targets (
    id,
    repository_id,
    name,
    catalog_revision_id,
    desired_commit_sha,
    maximum_active_runs,
    strict_fifo,
    created_at,
    updated_at,
    archived_at
) VALUES (
    sqlc.arg(id),
    sqlc.arg(repository_id),
    sqlc.arg(name),
    sqlc.arg(catalog_revision_id),
    sqlc.arg(desired_commit_sha),
    sqlc.arg(maximum_active_runs),
    sqlc.arg(strict_fifo),
    sqlc.arg(updated_at),
    sqlc.arg(updated_at),
    NULL
)
ON CONFLICT (repository_id, name) DO UPDATE
SET catalog_revision_id = EXCLUDED.catalog_revision_id,
    desired_commit_sha = EXCLUDED.desired_commit_sha,
    maximum_active_runs = EXCLUDED.maximum_active_runs,
    strict_fifo = EXCLUDED.strict_fifo,
    updated_at = EXCLUDED.updated_at,
    archived_at = NULL;

-- name: ListCatalogTargetStates :many
SELECT id, name, desired_commit_sha
FROM targets
WHERE catalog_revision_id = sqlc.arg(catalog_revision_id)
  AND archived_at IS NULL
ORDER BY name;

-- name: ListActiveTargets :many
SELECT
    targets.id,
    targets.repository_id,
    repositories.name AS repository_name,
    catalog_revisions.id AS catalog_revision_id,
    catalog_revisions.commit_sha AS catalog_commit_sha,
    targets.desired_commit_sha,
    catalog_targets.definition
FROM targets
JOIN repositories
  ON repositories.id = targets.repository_id
JOIN catalog_revisions
  ON catalog_revisions.id = targets.catalog_revision_id
JOIN catalog_targets
  ON catalog_targets.catalog_snapshot_id = catalog_revisions.catalog_snapshot_id
 AND catalog_targets.name = targets.name
LEFT JOIN runs AS successful_sync
  ON successful_sync.id = targets.last_successful_sync_run_id
WHERE targets.archived_at IS NULL
  AND repositories.removed_at IS NULL
  AND (
      sqlc.narg(sync_status)::text IS NULL
      OR (
          (catalog_targets.definition->'spec'->'actions') ? 'sync'
          AND CASE
              WHEN successful_sync.target_relevance_commit_sha IS NULL
                  THEN sqlc.narg(sync_status) IN ('unknown', 'different-or-unknown')
              WHEN successful_sync.target_relevance_commit_sha = targets.desired_commit_sha
                  THEN sqlc.narg(sync_status) = 'matched'
              ELSE sqlc.narg(sync_status) IN ('different', 'different-or-unknown')
          END
      )
  )
  AND (
      sqlc.narg(repository_id)::uuid IS NULL
      OR targets.repository_id = sqlc.narg(repository_id)
  )
  AND (
      sqlc.narg(runtime)::text IS NULL
      OR catalog_targets.definition->'spec'->>'runtime' = sqlc.narg(runtime)
  )
  AND (
      sqlc.narg(placement)::text IS NULL
      OR EXISTS (
          SELECT 1
          FROM jsonb_each(
              catalog_targets.definition->'spec'->'actions'
          ) AS action(name, definition)
          WHERE coalesce(
              nullif(action.definition->>'placement', ''),
              catalog_targets.definition->'spec'->>'placement'
          ) = sqlc.narg(placement)
      )
  )
  AND (
      sqlc.narg(search_query)::text IS NULL
      OR strpos(lower(targets.name), lower(sqlc.narg(search_query))) > 0
      OR strpos(lower(repositories.name), lower(sqlc.narg(search_query))) > 0
      OR strpos(
          lower(coalesce(catalog_targets.definition->'metadata'->>'title', '')),
          lower(sqlc.narg(search_query))
      ) > 0
      OR EXISTS (
          SELECT 1
          FROM jsonb_object_keys(
              catalog_targets.definition->'spec'->'actions'
          ) AS action(name)
          WHERE strpos(lower(action.name), lower(sqlc.narg(search_query))) > 0
      )
  )
ORDER BY
    lower(coalesce(
        nullif(catalog_targets.definition->'metadata'->>'title', ''),
        targets.name
    )),
    lower(repositories.name),
    targets.name
LIMIT sqlc.arg(result_limit)
OFFSET sqlc.arg(result_offset);

-- name: GetTarget :one
SELECT
    targets.id,
    targets.repository_id,
    repositories.name AS repository_name,
    catalog_revisions.id AS catalog_revision_id,
    catalog_revisions.commit_sha AS catalog_commit_sha,
    targets.desired_commit_sha,
    targets.archived_at,
    EXISTS (
        SELECT FROM target_dependencies d
        WHERE d.repository_id = targets.repository_id
          AND (d.consumer_id = targets.id OR d.producer_id = targets.id)
    ) AS has_dependencies,
    catalog_targets.definition
FROM targets
JOIN repositories
  ON repositories.id = targets.repository_id
JOIN catalog_revisions
  ON catalog_revisions.id = targets.catalog_revision_id
JOIN catalog_targets
  ON catalog_targets.catalog_snapshot_id = catalog_revisions.catalog_snapshot_id
 AND catalog_targets.name = targets.name
WHERE targets.id = sqlc.arg(id);

-- name: GetActiveTargetByName :one
SELECT
    targets.id,
    targets.repository_id,
    repositories.name AS repository_name,
    catalog_revisions.id AS catalog_revision_id,
    catalog_revisions.commit_sha AS catalog_commit_sha,
    targets.desired_commit_sha,
    targets.archived_at,
    catalog_targets.definition
FROM targets
JOIN repositories
  ON repositories.id = targets.repository_id
JOIN catalog_revisions
  ON catalog_revisions.id = targets.catalog_revision_id
JOIN catalog_targets
  ON catalog_targets.catalog_snapshot_id = catalog_revisions.catalog_snapshot_id
 AND catalog_targets.name = targets.name
WHERE targets.repository_id = sqlc.arg(repository_id)
  AND targets.name = sqlc.arg(name)
  AND targets.archived_at IS NULL
  AND repositories.removed_at IS NULL;

-- name: ListTargetSyncCheckpoints :many
SELECT
    targets.id AS target_id,
    attempted.id AS last_attempted_sync_run_id,
    attempted.target_relevance_commit_sha AS last_attempted_sync_relevance_commit_sha,
    attempted.phase AS last_attempted_sync_phase,
    attempted.outcome AS last_attempted_sync_outcome,
    attempted.created_at AS last_attempted_sync_created_at,
    attempted.assigned_at AS last_attempted_sync_assigned_at,
    attempted.preparing_at AS last_attempted_sync_preparing_at,
    attempted.started_at AS last_attempted_sync_started_at,
    attempted.finished_at AS last_attempted_sync_finished_at,
    attempted.cancellation_requested_at AS last_attempted_sync_cancellation_requested_at,
    successful.id AS last_successful_sync_run_id,
    successful.target_relevance_commit_sha AS last_successful_sync_relevance_commit_sha,
    successful.phase AS last_successful_sync_phase,
    successful.outcome AS last_successful_sync_outcome,
    successful.created_at AS last_successful_sync_created_at,
    successful.assigned_at AS last_successful_sync_assigned_at,
    successful.preparing_at AS last_successful_sync_preparing_at,
    successful.started_at AS last_successful_sync_started_at,
    successful.finished_at AS last_successful_sync_finished_at,
    successful.cancellation_requested_at AS last_successful_sync_cancellation_requested_at
FROM targets
LEFT JOIN run_details AS attempted
  ON attempted.id = targets.last_attempted_sync_run_id
LEFT JOIN run_details AS successful
  ON successful.id = targets.last_successful_sync_run_id
WHERE targets.id = ANY(sqlc.arg(target_ids)::uuid[])
ORDER BY targets.id;

-- name: CountActiveTargets :one
SELECT count(*)
FROM targets
JOIN repositories
  ON repositories.id = targets.repository_id
JOIN catalog_revisions
  ON catalog_revisions.id = targets.catalog_revision_id
JOIN catalog_targets
  ON catalog_targets.catalog_snapshot_id = catalog_revisions.catalog_snapshot_id
 AND catalog_targets.name = targets.name
LEFT JOIN runs AS successful_sync
  ON successful_sync.id = targets.last_successful_sync_run_id
WHERE targets.archived_at IS NULL
  AND repositories.removed_at IS NULL
  AND (
      sqlc.narg(sync_status)::text IS NULL
      OR (
          (catalog_targets.definition->'spec'->'actions') ? 'sync'
          AND CASE
              WHEN successful_sync.target_relevance_commit_sha IS NULL
                  THEN sqlc.narg(sync_status) IN ('unknown', 'different-or-unknown')
              WHEN successful_sync.target_relevance_commit_sha = targets.desired_commit_sha
                  THEN sqlc.narg(sync_status) = 'matched'
              ELSE sqlc.narg(sync_status) IN ('different', 'different-or-unknown')
          END
      )
  )
  AND (
      sqlc.narg(repository_id)::uuid IS NULL
      OR targets.repository_id = sqlc.narg(repository_id)
  )
  AND (
      sqlc.narg(runtime)::text IS NULL
      OR catalog_targets.definition->'spec'->>'runtime' = sqlc.narg(runtime)
  )
  AND (
      sqlc.narg(placement)::text IS NULL
      OR EXISTS (
          SELECT 1
          FROM jsonb_each(
              catalog_targets.definition->'spec'->'actions'
          ) AS action(name, definition)
          WHERE coalesce(
              nullif(action.definition->>'placement', ''),
              catalog_targets.definition->'spec'->>'placement'
          ) = sqlc.narg(placement)
      )
  )
  AND (
      sqlc.narg(search_query)::text IS NULL
      OR strpos(lower(targets.name), lower(sqlc.narg(search_query))) > 0
      OR strpos(lower(repositories.name), lower(sqlc.narg(search_query))) > 0
      OR strpos(
          lower(coalesce(catalog_targets.definition->'metadata'->>'title', '')),
          lower(sqlc.narg(search_query))
      ) > 0
      OR EXISTS (
          SELECT 1
          FROM jsonb_object_keys(
              catalog_targets.definition->'spec'->'actions'
          ) AS action(name)
          WHERE strpos(lower(action.name), lower(sqlc.narg(search_query))) > 0
      )
  );

-- name: ListActiveTargetPlacementUsage :many
WITH active_target_actions AS (
    SELECT
        targets.id AS target_id,
        coalesce(
            nullif(action.definition->>'placement', ''),
            catalog_targets.definition->'spec'->>'placement'
        ) AS placement_name
    FROM targets
    JOIN repositories
      ON repositories.id = targets.repository_id
    JOIN catalog_revisions
      ON catalog_revisions.id = targets.catalog_revision_id
    JOIN catalog_targets
      ON catalog_targets.catalog_snapshot_id = catalog_revisions.catalog_snapshot_id
     AND catalog_targets.name = targets.name
    CROSS JOIN LATERAL jsonb_each(
        catalog_targets.definition->'spec'->'actions'
    ) AS action(name, definition)
    WHERE targets.archived_at IS NULL
      AND repositories.removed_at IS NULL
)
SELECT placement_name::text AS placement_name, count(DISTINCT target_id) AS target_count
FROM active_target_actions
WHERE placement_name IS NOT NULL
  AND placement_name <> ''
GROUP BY placement_name
ORDER BY placement_name;

-- name: EnsureOrderedDeliveryTarget :exec
INSERT INTO targets (
    id, repository_id, name, catalog_revision_id, desired_commit_sha, maximum_active_runs, strict_fifo, created_at, updated_at
) VALUES (
    sqlc.arg(id), sqlc.arg(repository_id), sqlc.arg(name), sqlc.arg(catalog_revision_id), sqlc.arg(commit_sha),
    1, true, sqlc.arg(attempted_at), sqlc.arg(attempted_at)
)
ON CONFLICT (repository_id, name) DO NOTHING;
