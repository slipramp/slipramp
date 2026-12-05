-- +goose Up
WITH ordered_attempts AS (
    SELECT
        id,
        lag(outcome) OVER history AS previous_outcome,
        lag(commit_sha) OVER history AS previous_commit_sha,
        lag(diagnostic) OVER history AS previous_diagnostic
    FROM repository_refresh_attempts
    WINDOW history AS (PARTITION BY repository_id ORDER BY started_at, id)
)
DELETE FROM repository_refresh_attempts AS attempt
USING ordered_attempts AS ordered
WHERE attempt.id = ordered.id
  AND (attempt.outcome, attempt.commit_sha, attempt.diagnostic) IS NOT DISTINCT FROM (
      ordered.previous_outcome, ordered.previous_commit_sha, ordered.previous_diagnostic
  );

-- +goose Down
-- Deleted duplicates cannot be restored.
SELECT 1;
