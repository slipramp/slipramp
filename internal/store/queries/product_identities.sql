-- name: CreatePrincipal :one
INSERT INTO principals (
    id,
    kind,
    display_name,
    role,
    created_at,
    updated_at
) VALUES (
    sqlc.arg(id),
    sqlc.arg(kind),
    sqlc.arg(display_name),
    sqlc.arg(role),
    sqlc.arg(created_at),
    sqlc.arg(updated_at)
)
RETURNING *;

-- name: GetPrincipal :one
SELECT *
FROM principals
WHERE id = sqlc.arg(id);

-- name: ListPrincipals :many
SELECT *
FROM principals
ORDER BY display_name, id;

-- name: UpdatePrincipalDisabled :one
UPDATE principals
SET disabled_at = CASE
        WHEN sqlc.arg(disabled)::boolean THEN COALESCE(disabled_at, sqlc.arg(changed_at))
        ELSE NULL
    END,
    updated_at = CASE
        WHEN (sqlc.arg(disabled)::boolean AND disabled_at IS NULL)
          OR (NOT sqlc.arg(disabled)::boolean AND disabled_at IS NOT NULL)
        THEN GREATEST(updated_at, sqlc.arg(changed_at))
        ELSE updated_at
    END
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: CreateOIDCIdentity :one
INSERT INTO oidc_identities (
    id,
    principal_id,
    issuer,
    subject,
    email,
    preferred_username,
    display_name,
    last_authenticated_at,
    created_at,
    updated_at
) VALUES (
    sqlc.arg(id),
    sqlc.arg(principal_id),
    sqlc.arg(issuer),
    sqlc.arg(subject),
    sqlc.narg(email),
    sqlc.narg(preferred_username),
    sqlc.narg(display_name),
    sqlc.arg(last_authenticated_at),
    sqlc.arg(created_at),
    sqlc.arg(updated_at)
)
RETURNING *;

-- name: GetOIDCIdentity :one
SELECT *
FROM oidc_identities
WHERE issuer = sqlc.arg(issuer)
  AND subject = sqlc.arg(subject);

-- name: UpdateOIDCPrincipal :one
UPDATE principals
SET display_name = sqlc.arg(display_name),
    role = sqlc.arg(role),
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: UpdateOIDCIdentity :one
UPDATE oidc_identities
SET email = sqlc.narg(email),
    preferred_username = sqlc.narg(preferred_username),
    display_name = sqlc.narg(display_name),
    last_authenticated_at = sqlc.arg(last_authenticated_at),
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: CreateAPIKey :one
INSERT INTO api_keys (
    id,
    principal_id,
    created_by_principal_id,
    name,
    token_prefix,
    token_digest,
    scopes,
    created_at,
    expires_at
) VALUES (
    sqlc.arg(id),
    sqlc.arg(principal_id),
    sqlc.arg(created_by_principal_id),
    sqlc.arg(name),
    sqlc.arg(token_prefix),
    sqlc.arg(token_digest),
    sqlc.arg(scopes),
    sqlc.arg(created_at),
    sqlc.narg(expires_at)
)
RETURNING *;

-- name: GetAPIKey :one
SELECT *
FROM api_keys
WHERE id = sqlc.arg(id);

-- name: ListAPIKeysByPrincipal :many
SELECT *
FROM api_keys
WHERE principal_id = sqlc.arg(principal_id)
  AND (sqlc.arg(include_revoked)::boolean OR revoked_at IS NULL)
ORDER BY created_at DESC, id DESC;

-- name: UpdateAPIKeyScopes :one
UPDATE api_keys
SET scopes = sqlc.arg(scopes)
WHERE id = sqlc.arg(id)
  AND revoked_at IS NULL
  AND (expires_at IS NULL OR expires_at > sqlc.arg(as_of))
RETURNING *;

-- name: AuthenticateAPIKey :one
UPDATE api_keys AS key
SET last_used_at = CASE
    WHEN key.token_digest = sqlc.arg(token_digest)::bytea
        THEN GREATEST(key.last_used_at, key.created_at, sqlc.arg(as_of)::timestamptz)
    ELSE key.last_used_at
END,
previous_token_last_used_at = CASE
    WHEN key.previous_token_digest = sqlc.arg(token_digest)::bytea
        THEN GREATEST(key.previous_token_last_used_at, key.created_at, sqlc.arg(as_of)::timestamptz)
    ELSE key.previous_token_last_used_at
