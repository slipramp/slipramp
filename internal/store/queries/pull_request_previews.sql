-- name: OpenPreviews :many
SELECT * FROM pull_request_previews
WHERE repository_id = $1 AND NOT closed
ORDER BY number;

-- name: PendingPreviews :many
SELECT p.* FROM pull_request_previews p
JOIN repositories r ON r.id = p.repository_id
WHERE p.announce AND NOT p.published_final AND p.next_attempt_at <= now() AND r.removed_at IS NULL
ORDER BY p.next_attempt_at, p.repository_id, p.number LIMIT 100;

-- name: ReplacePreview :execrows
INSERT INTO pull_request_previews (
    repository_id, number, full_name, github_id, base_sha, head_sha, catalog_revision_id, closed, notice, announce
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT (github_id, number) DO UPDATE SET
    full_name = excluded.full_name,
    repository_id = excluded.repository_id,
    announce = pull_request_previews.announce OR excluded.announce,
    base_sha = excluded.base_sha,
    head_sha = excluded.head_sha,
    catalog_revision_id = excluded.catalog_revision_id,
    closed = excluded.closed,
    notice = excluded.notice,
    published_final = false, next_attempt_at = now(), failures = 0
WHERE (pull_request_previews.repository_id, pull_request_previews.base_sha, pull_request_previews.head_sha,
       pull_request_previews.closed, pull_request_previews.notice)
    IS DISTINCT FROM (excluded.repository_id, excluded.base_sha, excluded.head_sha, excluded.closed, excluded.notice);

-- name: CancelQueuedPreviews :exec
WITH canceled AS (
    UPDATE runs r SET phase='finished', outcome='canceled', outcome_reason='SupersededByPullRequest', finished_at=now()
    FROM pull_request_preview_actions a WHERE r.id=a.run_id AND a.repository_id=$1 AND a.number=$2 AND r.phase='queued'
    RETURNING r.id,r.finished_at
)
UPDATE run_executions e SET phase='finished', outcome='canceled', outcome_reason='SupersededByPullRequest',
    finished_at=c.finished_at FROM canceled c WHERE e.run_id=c.id AND e.kind='command';

-- name: ClearPreviewActions :exec
DELETE FROM pull_request_preview_actions WHERE repository_id=$1 AND number=$2;

-- name: AddPreviewAction :exec
INSERT INTO pull_request_preview_actions(id,repository_id,number,target_id,target_name,action_name,trigger_name,parameters)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8);

-- name: LinkPreviewRun :execrows
UPDATE pull_request_preview_actions a SET run_id=sqlc.arg(run_id)
FROM pull_request_previews p WHERE a.repository_id=p.repository_id AND a.number=p.number
AND a.id=sqlc.arg(id) AND a.repository_id=sqlc.arg(repository_id) AND a.number=sqlc.arg(number)
AND a.target_id=sqlc.arg(target_id) AND a.action_name=sqlc.arg(action_name) AND a.trigger_name=sqlc.arg(trigger_name)
AND p.catalog_revision_id=sqlc.arg(catalog_revision_id) AND p.head_sha=sqlc.arg(head_sha)
AND NOT p.closed AND a.run_id IS NULL AND NOT a.creation_failed;

-- name: PreviewResults :many
SELECT a.*, (a.next_attempt_at <= now())::boolean AS eligible,
    coalesce(r.outcome, r.phase, CASE WHEN a.creation_failed THEN 'creation failed' ELSE 'queued' END)::text AS status,
    (SELECT jsonb_agg(ar.summary->'resourceChanges') FROM artifact_reports ar
     JOIN artifacts f ON f.id = ar.artifact_id
     WHERE f.run_id = r.id AND ar.kind IN ('terraform-plan', 'opentofu-plan'))::jsonb AS summary
FROM pull_request_preview_actions a LEFT JOIN runs r ON r.id=a.run_id
WHERE a.repository_id=$1 AND a.number=$2 ORDER BY a.target_name,a.action_name,a.trigger_name;

-- name: FailPreviewAction :one
UPDATE pull_request_preview_actions SET creation_failed=(sqlc.arg(permanent)::boolean OR failure_count >= 4),
    failure_count=failure_count+1,next_attempt_at=now()+make_interval(secs => 3 * (1 << failure_count))
WHERE id=sqlc.arg(id) AND run_id IS NULL AND NOT creation_failed RETURNING creation_failed;

-- name: RecordPreviewComment :exec
UPDATE pull_request_previews SET comment_id=$3,published_digest=$4,published_final=$5,
    failures=0,next_attempt_at=now()+interval '3 seconds' WHERE repository_id=$1 AND number=$2;

-- name: DelayPreview :exec
UPDATE pull_request_previews SET failures=least(failures+1,8),
    next_attempt_at=now()+ make_interval(secs => least(300, 3 * (1 << failures)))
WHERE repository_id=$1 AND number=$2;
