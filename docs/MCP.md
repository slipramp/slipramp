# Model Context Protocol

Slipramp exposes a remote Model Context Protocol endpoint at `/mcp`. It uses
stateless Streamable HTTP and accepts either a scoped Slipramp API key or a JWT
OAuth access token as a Bearer credential. The adapter shares Principals and
authorization rules with the product API and calls the same catalog, Run,
Artifact, Promotion, and Gate services.

OAuth is optional. When configured, the Server publishes RFC 9728 metadata at
`/.well-known/oauth-protected-resource/mcp`, advertises the credential scopes described below, and directs clients to the configured external
authorization server. It validates the token signature, issuer, exact `/mcp`
resource audience, lifetime, subject, and scopes. The authorization-server
issuer must exactly match `SLIPRAMP_OIDC_ISSUER`, and the subject must be enrolled
in `SLIPRAMP_OIDC_SUBJECT_ROLES`; it resolves to the same product Principal as
browser OIDC login.

## Tools and permissions

| Tool                    | Behavior                                       | Required permission |
| ----------------------- | ---------------------------------------------- | ------------------- |
| `list_targets`          | List active Targets and available Actions      | Read                |
| `explain_target_action` | Resolve an Action without executing it         | Read                |
| `create_run`            | Create an immutable Run with source `mcp`      | Run write           |
| `list_runs`             | List and filter recent Runs                    | Read                |
| `get_run`               | Read the persisted state and outcome of a Run  | Read                |
| `read_run_log`          | Read a bounded live or retained log page        | Read                |
| `list_run_artifacts`    | List Artifact metadata and report summaries     | Read                |
| `read_artifact`         | Read a bounded retained Artifact content page   | Read                |
| `cancel_run`            | Request cancellation of a queued or active Run | Run write           |
| `list_promotion_stages` | Find Stage IDs by integration, Cluster, and Project | Read |
| `list_promotions` | Find Promotions by Stage, review status, and cancellation state | Read |
| `get_promotion` | Inspect the destination Stage, Git revisions, diff Artifact IDs, and decision | Read |
| `decide_promotion` | Approve or reject one pending Promotion with an optional comment | Promotion write |
| `get_gate_scope` | Inspect one scope’s current policies, versions, and history | Read |
| `lock_gate_scope` | Place a hold with an optional reason and expiry | Manage Gates |
| `unlock_gate_scope` | Release the observed lock | Manage Gates |
| `set_gate_window` | Create or replace a weekly window | Manage Gates |
| `remove_gate_window` | Clear a weekly window | Manage Gates |
| `list_gate_overrides` | Read eligible Gates, exact versions, evidence, and decision history for one Run or Promotion | Read |
| `override_gate` | Waive one exact Gate version on one waiting Run or Promotion | Override Gates for that subject |

A Principal's role and credential scopes both apply. Read tools require
`slipramp:read` and Viewer or higher. Run writes require
`slipramp:runs:write` and Operator or higher. Promotion decisions require
`slipramp:promotions:write` and Operator or higher. Locks and windows require
`slipramp:gates:manage` with Administrator for global policy and Operator or
higher for Target and Stage policy. Overrides require Operator or higher and
`slipramp:runs:override-gates` or `slipramp:promotions:override-gates`,
according to the subject.

## Runs and Artifacts

`create_run` requires an `idempotencyKey` of at most 128 characters. Generate a
new key for each logical Run and reuse it only when retrying the identical
request. For explicitly selected Artifact inputs, pass `inputs` as an object mapping
each explicit input name to a retained Artifact UUID. Omit published Target
output bindings. The Server resolves them during creation. Use
`list_run_artifacts` on a producing Run to resolve those UUIDs. The ordinary Run
service verifies that each Artifact is sealed, retained, from the same Target,
produced by the declared Action, and compatible with the exact catalog
revision. The resulting Run is pinned to that producing revision and commit.

`create_run` and `get_run` return the frozen input metadata and provenance under
`inputs`; they never return Artifact contents there. Use `read_artifact` when
the contents are needed and permitted.

`list_runs` returns Runs in descending creation order. It supports the same
repository, commit, consumed Artifact, Target, cluster, phase, and review-state
filters as the product API, with `limit` and `offset` pagination. A commit
filter requires `repositoryId` so identical Git object IDs from different
Repositories never merge their histories.

`read_run_log` and `read_artifact` return at most 64 KiB of source bytes per
call. Their `nextOffsetBytes` values can be supplied as the next call's
`offsetBytes` until `hasMore` is false. Text, JSON, and XML use `utf-8` output;
other content uses `base64`. Reading an open log at its current durable end
returns an empty page so clients can poll without holding a streaming MCP call.
If a finished Run never produced a log, such as one canceled before assignment,
`read_run_log` returns `available: false` with an empty completed page and omits
the Artifact-specific fields.

Artifact metadata and non-sensitive contents require ordinary read permission.
Sensitive contents additionally require an `operator` or `admin` Principal;
the credential still uses the ordinary `slipramp:read` scope, matching the
product API authorization contract. Expired or deleted contents remain visible
as metadata but cannot be read.

## Reviewing Promotions

Use `list_promotions` with `{"status":"pending","cancellationState":"not-requested"}`
to find open reviews. Optionally narrow the search with a `stageId` from
`list_promotion_stages`. Pass the Slipramp `id` as `promotionId` to
`get_promotion`. Check the destination Stage, target branch, base and
candidate revisions, and expiry. To inspect the sensitive diffs, pass
`gitDiffArtifactId` and `argoDiffArtifactId` separately as `artifactId` to
`read_artifact`. Reading these diffs requires `slipramp:read` and Operator
or higher.

