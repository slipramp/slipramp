-- name: UpsertPromotionStage :execrows
INSERT INTO promotion_stages (
    id,
    integration,
    cluster_name,
    project,
    name,
    kubernetes_uid,
    resource_version,
    application,
    environment,
    repository_name,
    repository_url,
    target_branch,
    source_paths,
    gate_names,
    requested_freight_json,
    freight_json,
    candidate_freight_json,
    stage_status_json,
    auto_promotion_enabled,
    health_name,
    health_status,
    argo_application_namespace,
    successful_render_acknowledgement,
    first_observed_at,
    last_observed_at,
    archived_at
) VALUES (
    sqlc.arg(id),
    sqlc.arg(integration),
    sqlc.arg(cluster_name),
    sqlc.arg(project),
    sqlc.arg(name),
    sqlc.arg(kubernetes_uid),
    sqlc.arg(resource_version),
    sqlc.arg(application),
    sqlc.arg(environment),
    sqlc.arg(repository_name),
    sqlc.arg(repository_url),
    sqlc.arg(target_branch),
    sqlc.arg(source_paths),
    sqlc.arg(gate_names),
    sqlc.arg(requested_freight_json),
    sqlc.arg(freight_json),
    sqlc.arg(candidate_freight_json),
    sqlc.arg(stage_status_json),
    sqlc.arg(auto_promotion_enabled),
    sqlc.narg(health_name),
    sqlc.narg(health_status),
    sqlc.narg(argo_application_namespace),
    sqlc.narg(successful_render_acknowledgement),
    sqlc.arg(first_observed_at),
    sqlc.arg(last_observed_at),
    sqlc.narg(archived_at)
)
ON CONFLICT (integration, project, name) DO UPDATE
SET cluster_name = EXCLUDED.cluster_name,
    kubernetes_uid = EXCLUDED.kubernetes_uid,
    resource_version = EXCLUDED.resource_version,
    application = EXCLUDED.application,
    environment = EXCLUDED.environment,
    repository_name = EXCLUDED.repository_name,
    repository_url = EXCLUDED.repository_url,
    target_branch = EXCLUDED.target_branch,
    source_paths = EXCLUDED.source_paths,
    gate_names = EXCLUDED.gate_names,
    requested_freight_json = EXCLUDED.requested_freight_json,
    freight_json = EXCLUDED.freight_json,
    candidate_freight_json = EXCLUDED.candidate_freight_json,
    stage_status_json = EXCLUDED.stage_status_json,
    auto_promotion_enabled = EXCLUDED.auto_promotion_enabled,
    health_name = EXCLUDED.health_name,
    health_status = EXCLUDED.health_status,
    argo_application_namespace = EXCLUDED.argo_application_namespace,
    successful_render_acknowledgement = COALESCE(
        EXCLUDED.successful_render_acknowledgement,
        promotion_stages.successful_render_acknowledgement
    ),
    last_observed_at = EXCLUDED.last_observed_at,
    archived_at = EXCLUDED.archived_at
WHERE promotion_stages.cluster_name = EXCLUDED.cluster_name
  AND promotion_stages.last_observed_at <= EXCLUDED.last_observed_at;

-- name: GetPromotionStage :one
SELECT *
FROM promotion_stages
WHERE id = sqlc.arg(id);

-- name: GetPromotionStageByIdentity :one
SELECT *
FROM promotion_stages
WHERE integration = sqlc.arg(integration)
  AND project = sqlc.arg(project)
  AND name = sqlc.arg(name);

-- name: ListPromotionStages :many
SELECT *
FROM promotion_stages
ORDER BY integration, project, name;

-- name: UpsertPromotionStagePolicy :one
INSERT INTO promotion_stage_policies (
    stage_id,
    mode,
    expires_at,
    reason,
    updated_by_principal_id,
    updated_by_snapshot,
    updated_at
) SELECT
    sqlc.arg(stage_id),
    sqlc.arg(mode),
    sqlc.narg(expires_at),
    sqlc.narg(reason),
    sqlc.arg(updated_by_principal_id),
    sqlc.arg(updated_by_snapshot),
    sqlc.arg(updated_at)
