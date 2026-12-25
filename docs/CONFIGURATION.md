# Slipramp Configuration

This reference covers process-level configuration for the Slipramp Server,
Controllers, and Web. For Kubernetes values and Secret wiring, see the
[Server/Web chart](../deploy/charts/slipramp/README.md) and
[Controller chart](../deploy/charts/slipramp-controller/README.md).

## Server configuration

### Environment

The Server accepts these environment variables:

| Variable                                    | Default                          | Purpose                                                                                                                    |
| ------------------------------------------- | -------------------------------- | -------------------------------------------------------------------------------------------------------------------------- |
| `SLIPRAMP_SERVER_ADDRESS`                   | `:8080`                          | TCP address on which the Server listens                                                                                    |
| `SLIPRAMP_SERVER_METRICS_ADDRESS`           | `:9091`                          | Dedicated operational metrics listener address                                                                             |
| `SLIPRAMP_SERVER_SHUTDOWN_TIMEOUT`          | `10s`                            | Graceful shutdown deadline                                                                                                 |
| `SLIPRAMP_SERVER_TRUST_PROXY_HOPS`          | `0`                              | Exact trusted proxy hops used to resolve client IPs for HTTP logs and OIDC login-start throttling                           |
| `SLIPRAMP_CONTROLLER_ENROLLMENT_TOKENS`     | `{}`                             | JSON object mapping cluster names to their bootstrap enrollment credentials                                                |
| `SLIPRAMP_PLACEMENTS_FILE`                  | Unset                            | Path to the versioned YAML placement configuration                                                                         |
| `SLIPRAMP_REPOSITORY_REFRESH_CREDENTIALS`   | `{}`                             | JSON object mapping refresh credential names to mounted Git config files                                                   |
| `SLIPRAMP_REPOSITORY_REFRESH_INTERVAL`      | `1m`                             | Interval between repository and promotion branch-drift refreshes                                                           |
| `SLIPRAMP_REPOSITORY_FETCH_TIMEOUT`         | `30s`                            | Deadline for fetching one repository branch                                                                                |
| `SLIPRAMP_DATABASE_URL`                     | Local development PostgreSQL URL | PostgreSQL connection URL                                                                                                  |
| `SLIPRAMP_DATABASE_CONNECT_TIMEOUT`         | `10s`                            | PostgreSQL startup deadline                                                                                                |
| `SLIPRAMP_S3_ENDPOINT`                      | `http://127.0.0.1:9000`          | S3-compatible endpoint URL                                                                                                 |
| `SLIPRAMP_S3_REGION`                        | `us-east-1`                      | S3 bucket region                                                                                                           |
| `SLIPRAMP_S3_BUCKET`                        | `slipramp`                       | Artifact-content bucket                                                                                                    |
| `SLIPRAMP_S3_ACCESS_KEY_ID`                 | `slipramp`                       | S3 access key ID                                                                                                           |
| `SLIPRAMP_S3_SECRET_ACCESS_KEY`             | `slipramp-development`           | S3 secret access key                                                                                                       |
| `SLIPRAMP_S3_STARTUP_TIMEOUT`               | `10s`                            | S3 bucket availability check deadline                                                                                      |
| `SLIPRAMP_ARTIFACT_TOKEN_SECRET`            | Required                         | HMAC key for execution-scoped harness artifact credentials; use at least 32 random bytes                                         |
| `SLIPRAMP_ARTIFACT_RETENTION_PERIOD`        | `720h`                           | Age after sealing when an artifact becomes eligible for expiration                                                         |
| `SLIPRAMP_ARTIFACT_RECONCILIATION_INTERVAL` | `1h`                             | Interval between artifact expiration, deletion, and orphan reconciliation passes                                           |
| `SLIPRAMP_ARTIFACT_ORPHAN_GRACE_PERIOD`     | `24h`                            | Minimum object age before an unreferenced object may be deleted                                                            |
| `SLIPRAMP_OIDC_ISSUER`                      | Required                         | Issuer URL for the single browser-login OIDC provider                                                                      |
| `SLIPRAMP_OIDC_CLIENT_ID`                   | Required                         | OIDC relying-party client ID                                                                                               |
| `SLIPRAMP_OIDC_CLIENT_SECRET`               | Required                         | OIDC relying-party client secret; supply through deployment secret configuration                                           |
| `SLIPRAMP_OIDC_REDIRECT_URL`                | Required                         | Absolute provider callback URL ending at `/api/v1/auth/callback`                                                           |
| `SLIPRAMP_OIDC_SUBJECT_ROLES`               | Required                         | JSON object mapping explicitly enrolled OIDC subjects to `admin`, `operator`, or `viewer`; at least one admin is required  |
| `SLIPRAMP_PRODUCT_SESSION_LIFETIME`         | `12h`                            | Absolute lifetime of a local browser session                                                                               |
| `SLIPRAMP_MCP_OAUTH_ISSUER`                 | Unset                            | Optional MCP OAuth issuer; must exactly match `SLIPRAMP_OIDC_ISSUER` and be set together with the resource URL              |
| `SLIPRAMP_MCP_OAUTH_RESOURCE`               | Unset                            | Canonical external MCP URL ending in `/mcp`; required as the exact OAuth access-token audience                             |
| `SLIPRAMP_KARGO_INTEGRATIONS_FILE`          | Unset                            | Path to the versioned YAML Kargo integration configuration used for Stage inventory, operator creation, review preparation, health, and optional UI deep links |
| `SLIPRAMP_GITHUB_APP` | Unset | GitHub App ID, public Web URL, and mounted credential file paths for PR previews |
| `SLIPRAMP_GATE_SOURCES_FILE`                | Unset                            | Path to the versioned YAML source configuration used by Gates and Health                                  |