To find blocked cancellations, pass `{"cancellationState":"blocked"}` to
`list_promotions`. The `get_promotion` result includes
`cancellationBlockedReason` while an identity conflict prevents cancellation.

Call `decide_promotion` only when the user requests a decision for that
Promotion. For example, to reject a candidate, send the following arguments.

```json
{
  "promotionId": "018f90ff-9fd8-7b5f-b7e1-f32ff54c1201",
  "decision": "rejected",
  "comment": "The candidate removes the production ingress."
}
```

Use `"decision":"approved"` to approve. Omit `comment` or supply a single
line of 1 to 4096 characters without surrounding whitespace. The result
includes the recorded decision, reviewer, and time. A decision is immutable.
After an uncertain response, inspect `get_promotion` or retry with the same
Principal, decision, and comment. Only pending, unexpired Promotions without
a cancellation request accept new decisions.

Approval permits Kargo to proceed once release Gates allow it. The separate
`kargoOutcome` field appears when Slipramp observes a terminal Kargo outcome.

## Working with Gates

For global policy, pass `{"scope":"global"}`. For Target or Stage policy, pass
`scope` as `target` or `stage` and the Target or Stage UUID as `ownerId`.
Resolve Target and Run IDs with `list_targets` and `list_runs`. Use `list_promotion_stages` to find a Stage by integration, Cluster,
and Project, then pass its ID as `stageId` to `list_promotions` to find
Promotions for that Stage.

To start a maintenance hold, call `lock_gate_scope` with the scope. You can
include a `reason` and an RFC 3339 `expiresAt`. To release it, pass the
same scope and the string `lockVersion` returned by that call or by
`get_gate_scope`. A newer active lock returns a conflict. An already inactive
lock succeeds without another audit event.

For example, these `set_gate_window` arguments open the global window on
Saturdays from 09:00 to 12:00 Denver time.

```json
{
  "scope": "global",
  "window": {
    "timeZone": "America/Denver",
    "weekly": [{ "days": ["saturday"], "start": "09:00", "end": "12:00" }]
  }
}
```

Each accepted set advances the window version and invalidates earlier waivers,
including when the hours match. After an uncertain response, inspect the
scope before repeating a set. To clear the schedule, call `remove_gate_window`
with the same scope.

For an exception, call `list_gate_overrides` with `subject` set to `run` or
`promotion` and its UUID in `subjectId`. Inspect the eligible Gate and its
evidence. Call `override_gate` with the same subject fields, its exact `key`
and `version`, and an optional `reason`. A conflict means eligibility or policy may have
changed. Read the collection again before making another decision. The waiver
applies to that subject and version. The Server records the authenticated
Principal, evidence, and any supplied reason in the history visible in the web app.
[Release Gates](./GATES.md)

## Operational telemetry

Every decoded tool invocation emits one structured `MCP tool call` log after
completion. The event records the fixed tool name, `succeeded`, `rejected`, or
`failed` result, duration, Principal and credential identifiers, authentication
method, MCP client name and version, protocol version, and applicable Target,
Run, Action, Artifact, Stage, or Promotion identifiers. Scope policy tools also
record the scope kind. A rejected result is a caller-visible
authorization, validation, conflict, or not-found outcome; a failed result is
an internal service failure.

Tool arguments, parameter values, idempotency keys, Bearer credentials, log
contents, and Artifact contents are never included. The underlying SDK's
stateless session lifecycle messages are suppressed below warning level because
each HTTP exchange intentionally creates a short-lived session without a
session ID.

The Server also exports `slipramp_mcp_tool_calls_total` and
`slipramp_mcp_tool_duration_seconds` with only fixed `tool` and `result` labels.
See [METRICS.md](./METRICS.md) for the complete metric contract.

## Connect Codex with OAuth

Add the remote server without a fixed Bearer token:

```toml
[mcp_servers.slipramp]
url = "https://slipramp.example.com/mcp"
auth = "oauth"
scopes = ["slipramp:read", "slipramp:runs:write"]
```

For Promotion reviews, request `slipramp:read` and `slipramp:promotions:write`.
For Gate operations, add the corresponding Gate scopes from the permissions
section. Enable the requested scopes at your authorization server and sign in
again after changing them.

Start the authorization-code flow with the following command.

```console
codex mcp login slipramp
```

Codex follows the protected-resource metadata, uses dynamic client registration
when the authorization server advertises it, and performs authorization code
with S256 PKCE. The CLI and IDE extension share the MCP configuration; the IDE
also presents an **Authenticate** action. See the
[official Codex MCP configuration](https://learn.chatgpt.com/docs/extend/mcp).
Use HTTPS unless the connection already travels over a trusted encrypted network
such as a tailnet.

## Connect Codex with an API key

Create a user or service-account API key with the required scopes, keep its
one-time plaintext value outside the repository, and expose it to the local
Codex process:

```console
export SLIPRAMP_MCP_API_KEY='slipramp_key_...'
```

Add the server to `~/.codex/config.toml`, or to `.codex/config.toml` in a trusted
project:

```toml
[mcp_servers.slipramp]
url = "https://slipramp.example.com/mcp"
bearer_token_env_var = "SLIPRAMP_MCP_API_KEY"
```

Restart the Codex client, then verify the connection with `codex mcp list` or
`/mcp`. The Codex desktop app, CLI, and IDE extension share this configuration.
Use HTTPS unless the connection already travels over a trusted encrypted
network such as a tailnet.

OAuth and API-key authentication can remain enabled together. Tokens that do
not start with the Slipramp API-key prefix are treated as OAuth access tokens
only when OAuth configuration is enabled.