WHERE sqlc.arg(mode)::text <> 'review-required'
   OR EXISTS (
       SELECT 1
       FROM promotion_stages
       JOIN repositories
         ON repositories.name = promotion_stages.repository_name
        AND repositories.clone_url = promotion_stages.repository_url
        AND repositories.removed_at IS NULL
       WHERE promotion_stages.id = sqlc.arg(stage_id)
         AND application <> ''
         AND environment <> ''
         AND repository_name <> ''
         AND repository_url <> ''
         AND target_branch <> ''
         AND cardinality(source_paths) > 0
   )
ON CONFLICT (stage_id) DO UPDATE
SET mode = EXCLUDED.mode,
    expires_at = EXCLUDED.expires_at,
    reason = EXCLUDED.reason,
    updated_by_principal_id = EXCLUDED.updated_by_principal_id,
    updated_by_snapshot = EXCLUDED.updated_by_snapshot,
    updated_at = EXCLUDED.updated_at
WHERE promotion_stage_policies.updated_at <= EXCLUDED.updated_at
RETURNING *;

-- name: GetPromotionStagePolicy :one
SELECT *
FROM promotion_stage_policies
WHERE stage_id = sqlc.arg(stage_id);

-- name: ListPromotionStagePolicies :many
SELECT *
FROM promotion_stage_policies
WHERE stage_id = ANY(sqlc.arg(stage_ids)::uuid[]);

-- name: GetActivePromotionRepositoryByName :one
SELECT
    id,
    name,
    clone_url,
    branch,
    checkout_credential_name
FROM repositories
WHERE name = sqlc.arg(name)
  AND removed_at IS NULL;

-- name: CountActivePromotionGates :one
SELECT count(*)
FROM repositories
JOIN catalog_revisions
  ON catalog_revisions.id = repositories.active_catalog_revision_id
JOIN catalog_gates
  ON catalog_gates.catalog_snapshot_id = catalog_revisions.catalog_snapshot_id
WHERE repositories.id = sqlc.arg(repository_id)
  AND repositories.removed_at IS NULL
  AND catalog_gates.name = ANY(sqlc.arg(gate_names)::text[]);

-- name: CreatePromotionGate :exec
INSERT INTO promotion_gates (
    promotion_id,
    repository_id,
    gate_name,
    attachment_order
) VALUES (
    sqlc.arg(promotion_id),
    sqlc.arg(repository_id),
    sqlc.arg(gate_name),
    sqlc.arg(attachment_order)
);

-- name: ListPromotionGateNames :many
SELECT gate_name
FROM promotion_gates
WHERE promotion_id = sqlc.arg(promotion_id)
ORDER BY attachment_order;

-- name: UpsertKargoStageSnapshot :one
INSERT INTO kargo_stage_snapshots (
    snapshot_id,
    integration,
    cluster_name,
    observed_at,
    accepted_at
) VALUES (
    sqlc.arg(snapshot_id),
    sqlc.arg(integration),
    sqlc.arg(cluster_name),
    sqlc.arg(observed_at),
    sqlc.arg(accepted_at)
)
ON CONFLICT (integration, cluster_name) DO UPDATE
SET snapshot_id = EXCLUDED.snapshot_id,
    observed_at = EXCLUDED.observed_at,
    accepted_at = EXCLUDED.accepted_at
WHERE kargo_stage_snapshots.observed_at < EXCLUDED.observed_at
RETURNING *;

-- name: GetKargoStageSnapshot :one
SELECT *
FROM kargo_stage_snapshots
WHERE snapshot_id = sqlc.arg(snapshot_id);

-- name: LockKargoStageSnapshots :exec
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(integration), 0));

-- name: GetLatestKargoStageSnapshot :one
SELECT *
FROM kargo_stage_snapshots
WHERE integration = sqlc.arg(integration)
  AND cluster_name = sqlc.arg(cluster_name);

-- name: ArchiveMissingPromotionStages :exec
UPDATE promotion_stages
SET archived_at = sqlc.arg(archived_at)
WHERE integration = sqlc.arg(integration)
  AND cluster_name = sqlc.arg(cluster_name)
  AND archived_at IS NULL
  AND last_observed_at < sqlc.arg(archived_at);

