-- +goose Up
ALTER TABLE api_keys
ADD COLUMN previous_token_prefix text,
ADD COLUMN previous_token_last_used_at timestamptz,
ADD CONSTRAINT api_keys_previous_token_metadata_valid CHECK (
    (previous_token_digest IS NOT NULL OR (previous_token_prefix IS NULL AND previous_token_last_used_at IS NULL))
    AND (previous_token_prefix IS NULL OR length(previous_token_prefix) BETWEEN 1 AND 64)
);

-- +goose Down
ALTER TABLE api_keys
DROP CONSTRAINT api_keys_previous_token_metadata_valid,
DROP COLUMN previous_token_last_used_at,
DROP COLUMN previous_token_prefix;
