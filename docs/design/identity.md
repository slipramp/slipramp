# Identity and authorization

This document defines product Principals, authentication boundaries, sessions,
API keys, roles, scopes, and HTTP protections.

## Authentication boundaries

The Slipramp Server owns product authentication and authorization.

- `/api/v1` accepts product sessions or Slipramp API keys, except for public OIDC
  handoff and non-sensitive client compatibility.
- `/mcp` accepts scoped Slipramp API keys or OAuth access tokens from one
  configured external authorization server.
- `/controller/v1` and `/execution/v1` use independent Cluster and execution-scoped
  credentials that never become product Principals.
- Health, readiness, and client compatibility expose only non-sensitive public
  information.

Domain services consume one authenticated authorization result. They do not
parse cookies or token claims independently, and clients never become the
authorization authority by hiding UI.

## Principals

A Principal is a user or service account with a stable UUID, display name,
global role, and disabled state. OIDC identities use `(issuer, subject)`; email
and profile names never link identities. Credentials authenticate a Principal
and may narrow its permissions, but they do not own grants.

Disabling a Principal preserves its record and immediately prevents all of its
sessions and API keys from authenticating. Enabling it restores credentials
that remain unexpired and unrevoked. Separate operations permanently revoke all
API keys or remove all local sessions. Revoked keys retain their metadata and
can be included explicitly in key lists.

## OIDC and sessions

One configured OIDC provider is required. Browser login uses authorization code
flow with PKCE, state, nonce, issuer, signature, audience, and time validation.
Explicit `(issuer, subject)` configuration enrolls users and assigns roles;
unknown subjects are rejected. Provider access and refresh tokens are not
retained.

The Server issues opaque local sessions and stores only their SHA-256 digests.
Sessions have a fixed absolute lifetime without idle extension. Browser sessions
use an HTTP-only cookie. Native login uses the same provider flow plus an
app-generated PKCE challenge and short-lived one-time exchange code before the
same opaque session is stored in Keychain.

Login transactions are bounded and in memory; an interrupted login restarts
after Server restart. Anonymous starts are rate-limited by resolved client and
installation-wide capacity. Client IP resolution trusts forwarded addresses
only when an exact proxy-hop configuration is enabled.

The Web coordinates remembered automatic sign-in across tabs. One tab begins
the OIDC transaction while the others wait and revalidate after the shared
browser session is restored. A user may explicitly move sign-in to the current
tab.

Unsafe cookie-authenticated product requests require CSRF proof. The Web accepts
unsafe browser requests only from the same host before forwarding that proof.
Bearer requests do not use the browser CSRF header.

## API keys and permissions

An API key is a named record with a stable ID, owner, and scopes. Each token
contains 32 random bytes and is displayed once. PostgreSQL stores its SHA-256
digest and the current token's display prefix, expiry, and last use. Users
create their own keys through a local session. Administrators create service
accounts and their keys through authenticated product operations. There is no
bootstrap API key or anonymous product bypass.

Users can replace the scopes on their own active keys through a local session.
Administrators can also edit active service-account keys through a local
session. An active key is unexpired and unrevoked. Scope changes apply to
subsequent requests using either valid token for that key.

The same local sessions can rotate tokens and retire previous tokens. Planned
rotation issues a replacement and allows the previous token to authenticate for
up to 24 hours, capped by both token expiries. Users can retire the previous
token as soon as clients have switched. A second planned rotation requires the
previous token to have expired or been retired. Immediate rotation invalidates
every existing token for that key while issuing the replacement. Rotation keeps
the existing expiry unless the caller specifies a new one. Expired keys require
a future expiry, and revoked keys cannot be rotated. Rotation and retirement
require the observed current token prefix to reject stale requests. Each token
has its own last-use timestamp. The API key detail page shows the current
token and any retiring token, with their prefixes, expiry or retirement
deadlines, and last use. Revoking a key invalidates all its tokens and
preserves the key's metadata.

| Operation | Minimum role | API-key scope |
| --- | --- | --- |
| Read product state, history, logs, and non-sensitive Artifact contents | viewer | `slipramp:read` |
| Create, rerun, or cancel Runs | operator | `slipramp:runs:write` |
| Decide Run reviews | operator | `slipramp:runs:review` |
| Manage a Target or Stage Gate lock or window | operator | `slipramp:gates:manage` |
| Manage the global Gate lock or window | admin | `slipramp:gates:manage` |
| Override one Run Gate | operator | `slipramp:runs:override-gates` |
| Override one Promotion Gate | operator | `slipramp:promotions:override-gates` |
| Acknowledge Inbox problems | operator | `slipramp:inbox:write` |
| Submit or poll Kargo Promotions | operator service account | `slipramp:promotions:submit` |
| Create, decide, or cancel Promotions and change Stage policy | operator | `slipramp:promotions:write` |
| Administer Repositories, Principals, credentials, and sessions | admin | `slipramp:admin` |

Scopes intersect with the Principal's role and do not imply one another.
`slipramp:admin` grants all scopes only when the Principal role also authorizes
the operation. Sensitive Artifact contents require operator or administrator
role in addition to read scope.

The Run and Promotion override permissions cover an applicable global or local
lock or window on that one subject. Changing the policy for everyone requires
the scope's Gate-management permission.

## MCP OAuth

Slipramp is an OAuth resource server, not an authorization server. When MCP
OAuth is enabled, the Server publishes protected-resource metadata, discovers
the same issuer used for browser OIDC login, validates signature, issuer, exact
resource audience, time, subject, and scopes, and maps the subject through the
existing OIDC enrollment map. Configuration and domain authentication reject a
different issuer so both login methods share one Principal and disabled state.

MCP tools invoke the same domain services and role checks as product requests.
Promotion decisions use `slipramp:promotions:write` and require Operator or
higher. Gate management and overrides retain their separate product scopes and
role requirements. See [MCP.md](../MCP.md) for client setup and tool contracts.

## HTTP protections

Product, MCP, Controller, and execution responses are `private, no-store`.
Authentication happens before protected request bodies are decoded. Public and
authenticated JSON bodies have bounded sizes and read windows. Artifact uploads
require a declared content length and valid Run credential before the stream is
admitted.

Structured request logs omit query strings, credentials, parameter values, and
Artifact contents. OIDC callback codes and state therefore never enter access
logs. Secret values and secret file paths are excluded from product responses.