The Artifact token key must be supplied explicitly on every Server startup.
Rotating it invalidates credentials already issued to active Runs, including
credentials for Artifact uploads and selected Artifact inputs; cancel and rerun
affected Runs after a rotation.

The Server ignores `X-Forwarded-For` by default. Set trusted proxy hops only
when every request reaches the Server through that exact number of controlled
proxies. The Web preserves the incoming header when proxying browser OIDC
requests so the same resolved client IP is available to Server request logs and
login-start throttling.

### GitHub pull request previews

1. Register a GitHub App on GitHub.com. Grant **Pull requests** read and write,
   subscribe to **Pull request**, and install the App on the infrastructure repository.
2. Set the active webhook URL to `https://slipramp.example.com/api/v1/webhooks/github`
   and set a random webhook secret. Route this URL to the Slipramp Server.
3. Generate an App private key. Mount the PEM and webhook secret in the Server.
   Configure the App ID and the public Web URL used for Run links:

   ```sh
   export SLIPRAMP_GITHUB_APP='{"appId":123456,"publicUrl":"https://slipramp.example.com","privateKeyFile":"/var/run/slipramp/github-app/private-key.pem","webhookSecretFile":"/var/run/slipramp/github-app/webhook-secret"}'
   ```

4. Register the GitHub clone URL and PR base branch once as a Repository. Configure
   the usual refresh and checkout credentials for private Git repositories.
   Commit a named trigger on the tracked branch:

   ```yaml
   spec:
     path: terraform/environments/rustfs
     watch:
       - terraform/environments/rustfs/**
       - terraform/modules/rustfs-bucket/**
     runtime: terraform-rustfs
     actions:
       preview:
         intent: preview
         placement: terraform-preview
         credentials:
           operations: rustfs-preview
         command: [./slipramp.sh, preview]
         triggers:
           - name: preview-on-pr
             pullRequest: {}
         artifacts:
           report:
             path: /slipramp/artifacts/plan.json
             mediaType: application/vnd.slipramp.terraform-plan+json
             sensitive: true
   ```

The example wrapper creates a saved plan and writes its JSON representation with
`terraform show -json`. The comment includes resource counts when the report
is available. GitHub receives the Target and Action names, commit, Run link,
status and aggregate counts. Logs, resource addresses and plan values stay in
Slipramp.

PR code runs with the preview Placement's service account, credentials and
network access. Use credentials scoped for planning, including required state
locking, and grant write access to the repository only to trusted contributors.
Slipramp accepts same-repository PRs that GitHub attributes to an owner,
member or collaborator. The App private key belongs to the Server.

See the [complete Terraform Target](../examples/infrastructure-ops/.slipramp/targets.yaml),
[Placement example](../examples/infrastructure-ops/placements.yaml) and
[Helm settings](../deploy/charts/slipramp/README.md).

### Identity and recovery