-- name: CreatePromotion :one
INSERT INTO promotions (
    id,
    source,
    integration,
    external_promotion_id,
    request_digest,
    stage_id,
    source_stage_id,
    stage_snapshot,
    repository_id,
    repository_snapshot,
    base_revision,
    candidate_revision,
    candidate_branch,
    target_branch,
    policy_snapshot,
    selected_freight_snapshot,
    review_required,
    status,
    message,
    dispatch_attempt_count,
    next_dispatch_at,
    last_dispatch_at,
    dispatched_at,
    dispatch_failed_at,
    dispatch_diagnostic,
    kargo_promotion_uid,
    next_reconciliation_at,
    preparation_repository_id,
    preparation_catalog_revision_id,
    preparation_run_id,
    git_diff_artifact_id,
    argo_diff_artifact_id,
    requested_by_principal_id,
    requested_by_snapshot,
    created_at,
    preparation_completed_at,
    decided_at,
    expires_at,
    updated_at
) VALUES (
    sqlc.arg(id),
    sqlc.arg(source),
    sqlc.arg(integration),
    sqlc.arg(external_promotion_id),
    sqlc.narg(request_digest),
    sqlc.arg(stage_id),
    sqlc.narg(source_stage_id),
    sqlc.arg(stage_snapshot),
    sqlc.arg(repository_id),
    sqlc.arg(repository_snapshot),
    sqlc.narg(base_revision),
    sqlc.narg(candidate_revision),
    sqlc.narg(candidate_branch),
    sqlc.arg(target_branch),
    sqlc.arg(policy_snapshot),
    sqlc.narg(selected_freight_snapshot),
    sqlc.arg(review_required),
    sqlc.arg(status),
    sqlc.narg(message),
    sqlc.arg(dispatch_attempt_count),
    sqlc.narg(next_dispatch_at),
    sqlc.narg(last_dispatch_at),
    sqlc.narg(dispatched_at),
    sqlc.narg(dispatch_failed_at),
    sqlc.narg(dispatch_diagnostic),
    sqlc.narg(kargo_promotion_uid),
    sqlc.narg(next_reconciliation_at),
    sqlc.narg(preparation_repository_id),
    sqlc.narg(preparation_catalog_revision_id),
    sqlc.narg(preparation_run_id),
    sqlc.narg(git_diff_artifact_id),
    sqlc.narg(argo_diff_artifact_id),
    sqlc.arg(requested_by_principal_id),
    sqlc.arg(requested_by_snapshot),
    sqlc.arg(created_at),
    sqlc.narg(preparation_completed_at),
    sqlc.narg(decided_at),
    sqlc.narg(expires_at),
    sqlc.arg(updated_at)
)
RETURNING *;

-- name: GetPromotion :one
SELECT *
FROM promotions
WHERE id = sqlc.arg(id);

-- name: HasUnidentifiedPromotionCreation :one
SELECT EXISTS (
    SELECT 1 FROM promotions
    WHERE stage_id = sqlc.arg(stage_id)
      AND source = 'slipramp' AND dispatch_attempt_count > 0
      AND dispatched_at IS NULL AND dispatch_failed_at IS NULL AND cancellation_confirmed_at IS NULL
);

-- name: LockPromotionByExternalIdentity :one
SELECT *
FROM promotions
WHERE integration = sqlc.arg(integration)
  AND external_promotion_id = sqlc.arg(external_promotion_id)
FOR UPDATE;

-- name: HydrateOperatorPromotion :one
UPDATE promotions
SET request_digest = sqlc.arg(request_digest),
    base_revision = CASE
        WHEN repository_id IS NOT NULL AND sqlc.arg(has_git_context)::boolean THEN sqlc.arg(base_revision)::text
        ELSE base_revision
    END,
    candidate_revision = CASE
        WHEN repository_id IS NOT NULL AND sqlc.arg(has_git_context)::boolean THEN sqlc.arg(candidate_revision)::text
        ELSE candidate_revision
    END,
    candidate_branch = CASE
        WHEN repository_id IS NOT NULL AND sqlc.arg(has_git_context)::boolean THEN sqlc.arg(candidate_branch)::text
        ELSE candidate_branch
    END,
    status = CASE WHEN review_required THEN 'preparing' ELSE 'approved' END,
    next_reconciliation_at = CASE
        WHEN review_required THEN NULL
        ELSE next_reconciliation_at
    END,
    message = NULL,
    updated_at = GREATEST(updated_at, sqlc.arg(hydrated_at)::timestamptz)
WHERE cancellation_requested_at IS NULL
  AND id = sqlc.arg(id)
  AND source = 'slipramp'
  AND ((review_required AND status = 'creating') OR (NOT review_required AND status = 'approved'))
  AND request_digest IS NULL
RETURNING *;

