-- +goose Up
CREATE INDEX runs_target_finished ON runs (target_id, finished_at DESC, id DESC)
    WHERE outcome IS NOT NULL;
CREATE INDEX promotions_stage_outcome_observed ON promotions (stage_id, kargo_outcome_observed_at DESC, id DESC)
    WHERE kargo_outcome_phase IS NOT NULL;

-- +goose Down
DROP INDEX promotions_stage_outcome_observed;
DROP INDEX runs_target_finished;