OIDC configuration is required for the Server to start. The subject-role map is
the installation's enrollment and role authority: unknown subjects cannot sign
in, at least one mapped subject must be an administrator, and a mapped role is
reapplied on each successful login. The first administrator signs in through
OIDC and can then create user API keys, service accounts, and service-account
keys through the authenticated management surface. There is no bootstrap API
key or anonymous product-route mode.

Browser sessions use an opaque, HTTP-only `slipramp_session` cookie. They have
a fixed absolute lifetime and no idle expiry. The callback validates
authorization code PKCE, state, nonce, issuer, signature, audience, and token
time claims; provider access and refresh tokens are not retained. Every product
API operation requires either a local session or a Slipramp API key and applies
the principal's global role and, for a key, its scopes. The Streamable HTTP MCP
endpoint at `/mcp` accepts scoped Slipramp API keys and, when configured, JWT
OAuth access tokens. Both apply the same Principal role and scope checks to each
tool call. OAuth identities use the same subject enrollment map as browser
login. See [MCP](./MCP.md) for the tool and Codex configuration contract. The
web process forwards only the session to SSR API
calls, live-log streams, and artifact downloads; it also passes same-origin
login and callback requests to the Server.

Administrators can inspect users and service accounts in the Principal
inventory, disable or enable a Principal, revoke all of its API keys, and revoke
all of its local browser sessions. These controls are independent: disabling
does not revoke credentials, and removing a subject from the OIDC role map
prevents new logins but does not revoke an existing session. Use the explicit
session-revocation operation when immediate browser logout is required.

Back up the PostgreSQL database and OIDC deployment configuration together.
PostgreSQL contains principals, OIDC identity mappings, API-key digests, and
session digests, while API-key plaintext is never stored and must remain with
its client. A restore keeps API keys usable when their client still has the
secret and the restored record is active. The configured provider must retain
the same issuer and subject identifiers. If administrator credentials are
lost, an operator with deployment access can explicitly map a known OIDC
subject to `admin`, restart the Server, sign in, and issue replacement keys;
there is no configuration credential that bypasses OIDC.

### Placements

Placements are loaded from the file named by `SLIPRAMP_PLACEMENTS_FILE` when the
Server starts. Each placement selects a cluster registered in
`SLIPRAMP_CONTROLLER_ENROLLMENT_TOKENS` and may define Kubernetes
execution defaults
without giving the Server access to the Kubernetes API. For example, a
placements file may contain:

```yaml
apiVersion: slipramp.com/v1alpha1
kind: PlacementConfig
clusters:
  colo:
    maximumActiveRuns: 4
placements:
  infrastructure-admin:
    cluster: colo
    jobNamespace: slipramp-runs
    maximumActiveRuns: 2
    serviceAccountName: infrastructure-admin
    timeout: 30m
    resources:
      requests:
        cpu: 100m
        memory: 128Mi
      limits:
        cpu: "2"
        memory: 2Gi
    nodeSelector:
      topology.kubernetes.io/zone: us-west-2a
    podTemplate:
      metadata:
        labels:
          azure.workload.identity/use: "true"
      spec:
        runtimeClassName: kata
    actionVolumes:
      - name: operator-secrets
        csi:
          driver: secrets-store.csi.k8s.io
          readOnly: true
          volumeAttributes:
            secretProviderClass: infrastructure-credentials
    actionVolumeMounts:
      - name: operator-secrets
        mountPath: /run/operator/secrets
        readOnly: true
    credentials:
      terraform-backend:
        secretRef:
          name: terraform-backend
```

The loader rejects unknown fields, duplicate keys, unsupported versions, and
invalid Kubernetes names or resource quantities. The optional `podTemplate`
accepts Kubernetes pod metadata and spec extensions, but cannot replace
Slipramp-owned containers, init containers, restart policy, service account,
node selector, or run deadline. `actionVolumes` and `actionVolumeMounts` accept
Kubernetes Volume and VolumeMount objects owned by the operator. They are
frozen into each Run and exposed only to its Action container, never checkout,
Harness installation, or Placement preflight containers. Every mount must
reference a declared Action volume, and neither names nor mount paths may
conflict with Slipramp-owned execution resources.
Cluster scheduling defaults to four active Runs. A configured Cluster maximum
replaces that default, and a Placement maximum must be no larger than its
configured Cluster maximum.

### Gate sources