-- name: LockNextPromotionCreationDispatch :one
SELECT *
FROM promotions
WHERE cancellation_requested_at IS NULL
  AND source = 'slipramp'
  AND next_dispatch_at <= least(sqlc.arg(due_at)::timestamptz, sqlc.arg(checked_at)::timestamptz)
  AND dispatched_at IS NULL
  AND dispatch_failed_at IS NULL
  AND stage_snapshot ->> 'cluster' = sqlc.arg(cluster_name)::text
  AND (
      review_required
      OR dispatch_attempt_count > 0
      OR (
          NOT EXISTS (
              SELECT FROM promotion_server_gate_checks(sqlc.arg(checked_at)::timestamptz) c
              WHERE c.promotion_id = promotions.id AND NOT (c.passing OR c.overridden)
          )
          AND NOT EXISTS (
              SELECT FROM promotion_gates g WHERE g.promotion_id = promotions.id AND g.released_at IS NULL
                AND NOT EXISTS (
                    SELECT FROM eligible_gate_evidence(sqlc.arg(evaluator_process_id)::uuid, sqlc.arg(checked_at)) e
                    WHERE e.subject_type = 'promotion' AND e.subject_id = g.promotion_id AND e.gate_name = g.gate_name
                )
          )
      )
  )
ORDER BY next_dispatch_at, created_at, id
FOR UPDATE SKIP LOCKED
LIMIT 1;

-- name: ClaimPromotionCreationDispatch :one
UPDATE promotions
SET dispatch_attempt_count = dispatch_attempt_count + 1,
    server_gate_release_evidence = coalesce(server_gate_release_evidence, sqlc.narg(release_evidence)::jsonb),
    next_dispatch_at = sqlc.arg(next_dispatch_at),
    last_dispatch_at = sqlc.arg(claimed_at),
    dispatch_diagnostic = NULL,
    updated_at = sqlc.arg(claimed_at)
WHERE id = sqlc.arg(id)
  AND source = 'slipramp'
  AND dispatch_attempt_count = sqlc.arg(expected_attempt_count)
RETURNING *;

-- name: ExhaustPromotionCreationDispatch :one
UPDATE promotions
SET status = sqlc.arg(status),
    next_dispatch_at = NULL,
    next_reconciliation_at = NULL,
    dispatch_failed_at = sqlc.arg(failed_at),
    dispatch_diagnostic = sqlc.arg(diagnostic),
    updated_at = sqlc.arg(failed_at)
WHERE id = sqlc.arg(id)
  AND source = 'slipramp'
  AND dispatched_at IS NULL
  AND dispatch_failed_at IS NULL
RETURNING *;

-- name: MarkPromotionCallbackReleased :exec
UPDATE promotions SET callback_released = true, server_gate_release_evidence = sqlc.arg(release_evidence)
WHERE id = sqlc.arg(id);

-- name: LockPromotion :one
SELECT *
FROM promotions
WHERE id = sqlc.arg(id)
FOR UPDATE;

-- name: UpdatePromotionCreationDispatch :one
UPDATE promotions
SET cancellation_confirmed_at = sqlc.narg(cancellation_confirmed_at),
    external_promotion_id = sqlc.arg(external_promotion_id),
    status = sqlc.arg(status),
    message = sqlc.narg(message),
    next_dispatch_at = sqlc.narg(next_dispatch_at),
    dispatched_at = sqlc.narg(dispatched_at),
    dispatch_failed_at = sqlc.narg(dispatch_failed_at),
    dispatch_diagnostic = sqlc.narg(dispatch_diagnostic),
    kargo_promotion_uid = sqlc.narg(kargo_promotion_uid),
    next_reconciliation_at = sqlc.narg(next_reconciliation_at),
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id)
  AND source = 'slipramp'
  AND status = sqlc.arg(expected_status)
  AND dispatch_attempt_count = sqlc.arg(expected_attempt_count)
  AND kargo_promotion_uid IS NOT DISTINCT FROM sqlc.narg(expected_kargo_promotion_uid)::text
RETURNING *;

-- name: LockNextPromotionReconciliation :one
SELECT *
FROM promotions
WHERE cancellation_requested_at IS NULL
  AND next_reconciliation_at <= sqlc.arg(due_at)
  AND kargo_outcome_phase IS NULL
  AND (
      (status = 'approved' AND (source = 'kargo' OR kargo_promotion_uid IS NOT NULL))
      OR (source = 'slipramp' AND status = 'creating' AND kargo_promotion_uid IS NOT NULL)
  )
  AND stage_snapshot ->> 'cluster' = sqlc.arg(cluster_name)::text
