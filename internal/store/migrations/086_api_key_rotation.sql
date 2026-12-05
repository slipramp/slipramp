-- +goose Up
ALTER TABLE api_keys
ADD COLUMN previous_token_digest bytea UNIQUE,
ADD COLUMN previous_token_valid_until timestamptz,
ADD CONSTRAINT api_keys_previous_token_valid CHECK (
    (previous_token_digest IS NULL AND previous_token_valid_until IS NULL)
    OR (
        previous_token_digest IS NOT NULL
        AND previous_token_valid_until IS NOT NULL
        AND octet_length(previous_token_digest) = 32
        AND previous_token_digest <> token_digest
        AND revoked_at IS NULL
    )
);

-- +goose Down
ALTER TABLE api_keys
DROP CONSTRAINT api_keys_previous_token_valid,
DROP COLUMN previous_token_valid_until,
DROP COLUMN previous_token_digest;