END
FROM principals AS principal
WHERE key.principal_id = principal.id
  AND principal.disabled_at IS NULL
  AND key.revoked_at IS NULL
  AND (
      (key.token_digest = sqlc.arg(token_digest) AND (key.expires_at IS NULL OR key.expires_at > sqlc.arg(as_of)))
      OR (key.previous_token_digest = sqlc.arg(token_digest) AND key.previous_token_valid_until > sqlc.arg(as_of))
  )
RETURNING sqlc.embed(key), sqlc.embed(principal);

-- name: RotateAPIKey :one
UPDATE api_keys
SET token_prefix = sqlc.arg(token_prefix),
    token_digest = sqlc.arg(token_digest),
    expires_at = COALESCE(sqlc.narg(expires_at)::timestamptz, expires_at),
    last_used_at = NULL,
    previous_token_digest = CASE
        WHEN sqlc.narg(previous_token_valid_until)::timestamptz IS NOT NULL
            AND (expires_at IS NULL OR expires_at > sqlc.arg(as_of)::timestamptz)
            THEN token_digest
    END,
    previous_token_prefix = CASE
        WHEN sqlc.narg(previous_token_valid_until)::timestamptz IS NOT NULL
            AND (expires_at IS NULL OR expires_at > sqlc.arg(as_of)::timestamptz)
            THEN token_prefix
    END,
    previous_token_last_used_at = CASE
        WHEN sqlc.narg(previous_token_valid_until)::timestamptz IS NOT NULL
            AND (expires_at IS NULL OR expires_at > sqlc.arg(as_of)::timestamptz)
            THEN last_used_at
    END,
    previous_token_valid_until = CASE
        WHEN sqlc.narg(previous_token_valid_until)::timestamptz IS NOT NULL
            AND (expires_at IS NULL OR expires_at > sqlc.arg(as_of)::timestamptz)
            THEN LEAST(sqlc.narg(previous_token_valid_until)::timestamptz, expires_at, sqlc.narg(expires_at)::timestamptz)
    END
WHERE id = sqlc.arg(id)
  AND revoked_at IS NULL
  AND token_prefix = sqlc.arg(expected_token_prefix)::text
  AND (sqlc.narg(previous_token_valid_until)::timestamptz IS NULL OR previous_token_valid_until IS NULL
      OR previous_token_valid_until <= sqlc.arg(as_of)::timestamptz)
RETURNING *;

-- name: RetirePreviousAPIKeyToken :execrows
UPDATE api_keys
SET previous_token_digest = NULL,
    previous_token_prefix = NULL,
    previous_token_last_used_at = NULL,
    previous_token_valid_until = NULL
WHERE id = sqlc.arg(id)
  AND revoked_at IS NULL
  AND token_prefix = sqlc.arg(expected_token_prefix)::text;

-- name: RevokeAPIKey :execrows
UPDATE api_keys
SET revoked_at = COALESCE(revoked_at, sqlc.arg(revoked_at)),
    previous_token_digest = NULL,
    previous_token_prefix = NULL,
    previous_token_last_used_at = NULL,
    previous_token_valid_until = NULL
WHERE id = sqlc.arg(id);

-- name: RevokeAPIKeysByPrincipal :execrows
UPDATE api_keys
SET revoked_at = sqlc.arg(revoked_at),
    previous_token_digest = NULL,
    previous_token_prefix = NULL,
    previous_token_last_used_at = NULL,
    previous_token_valid_until = NULL
WHERE principal_id = sqlc.arg(principal_id)
  AND revoked_at IS NULL;

-- name: CreateWebSession :one
INSERT INTO web_sessions (
    id,
    principal_id,
    token_digest,
    created_at,
    expires_at,
    last_seen_at
) VALUES (
    sqlc.arg(id),
    sqlc.arg(principal_id),
    sqlc.arg(token_digest),
    sqlc.arg(created_at),
    sqlc.arg(expires_at),
    sqlc.arg(last_seen_at)
)
RETURNING *;

-- name: GetWebSessionByDigest :one
SELECT *
FROM web_sessions
WHERE token_digest = sqlc.arg(token_digest);

-- name: TouchWebSession :execrows
UPDATE web_sessions
SET last_seen_at = GREATEST(last_seen_at, sqlc.arg(last_seen_at))
WHERE id = sqlc.arg(id)
  AND expires_at > sqlc.arg(last_seen_at);

-- name: DeleteWebSession :execrows
DELETE FROM web_sessions
WHERE id = sqlc.arg(id);

-- name: DeleteWebSessionsByPrincipal :execrows
DELETE FROM web_sessions
WHERE principal_id = sqlc.arg(principal_id);