ORDER BY next_reconciliation_at, created_at, id
FOR UPDATE SKIP LOCKED
LIMIT 1;

-- name: ClaimPromotionReconciliation :one
UPDATE promotions
SET next_reconciliation_at = sqlc.arg(next_reconciliation_at),
    last_reconciliation_at = sqlc.arg(claimed_at)
WHERE id = sqlc.arg(id)
  AND kargo_outcome_phase IS NULL
  AND (
      (status = 'approved' AND (source = 'kargo' OR kargo_promotion_uid IS NOT NULL))
      OR (source = 'slipramp' AND status = 'creating' AND kargo_promotion_uid IS NOT NULL)
  )
  AND next_reconciliation_at = sqlc.arg(expected_next_reconciliation_at)
RETURNING *;

-- name: UpdatePromotionReconciliation :one
UPDATE promotions
SET cancellation_confirmed_at = sqlc.narg(cancellation_confirmed_at),
    cancellation_conflict = sqlc.narg(cancellation_conflict),
    next_cancel_attempt_at = CASE
        WHEN sqlc.narg(cancellation_conflict)::text IS NOT NULL THEN NULL
        ELSE next_cancel_attempt_at
    END,
    status = sqlc.arg(status),
    message = sqlc.narg(message),
    kargo_promotion_uid = sqlc.narg(kargo_promotion_uid),
    next_reconciliation_at = sqlc.narg(next_reconciliation_at),
    kargo_outcome_phase = sqlc.narg(kargo_outcome_phase),
    kargo_outcome_observed_at = sqlc.narg(kargo_outcome_observed_at),
    kargo_outcome_diagnostic = sqlc.narg(kargo_outcome_diagnostic),
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id)
  AND status = sqlc.arg(expected_status)
  AND kargo_promotion_uid IS NOT DISTINCT FROM sqlc.narg(expected_kargo_promotion_uid)::text
  AND kargo_outcome_phase IS NOT DISTINCT FROM sqlc.narg(expected_kargo_outcome_phase)::text
RETURNING *;

