-- +goose Up
ALTER TABLE run_executions ADD COLUMN preparation_diagnostic jsonb
    CHECK (preparation_diagnostic IS NULL OR (
        jsonb_typeof(preparation_diagnostic) = 'object' AND started_at IS NULL AND
        (phase = 'preparing' OR (phase = 'finished' AND outcome IN ('failed', 'timed-out') AND exit_code IS NULL))
    ));

-- Preserve the Run projection from 089. runs.* now includes scheduling columns.
CREATE OR REPLACE VIEW run_details AS
SELECT r.id, r.phase, r.outcome, r.repository_id, r.catalog_revision_id, r.commit_sha,
       r.target_name, r.action_name, r.parameters, r.placement_name, r.cluster_name, r.source,
       r.idempotency_key, r.request_digest, r.snapshot, r.created_at, r.assigned_at, r.finished_at,
       r.cancellation_requested_at, r.outcome_reason, r.created_by_principal_id, r.created_by_snapshot,
       r.canceled_by_principal_id, r.canceled_by_snapshot, r.rerun_of_run_id, r.rerun_mode, r.target_id,
       r.target_relevance_commit_sha, r.review_state, r.review_decided_by_principal_id, r.review_decided_by_snapshot,
       r.review_decided_at, r.review_comment, r.server_gate_release_evidence, r.current_execution_kind,
       e.preparing_at, e.started_at, e.last_observed_at, e.job_uid, e.action_image_id, e.checkout_image_id,
       e.harness_image_id, e.outcome_message, e.exit_code, e.id AS execution_id, e.preparation_diagnostic
FROM runs r
JOIN run_executions e ON e.run_id = r.id AND e.kind = r.current_execution_kind;

-- +goose Down
DROP VIEW run_details;
ALTER TABLE run_executions DROP COLUMN preparation_diagnostic;
CREATE VIEW run_details AS
SELECT r.id, r.phase, r.outcome, r.repository_id, r.catalog_revision_id, r.commit_sha,
       r.target_name, r.action_name, r.parameters, r.placement_name, r.cluster_name, r.source,
       r.idempotency_key, r.request_digest, r.snapshot, r.created_at, r.assigned_at, r.finished_at,
       r.cancellation_requested_at, r.outcome_reason, r.created_by_principal_id, r.created_by_snapshot,
       r.canceled_by_principal_id, r.canceled_by_snapshot, r.rerun_of_run_id, r.rerun_mode, r.target_id,
       r.target_relevance_commit_sha, r.review_state, r.review_decided_by_principal_id, r.review_decided_by_snapshot,
       r.review_decided_at, r.review_comment, r.server_gate_release_evidence, r.current_execution_kind,
       e.preparing_at, e.started_at, e.last_observed_at, e.job_uid, e.action_image_id, e.checkout_image_id,
       e.harness_image_id, e.outcome_message, e.exit_code, e.id AS execution_id
FROM runs r
JOIN run_executions e ON e.run_id = r.id AND e.kind = r.current_execution_kind;