Repository-defined Gates and Health resources select administrator-configured
sources by name. Health requires a Prometheus source. Repository authors can
write queries that expose numeric data available to its credential. Scope
the credential to data suitable for the Repository's readers.

The optional `SLIPRAMP_GATE_SOURCES_FILE` points to a strict, versioned
configuration file.

```yaml
apiVersion: slipramp.com/v1alpha1
kind: GateSourceConfig
sources:
  homelab:
    type: prometheus
    url: http://prometheus:9090
    publicUrl: https://metrics.example.com/prometheus
    grafanaDashboards:
      infrastructure-ops/exporter-fleet: https://grafana.example.com/d/exporters/fleet
    evaluationInterval: 15s
    timeout: 5s
    maximumConcurrency: 4
```

The evaluation interval defaults to 15 seconds, the request timeout defaults
to five seconds, and concurrency defaults to four with a maximum of 32. The
timeout must be shorter than the interval. Source URLs must be absolute HTTP or
HTTPS URLs without credentials, query parameters, or fragments. Plaintext HTTP
is appropriate only when a trusted encrypted network already protects the
connection.

The optional `publicUrl` sets a browser-facing Prometheus base URL. Health
charts link to the expression, range and end time. Setting it exposes the
expression to product readers and the linked viewer. Keep sensitive values
out of PromQL. The optional `grafanaDashboards` map selects a public dashboard
URL by `Repository-name/Health-name` on this source. Slipramp adds the chart
window as `from` and `to` in Unix milliseconds. Both options follow the same
URL restrictions as the source. The browser uses its own viewer session.
Slipramp never forwards source credentials or substitutes the private
`url` for an omitted viewer.

