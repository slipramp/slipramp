-- +goose Up
ALTER TABLE promotions ADD COLUMN cancellation_conflict text
    CONSTRAINT promotions_cancellation_conflict_check CHECK (cancellation_conflict IS NULL OR (
        length(btrim(cancellation_conflict)) > 0 AND length(cancellation_conflict) <= 4096
        AND cancellation_requested_at IS NOT NULL AND cancellation_confirmed_at IS NULL
        AND next_cancel_attempt_at IS NULL AND kargo_outcome_phase IS NULL AND dispatch_failed_at IS NULL
    ));

-- +goose Down
ALTER TABLE promotions DROP CONSTRAINT promotions_cancellation_conflict_check;
UPDATE promotions SET next_cancel_attempt_at = now() WHERE cancellation_conflict IS NOT NULL;
ALTER TABLE promotions DROP COLUMN cancellation_conflict;