-- name: CountPromotionReviews :one
SELECT count(*)
FROM promotions
WHERE (sqlc.narg(repository_id)::uuid IS NULL OR repository_id = sqlc.narg(repository_id))
  AND (
      sqlc.narg(commit_sha)::text IS NULL
      OR base_revision = sqlc.narg(commit_sha)
      OR candidate_revision = sqlc.narg(commit_sha)
  )
  AND (sqlc.narg(cancellation_state)::text IS NULL OR sqlc.narg(cancellation_state) = CASE
      WHEN cancellation_requested_at IS NULL THEN 'not-requested'
      WHEN cancellation_confirmed_at IS NOT NULL THEN 'completed'
      WHEN cancellation_conflict IS NOT NULL THEN 'blocked'
      WHEN kargo_outcome_phase IS NOT NULL OR dispatch_failed_at IS NOT NULL THEN 'overtaken'
      ELSE 'requested' END)
  AND (sqlc.narg(status)::text IS NULL OR status = sqlc.narg(status))
  AND (
      sqlc.narg(creation_dispatch)::text IS NULL
      OR (sqlc.narg(creation_dispatch) = 'not-applicable' AND source = 'kargo')
      OR (
          sqlc.narg(creation_dispatch) = 'awaiting-delivery'
          AND source = 'slipramp'
          AND next_dispatch_at IS NOT NULL
          AND dispatched_at IS NULL
          AND dispatch_failed_at IS NULL
      )
      OR (sqlc.narg(creation_dispatch) = 'stopped' AND source = 'slipramp' AND next_dispatch_at IS NULL
          AND dispatched_at IS NULL AND dispatch_failed_at IS NULL)
      OR (sqlc.narg(creation_dispatch) = 'delivered' AND source = 'slipramp' AND dispatched_at IS NOT NULL)
      OR (sqlc.narg(creation_dispatch) = 'failed' AND source = 'slipramp' AND dispatch_failed_at IS NOT NULL)
  )
  AND (sqlc.narg(kargo_outcome)::text IS NULL OR kargo_outcome_phase = sqlc.narg(kargo_outcome))
  AND (sqlc.narg(integration)::text IS NULL OR integration = sqlc.narg(integration))
  AND (sqlc.narg(stage_id)::uuid IS NULL OR stage_id = sqlc.narg(stage_id))
  AND (sqlc.narg(cluster_name)::text IS NULL OR stage_snapshot->>'cluster' = sqlc.narg(cluster_name))
  AND (sqlc.narg(project)::text IS NULL OR stage_snapshot->>'project' = sqlc.narg(project))
  AND (sqlc.narg(application)::text IS NULL OR stage_snapshot #>> '{enrichment,application}' = sqlc.narg(application));

-- name: ListPromotionReviews :many
SELECT *
FROM promotions
WHERE (sqlc.narg(repository_id)::uuid IS NULL OR repository_id = sqlc.narg(repository_id))
  AND (
      sqlc.narg(commit_sha)::text IS NULL
      OR base_revision = sqlc.narg(commit_sha)
      OR candidate_revision = sqlc.narg(commit_sha)
  )
  AND (sqlc.narg(cancellation_state)::text IS NULL OR sqlc.narg(cancellation_state) = CASE
      WHEN cancellation_requested_at IS NULL THEN 'not-requested'
      WHEN cancellation_confirmed_at IS NOT NULL THEN 'completed'
      WHEN cancellation_conflict IS NOT NULL THEN 'blocked'
      WHEN kargo_outcome_phase IS NOT NULL OR dispatch_failed_at IS NOT NULL THEN 'overtaken'
      ELSE 'requested' END)
  AND (sqlc.narg(status)::text IS NULL OR status = sqlc.narg(status))
  AND (
      sqlc.narg(creation_dispatch)::text IS NULL
      OR (sqlc.narg(creation_dispatch) = 'not-applicable' AND source = 'kargo')
      OR (
          sqlc.narg(creation_dispatch) = 'awaiting-delivery'
          AND source = 'slipramp'
          AND next_dispatch_at IS NOT NULL
          AND dispatched_at IS NULL
          AND dispatch_failed_at IS NULL
      )
      OR (sqlc.narg(creation_dispatch) = 'stopped' AND source = 'slipramp' AND next_dispatch_at IS NULL
          AND dispatched_at IS NULL AND dispatch_failed_at IS NULL)
      OR (sqlc.narg(creation_dispatch) = 'delivered' AND source = 'slipramp' AND dispatched_at IS NOT NULL)
      OR (sqlc.narg(creation_dispatch) = 'failed' AND source = 'slipramp' AND dispatch_failed_at IS NOT NULL)
  )
  AND (sqlc.narg(kargo_outcome)::text IS NULL OR kargo_outcome_phase = sqlc.narg(kargo_outcome))
  AND (sqlc.narg(integration)::text IS NULL OR integration = sqlc.narg(integration))
  AND (sqlc.narg(stage_id)::uuid IS NULL OR stage_id = sqlc.narg(stage_id))
  AND (sqlc.narg(cluster_name)::text IS NULL OR stage_snapshot->>'cluster' = sqlc.narg(cluster_name))
  AND (sqlc.narg(project)::text IS NULL OR stage_snapshot->>'project' = sqlc.narg(project))
  AND (sqlc.narg(application)::text IS NULL OR stage_snapshot #>> '{enrichment,application}' = sqlc.narg(application))
ORDER BY (status = 'pending' AND cancellation_requested_at IS NULL) DESC, created_at DESC, id DESC
LIMIT sqlc.arg(result_limit)
OFFSET sqlc.arg(result_offset)::bigint;

-- name: CountPendingPromotionsByStage :many
SELECT stage_id, count(*) AS pending_promotion_count
FROM promotions
WHERE cancellation_requested_at IS NULL
  AND status = 'pending'
  AND stage_id = ANY(sqlc.arg(stage_ids)::uuid[])
GROUP BY stage_id;

-- name: GetPromotionAwaitingDispatch :one
SELECT *
FROM promotions
WHERE cancellation_requested_at IS NULL
  AND review_required
  AND status = 'preparing'
  AND repository_id IS NOT NULL
  AND repository_snapshot IS NOT NULL
  AND target_branch IS NOT NULL
  AND base_revision IS NOT NULL
  AND candidate_revision IS NOT NULL
  AND candidate_branch IS NOT NULL
  AND preparation_run_id IS NULL
  AND (next_preparation_attempt_at IS NULL OR next_preparation_attempt_at <= sqlc.arg(attempted_at))
ORDER BY created_at, id
LIMIT 1;

-- name: ReservePromotionPreparationRevision :one
UPDATE promotions
SET preparation_repository_id = sqlc.arg(preparation_repository_id),
    preparation_catalog_revision_id = sqlc.arg(preparation_catalog_revision_id),
    updated_at = sqlc.arg(updated_at)
WHERE cancellation_requested_at IS NULL
  AND id = sqlc.arg(id)
  AND review_required
  AND status = 'preparing'
  AND preparation_run_id IS NULL
  AND (
      preparation_catalog_revision_id IS NULL
      OR (
          preparation_repository_id = sqlc.arg(preparation_repository_id)
          AND preparation_catalog_revision_id = sqlc.arg(preparation_catalog_revision_id)
      )
  )
RETURNING *;

-- name: GetPromotionWithFinishedPreparation :one
SELECT promotions.*
FROM promotions
JOIN runs ON runs.id = promotions.preparation_run_id
WHERE promotions.cancellation_requested_at IS NULL
  AND promotions.review_required
  AND promotions.status = 'preparing'
  AND promotions.repository_id IS NOT NULL
  AND promotions.repository_snapshot IS NOT NULL
  AND promotions.target_branch IS NOT NULL
  AND promotions.base_revision IS NOT NULL
  AND promotions.candidate_revision IS NOT NULL
  AND promotions.candidate_branch IS NOT NULL
  AND runs.phase = 'finished'
  AND (promotions.next_preparation_attempt_at IS NULL
       OR promotions.next_preparation_attempt_at <= sqlc.arg(attempted_at))
ORDER BY promotions.created_at, promotions.id
LIMIT 1;

-- name: UpdatePromotionPreparationFailure :one
UPDATE promotions
SET preparation_failure_count = sqlc.arg(preparation_failure_count),
    next_preparation_attempt_at = sqlc.narg(next_preparation_attempt_at),
    status = sqlc.arg(status),
    preparation_completed_at = sqlc.narg(preparation_completed_at),
    message = sqlc.arg(message)::text,
    updated_at = sqlc.arg(updated_at)
WHERE cancellation_requested_at IS NULL
  AND id = sqlc.arg(id)
  AND review_required
  AND status = sqlc.arg(expected_status)
  AND preparation_failure_count = sqlc.arg(expected_failure_count)
  AND preparation_run_id IS NOT DISTINCT FROM sqlc.narg(expected_preparation_run_id)::uuid
  AND next_preparation_attempt_at IS NOT DISTINCT FROM sqlc.narg(expected_next_preparation_attempt_at)::timestamptz
RETURNING preparation_failure_count, status;

-- name: LinkPromotionPreparationRun :execrows
UPDATE promotions
SET preparation_run_id = sqlc.arg(preparation_run_id),
    preparation_failure_count = 0,
    next_preparation_attempt_at = NULL,
    message = NULL,
    updated_at = sqlc.arg(created_at)
WHERE cancellation_requested_at IS NULL
  AND id = sqlc.arg(id)
  AND review_required
  AND status = 'preparing'
  AND preparation_repository_id = sqlc.arg(repository_id)
  AND preparation_catalog_revision_id = sqlc.arg(catalog_revision_id)
  AND requested_by_principal_id = sqlc.arg(created_by_principal_id)
  AND requested_by_snapshot = sqlc.arg(created_by_snapshot)::jsonb
  AND preparation_run_id IS NULL
  AND (next_preparation_attempt_at IS NULL OR next_preparation_attempt_at <= sqlc.arg(created_at));

-- name: CompletePromotionPreparation :one
UPDATE promotions
SET status = 'pending',
    next_preparation_attempt_at = NULL,
    message = NULL,
    git_diff_artifact_id = sqlc.arg(git_diff_artifact_id),
    argo_diff_artifact_id = sqlc.arg(argo_diff_artifact_id),
    preparation_completed_at = sqlc.arg(preparation_completed_at),
    updated_at = sqlc.arg(updated_at)
WHERE cancellation_requested_at IS NULL
  AND id = sqlc.arg(id)
  AND review_required
  AND status = 'preparing'
  AND preparation_run_id = sqlc.arg(preparation_run_id)
RETURNING *;

-- name: FailPromotionPreparation :one
UPDATE promotions
SET status = 'error',
    next_preparation_attempt_at = NULL,
    message = sqlc.arg(message),
    preparation_completed_at = sqlc.arg(preparation_completed_at),
    updated_at = sqlc.arg(updated_at)
WHERE cancellation_requested_at IS NULL
  AND id = sqlc.arg(id)
  AND review_required
  AND status = 'preparing'
  AND preparation_run_id = sqlc.arg(preparation_run_id)
RETURNING *;

-- name: LockPendingPromotion :one
SELECT *
FROM promotions
WHERE cancellation_requested_at IS NULL
  AND id = sqlc.arg(id)
  AND status = 'pending'
FOR UPDATE;

-- name: UpdatePromotionDecisionState :one
UPDATE promotions
SET status = sqlc.arg(status),
    message = sqlc.narg(message),
    decided_at = sqlc.arg(decided_at),
    next_reconciliation_at = CASE
        WHEN sqlc.arg(status)::text = 'approved' AND kargo_outcome_phase IS NULL
        THEN sqlc.arg(decided_at)::timestamptz
        ELSE NULL
    END,
    updated_at = sqlc.arg(decided_at)::timestamptz
WHERE cancellation_requested_at IS NULL
  AND id = sqlc.arg(id)
  AND status = 'pending'
RETURNING *;

-- name: InsertPromotionDecision :one
INSERT INTO promotion_decisions (
    promotion_id,
    decision,
    comment,
    decided_by_principal_id,
    decided_by_snapshot,
    decided_at
) VALUES (
    sqlc.arg(promotion_id),
    sqlc.arg(decision),
    sqlc.narg(comment),
    sqlc.arg(decided_by_principal_id),
    sqlc.arg(decided_by_snapshot),
    sqlc.arg(decided_at)
)
RETURNING *;

-- name: GetPromotionDecision :one
SELECT *
FROM promotion_decisions
WHERE promotion_id = sqlc.arg(promotion_id);

-- name: ExpirePendingPromotions :many
UPDATE promotions
SET status = 'expired',
    message = 'The review window expired before a decision was recorded.',
    updated_at = sqlc.arg(expired_at)
WHERE cancellation_requested_at IS NULL
  AND status = 'pending'
  AND expires_at <= sqlc.arg(expired_at)
RETURNING *;

-- name: ExpirePendingPromotion :one
UPDATE promotions
SET status = 'expired',
    message = 'The review window expired before a decision was recorded.',
    updated_at = sqlc.arg(expired_at)
WHERE cancellation_requested_at IS NULL
  AND id = sqlc.arg(id)
  AND status = 'pending'
  AND expires_at <= sqlc.arg(expired_at)
RETURNING *;

-- name: RequestPromotionCancellation :one
UPDATE promotions
SET next_dispatch_at = NULL,
    next_preparation_attempt_at = NULL,
    next_reconciliation_at = NULL,
    cancellation_requested_at = sqlc.arg(requested_at),
    cancellation_requested_by_id = sqlc.arg(actor_id),
    cancellation_requested_by_snapshot = sqlc.arg(actor_snapshot),
    cancellation_confirmed_at = sqlc.narg(confirmed_at),
    next_cancel_attempt_at = sqlc.arg(requested_at),
    updated_at = GREATEST(updated_at, sqlc.arg(requested_at)::timestamptz)
WHERE id = sqlc.arg(id) AND cancellation_requested_at IS NULL
RETURNING *;

-- name: RetryBlockedPromotionCancellation :one
UPDATE promotions
SET cancellation_conflict = NULL,
    next_cancel_attempt_at = sqlc.arg(retry_at),
    updated_at = GREATEST(updated_at, sqlc.arg(retry_at)::timestamptz)
WHERE id = sqlc.arg(id) AND cancellation_conflict IS NOT NULL
RETURNING *;

-- name: ClaimPromotionCancellation :one
UPDATE promotions
SET next_cancel_attempt_at = sqlc.arg(next_attempt_at)
WHERE id = (
    SELECT p.id FROM promotions AS p
    WHERE p.stage_snapshot->>'cluster' = sqlc.arg(cluster_name)::text
      AND p.next_cancel_attempt_at <= sqlc.arg(due_at)
      AND p.cancellation_confirmed_at IS NULL
      AND p.kargo_outcome_phase IS NULL AND p.dispatch_failed_at IS NULL
    ORDER BY p.next_cancel_attempt_at, p.id
    FOR UPDATE SKIP LOCKED LIMIT 1
)
RETURNING *;
