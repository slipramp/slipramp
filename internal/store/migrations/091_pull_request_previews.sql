-- +goose Up
ALTER TABLE runs DROP CONSTRAINT runs_source_valid;
ALTER TABLE runs ADD CONSTRAINT runs_source_valid CHECK ((
    (
        source->>'type' IN ('manual', 'api', 'mcp')
        AND source = jsonb_build_object('type', source->>'type')
    )
    OR (
        source->>'type' = 'git'
        AND length(source->'git'->>'triggerName') > 0
        AND source->'git'->>'deliveryId' ~
            '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
        AND idempotency_key = source->'git'->>'deliveryId'
        AND source = jsonb_build_object(
            'type',
            'git',
            'git',
            jsonb_build_object(
                'triggerName',
                source->'git'->>'triggerName',
                'deliveryId',
                source->'git'->>'deliveryId'
            )
        )
    )
    OR (
        source->>'type' = 'schedule'
        AND length(source->'schedule'->>'triggerName') > 0
        AND source->'schedule'->>'scheduledAt' ~
            '^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:00Z$'
        AND idempotency_key ~ '^[0-9a-f]{64}$'
        AND source = jsonb_build_object(
            'type',
            'schedule',
            'schedule',
            jsonb_build_object(
                'triggerName',
                source->'schedule'->>'triggerName',
                'scheduledAt',
                source->'schedule'->>'scheduledAt'
            )
        )
    )
    OR (
        source->>'type' = 'promotion'
        AND source->'promotion'->>'promotionId' ~
            '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
        AND idempotency_key = source->'promotion'->>'promotionId'
        AND source = jsonb_build_object(
            'type',
            'promotion',
            'promotion',
            jsonb_build_object(
                'promotionId',
                source->'promotion'->>'promotionId'
            )
        )
    )
    OR (
        source->>'type' = 'pull-request'
        AND source->'pullRequest'->>'headSha' = commit_sha
        AND source->'pullRequest'->>'baseSha' ~ '^(?:[0-9a-f]{40}|[0-9a-f]{64})$'
        AND jsonb_typeof(source->'pullRequest'->'number') = 'number'
        AND source->'pullRequest'->>'number' ~ '^[1-9][0-9]*$'
        AND length(source->'pullRequest'->>'triggerName') > 0
        AND created_by_principal_id IS NULL
        AND idempotency_key = source->'pullRequest'->>'deliveryId'
    )
) IS TRUE);
CREATE TABLE pull_request_previews (
    repository_id uuid NOT NULL REFERENCES repositories(id),
    number integer NOT NULL CHECK (number > 0),
    full_name text NOT NULL,
    github_id bigint NOT NULL,
    base_sha text NOT NULL,
    head_sha text NOT NULL,
    catalog_revision_id uuid NOT NULL REFERENCES catalog_revisions(id),
    closed boolean NOT NULL,
    notice text NOT NULL,
    comment_id bigint NOT NULL DEFAULT 0,
    published_digest text NOT NULL DEFAULT '',
    announce boolean NOT NULL,
    published_final boolean NOT NULL DEFAULT false,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    failures integer NOT NULL DEFAULT 0,
    PRIMARY KEY(github_id, number),
    UNIQUE(repository_id, number)
);
CREATE TABLE pull_request_preview_actions (
    id uuid PRIMARY KEY,
    repository_id uuid NOT NULL,
    number integer NOT NULL,
    target_id uuid NOT NULL REFERENCES targets(id),
    target_name text NOT NULL,
    action_name text NOT NULL,
    trigger_name text NOT NULL,
    parameters jsonb NOT NULL,
    run_id uuid UNIQUE REFERENCES runs(id),
    failure_count integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    creation_failed boolean NOT NULL DEFAULT false,
    FOREIGN KEY(repository_id,number) REFERENCES pull_request_previews(repository_id,number) ON UPDATE CASCADE,
    UNIQUE(repository_id,number,target_id,action_name,trigger_name)
);

-- +goose Down
DROP TABLE pull_request_preview_actions;
DROP TABLE pull_request_previews;
ALTER TABLE runs DROP CONSTRAINT runs_source_valid;
ALTER TABLE runs ADD CONSTRAINT runs_source_valid CHECK ((
    (
        source->>'type' IN ('manual', 'api', 'mcp')
        AND source = jsonb_build_object('type', source->>'type')
    )
    OR (
        source->>'type' = 'git'
        AND length(source->'git'->>'triggerName') > 0
        AND source->'git'->>'deliveryId' ~
            '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
        AND idempotency_key = source->'git'->>'deliveryId'
        AND source = jsonb_build_object(
            'type',
            'git',
            'git',
            jsonb_build_object(
                'triggerName',
                source->'git'->>'triggerName',
                'deliveryId',
                source->'git'->>'deliveryId'
            )
        )
    )
    OR (
        source->>'type' = 'schedule'
        AND length(source->'schedule'->>'triggerName') > 0
        AND source->'schedule'->>'scheduledAt' ~
            '^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:00Z$'
        AND idempotency_key ~ '^[0-9a-f]{64}$'
        AND source = jsonb_build_object(
            'type',
            'schedule',
            'schedule',
            jsonb_build_object(
                'triggerName',
                source->'schedule'->>'triggerName',
                'scheduledAt',
                source->'schedule'->>'scheduledAt'
            )
        )
    )
    OR (
        source->>'type' = 'promotion'
        AND source->'promotion'->>'promotionId' ~
            '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
        AND idempotency_key = source->'promotion'->>'promotionId'
        AND source = jsonb_build_object(
            'type',
            'promotion',
            'promotion',
            jsonb_build_object(
                'promotionId',
                source->'promotion'->>'promotionId'
            )
        )
    )
) IS TRUE);