The Server polls [attached Health metrics](./design/catalog.md#workload-health-observations)
even with no open dashboard. Gate checks have priority within the same
`maximumConcurrency` budget. When the limit exceeds one, one slot is reserved
for Gates. At a limit of one, waiting Gates go first as soon as the running
request finishes.

Authenticated or private-CA sources use absolute paths to files mounted for the
Server process. TLS client certificate and key files must be configured
together, and TLS settings require an HTTPS source:

```yaml
sources:
  production:
    type: prometheus
    url: https://prometheus.example.com
    bearerTokenFile: /var/run/slipramp/gates/token
    tls:
      caFile: /var/run/slipramp/gates/ca.crt
      clientCertificateFile: /var/run/slipramp/gates/tls.crt
      clientKeyFile: /var/run/slipramp/gates/tls.key
```

Secret file contents remain transport configuration and are not part of the
catalog contract. Repository refresh checks that the source exists and its
`type` matches the catalog Gate's `spec.evaluator.type`. Reachability is checked
at evaluation time. For local charts and outage checks, see
[local Health acceptance](./DEVELOPMENT.md#local-health-acceptance).

See [Release Gates](./GATES.md) for attachment examples, rollout order,
operational metrics, recovery behavior, and troubleshooting.

### Kargo integrations

Kargo integrations are loaded from the file named by
`SLIPRAMP_KARGO_INTEGRATIONS_FILE` when the Server starts. The file is optional;
when it is unset, no Kargo integrations are configured. A native-only
integration needs only its Cluster and Stage freshness limit:

```yaml
apiVersion: slipramp.com/v1alpha1
kind: KargoIntegrationConfig
integrations:
  prod:
    cluster: prod
    maximumStageObservationAge: 5m
```

Global and Stage locks and weekly windows apply to mediated Promotions even
on a native-only integration. Repository-defined Promotion Gates, review,
previews, and candidate-branch cleanup use optional additional configuration:

```yaml
apiVersion: slipramp.com/v1alpha1
kind: KargoIntegrationConfig
integrations:
  prod:
    cluster: prod
    uiUrl: https://kargo.example.com
    argoCdUiUrls:
      homelab: https://argocd.homelab.example.com
      prod: https://argocd.example.com
    repositories: [kcloud-ops]
    preparation:
      repository: kcloud-ops
      target: kargo-promotions
      action: prepare-review
    candidateBranchCleanup:
      retention: 168h
      credentials:
        kcloud-ops: github-write
    maximumStageObservationAge: 5m
    pendingReviewRetention: 192h
```

The loader requires exactly one document and rejects unknown fields, duplicate
keys, unsupported versions, invalid durations, and invalid integration values.
The selected Cluster must be registered in
`SLIPRAMP_CONTROLLER_ENROLLMENT_TOKENS`. Candidate branch cleanup credential
names must select entries in `SLIPRAMP_REPOSITORY_REFRESH_CREDENTIALS`.
`repositories` maps Stage Repository URLs to named Slipramp Repositories for
Promotion Gates and other Repository-aware capabilities. Review additionally
requires complete `preparation` coordinates and positive
`pendingReviewRetention`; those review fields may be omitted when the allowlist
is used only for Gates. Repository allowlists authorize Gate resolution,
review, Git audit, branch cleanup, and other Repository access; they do not
enroll Stages or authorize native Kargo execution.
Current contracts are documented in [Kargo Promotions](design/kargo.md),
[Controller execution](design/execution.md), and
[Logs and Artifacts](design/artifacts.md). Kargo integration and Placement
configuration are both loaded once at Server startup.

Operator-started Promotions require Kargo's admission and defaulting webhooks.
The Controller intentionally creates a Promotion from only its Stage and
Freight identity; Kargo populates the Stage promotion template and expands
`PromotionTask` references during admission.

Approval records permission for Kargo to continue; it is not a success result.
An operator-created automatic Promotion is approved immediately and does not
require a Kargo callback. Creation delivery remains separately awaiting,
delivered, stopped by cancellation, or failed. Automatic callbacks are optional and idempotent; their Git
audit fields may be omitted together when no Repository context applies.
After approval, the responsible Controller keeps observing the exact Kargo
Promotion until `Succeeded`, `Failed`, `Errored`, or `Aborted`, then reports the
phase, observation time, and an optional bounded sanitized diagnostic to the
Server. Until that report arrives, product views show the Promotion as approved
with Kargo still running. A `Succeeded` outcome describes Kargo's Promotion
only and does not add an independent Argo CD health check.

### Kargo Stage metadata

The Controller's configured Stage namespaces determine integration membership.
Every Kargo Stage in a namespace assigned to an integration belongs to that
integration, and each namespace must be assigned to exactly one integration in
a Controller configuration. Stage labels do not affect enrollment or ownership.
Deleting a Stage, moving it out of an integration's assigned namespaces, or
removing its namespace from the integration archives it only after the next
successful complete snapshot.

Enrolled Stages may supply Slipramp enrichment annotations:

```yaml
metadata:
  annotations:
    slipramp.com/promotion-application: external-dns
    slipramp.com/promotion-environment: prod
    slipramp.com/promotion-repository-url: https://github.com/example/ops.git
    slipramp.com/promotion-target-branch: environments/production
    slipramp.com/promotion-source-paths: '["terraform/dns", "config/production.yaml"]'
    slipramp.com/promotion-gates: '["teamspeak-idle"]'
    slipramp.com/health: dns-production
```

These annotations enrich the native Kargo Stage inventory; none are required to
retain, display, or natively promote a non-control-flow Stage. Native promotion
uses only the integration and Cluster, Project namespace, Stage name and UID,
and exact eligible Freight observed from Kargo. The Repository URL must exactly
match one active Repository in the integration's allowlist before Slipramp
enables review preparation. The application identifies the Argo CD Application
used for review and links. The environment selects a configured Argo CD
endpoint. The target branch is the branch Kargo updates. Source paths are a
JSON array of distinct, clean repository-relative paths used for preparation
and branch-drift checks; `.` selects the whole repository. Absolute paths and
parent traversal are invalid.

The optional `slipramp.com/health` value names one
[Health definition](./design/catalog.md#health-definitions-and-attachments).
Only the Repository URL and the Health name are needed for this attachment.
Exactly one active Repository on the integration's allowlist must match the
URL. Missing or invalid references leave native Kargo health and Promotion
eligibility unchanged.

Promotion Gates are an ordered JSON array of distinct Gate names from the
matched Repository's active catalog. The annotation may be omitted or set to
an empty array when no repository Gate is attached. A Stage with attached
repository Gates must supply a Repository URL that maps to exactly one active
Repository allowed by the integration. Slipramp resolves the Gates when it
accepts a Promotion.

The product reports native promotion, Slipramp review, and branch drift as
separate capabilities. Missing enrichment disables only review, previews,
links, or branch drift that actually need it; it does not disable **Promote**.
A `review-required` policy can be selected only while review is ready. If an
already configured policy loses enrichment, Slipramp preserves it and blocks
new Promotions until the context returns or an operator deliberately selects
`automatic`. Malformed annotations reject the observation rather than being
guessed. Template variables, directory layout, and branch naming conventions
are not inferred.

The optional successful-render acknowledgement currently recognizes a succeeded
last Promotion with `clone` and `commit` output-state aliases (including nested
aliases ending in `::clone` and `::commit`). The clone output must contain
`commits["./src"]` and `commits["target"]`; the commit output must contain
`commit`. These are the acknowledged source, render base, and render result Git
object IDs. Templates without this output convention still support inventory
and Promotions, but branch drift remains unknown until valid acknowledgement
evidence is available. Later failed Promotions preserve the last accepted
successful acknowledgement.

## Controller configuration

The controller requires in-cluster Kubernetes configuration and these
environment variables:

| Variable                                    | Purpose                                                                                                          |
| ------------------------------------------- | ---------------------------------------------------------------------------------------------------------------- |
| `SLIPRAMP_CONTROLLER_CLUSTER`               | Stable logical name of this execution cluster                                                                    |
| `SLIPRAMP_CONTROLLER_SERVER_URL`            | Absolute HTTP or HTTPS URL of the Slipramp Server; use plaintext HTTP only over a trusted encrypted network      |
| `SLIPRAMP_CONTROLLER_METRICS_ADDRESS`       | Metrics listener address; defaults to `:9091`                                                                    |
| `SLIPRAMP_CONTROLLER_MAXIMUM_ACTIVE_RUNS`   | Positive local worker limit for new assignments; defaults to `4`                                                |
| `SLIPRAMP_CONTROLLER_ENROLLMENT_TOKEN`      | Cluster-scoped bootstrap credential used only to enroll the controller                                           |
| `SLIPRAMP_CONTROLLER_TOKEN`                 | Controller-owned bearer credential registered during enrollment and used for ongoing requests                    |
| `SLIPRAMP_CONTROLLER_CHECKOUT_IMAGE`        | Pinned image containing `/bin/sh`, Git, and SSH for the checkout init container                                  |
| `SLIPRAMP_CONTROLLER_HARNESS_IMAGE`         | Pinned image whose entrypoint is `slipramp-harness`                                                              |
| `SLIPRAMP_CONTROLLER_GIT_CREDENTIALS`       | JSON object mapping logical checkout credential names to cluster-local Kubernetes Secret names; defaults to `{}` |
| `SLIPRAMP_CONTROLLER_EXECUTION_NAMESPACES`  | Required JSON array of exclusively owned execution namespaces                                                    |
| `SLIPRAMP_CONTROLLER_KARGO_INTEGRATIONS`    | JSON array of optional Kargo integration names and Stage namespaces; defaults to `[]`                            |

Each Controller owns its configured execution namespaces and uses
namespace-scoped RBAC. Git checkout and execution Secrets remain in that
Cluster. Optional Kargo observers submit complete Stage snapshots only after
all configured namespace listings and Stage normalization succeed. Each Kargo
Stage namespace belongs to exactly one integration in the complete observer
configuration. The same configured Kargo access is used by ordinary outbound
Controller commands to create, observe, and cancel Promotions. In each configured
Stage namespace, grant `patch` on `promotions.kargo.akuity.io` for cancellation
alongside the existing Stage `promote` permission. The Controller chart supplies
these permissions. As with creation,
the Server never receives Kubernetes credentials. Kargo-originated Promotions
bind their exact namespace, name, Stage, and first observed UID before terminal
reporting, while Slipramp-originated Promotions also require their stable
Slipramp annotation. Identity conflicts are left unresolved for operator
attention rather than guessed.
The metrics listener is unauthenticated and should remain reachable only from
the Cluster's trusted monitoring network. It exposes outbound Slipramp HTTP
client, Go runtime, and process metrics.

## Web configuration

The Web uses React Router v8 Framework/SSR mode and Mantine UI v9. It accepts
these environment variables:

| Variable           | Default                 | Purpose                            |
| ------------------ | ----------------------- | ---------------------------------- |
| `SLIPRAMP_API_URL` | `http://127.0.0.1:8080` | Server URL used by the web process |

The browser accesses login and callback paths through the web origin. The web
process forwards those requests to `SLIPRAMP_API_URL`, so local development and
deployments without path-based ingress routing still receive the Server's OIDC
redirects and cookies on the web origin.
