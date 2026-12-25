# Repositories and catalogs

This document defines the current Repository, catalog, Target, and Action
resolution contracts. [DESIGN.md](../DESIGN.md) owns the system-wide
architecture; [CATALOG_VALIDATION.md](../CATALOG_VALIDATION.md) covers developer
setup and validation workflows.

## Repository lifecycle

A Repository registration has a stable identity, one clone URL, and one tracked
branch. HTTPS, SSH, and SCP-style Git URLs are accepted; credentials embedded in
HTTPS URLs are rejected. Optional logical credential names select separate
Server refresh and Controller checkout credentials.

Administrators may change credential references, commit-link configuration, and
commit-indexing mode. Clone URL and branch are part of registration identity and
do not change in place. Removing a Repository hides the registration while
preserving its durable history.

Connection testing is a bounded, non-persisting probe of a proposed clone URL,
branch, and Server refresh credential. It resolves the remote branch head using
the normal isolated Git environment but does not register, refresh, validate, or
activate anything. The Server cannot test a checkout credential because that
logical name resolves independently in each execution Cluster.

## Refresh and activation

Startup, periodic, and administrator-requested refreshes use one serialized
per-Repository path:

1. Fetch the tracked branch with the configured Server credential.
2. Check out the exact head in temporary storage.
3. Discover, decode, and validate the complete catalog.
4. Normalize Runtime, Target, Gate, and Health definitions and create or reuse
   their content-addressed catalog snapshot.
5. Create or reuse the immutable catalog revision for that commit.
6. Evaluate each intermediate first-parent commit against its own catalog for
   per-commit triggers. Atomically save matching revisions and deliveries,
   activate the head revision, and update Targets.
7. Remove the temporary checkout.

Repository contents, archives, and source bundles are never persisted in
PostgreSQL or object storage. Execution Jobs clone their exact commit directly.

The Server updates the Repository's latest refresh status and timestamps on
every completed refresh. History retains up to 50 immutable attempts per
Repository, recording the first result and subsequent changes to the outcome,
fetched commit, or bounded non-sensitive diagnostic. Each entry includes the
source and timing of the attempt that recorded the change. A requested refresh
always returns its completed result.
Revalidating an already accepted head leaves Target relevance and trigger
deliveries unchanged. Invalid heads never replace the last valid active revision.

Every accepted Repository commit has its own catalog revision, even when its
catalog is identical to another commit. The revision retains the exact commit
SHA and references a reusable catalog snapshot. Snapshot identity is the
lowercase SHA-256 digest of a versioned canonical JSON manifest whose entries
are grouped by kind and sorted by name. Each entry includes its kind grouping,
name, source path, source document number, and complete persisted JSON
definition. Operational timestamps and revision or Repository identity are not
snapshot content, so equal catalogs deduplicate across commits and
Repositories. Snapshot creation, revision creation, mutable Target updates, and
activation commit in the same PostgreSQL transaction.

## Catalog format and validation

Catalog resources use `slipramp.com/v1alpha1`. YAML files below `.slipramp` are
discovered recursively in lexical path order and may contain multiple Runtime,
Target, Gate, or Health documents. Strict decoding rejects unknown fields
and duplicate mapping keys.

One staged catalog implementation is shared by Server refresh,
`slipramp catalog validate`, and `slipramp catalog explain`:

- Discovery and decoding retain source positions and aggregate independent
  diagnostics.
- Portable validation checks repository-owned contracts while accepting
  unknown, well-formed Placement names.
- Deployment validation resolves the configured Placement set and verifies
  existence, credential offerings, and resource constraints. It also checks
  the configured names and types of sources used by Gates and Health.

Server refresh always performs deployment validation. An empty Placement set
does not implicitly select portable validation. Validation is static: it does
not contact Kubernetes, inspect registries, or resolve Secret values.

Diagnostic codes are the stable machine contract. Messages and hints may
improve without requiring callers to parse them. Diagnostics sort by source,
position, severity, and code for reproducible text, JSON, and SARIF output.
Warnings do not prevent Server activation; CLI strict mode may treat them as a
failing local result.

A generated Draft 2020-12 JSON Schema supplies per-document editor feedback.
Cross-document references, resolved defaults, repository-aware checks, and
deployment rules remain in the shared Go validator.

## Health definitions and attachments

A `Health` resource describes workload metrics from one named Prometheus
[Gate source](../CONFIGURATION.md#gate-sources). A Target and a Kargo Stage
can reference the same definition. Use separate definitions when queries
need to distinguish environments. This example assumes two recording rules.

```yaml
apiVersion: slipramp.com/v1alpha1
kind: Health
metadata:
  name: api-production
spec:
  source: homelab
  metrics:
    - name: error-rate
      title: Error rate
      query: 'api:http_error_ratio:5m{environment="prod"}'
      unit: ratio
      warning: { above: 0.01 }
      critical: { above: 0.05 }
    - name: latency
      title: P95 latency
      query: 'api:http_latency_p95:5m{environment="prod"}'
      unit: seconds
      warning: { above: 0.3 }
      critical: { above: 1 }
```

- Resource, source, and metric names are DNS labels. Declare 1 to 16 metrics
  with unique names in display order. Titles are optional. Queries must be
  nonempty, have no surrounding whitespace, and fit in 16,384 characters.
  Each query should yield a single finite sample. Units are `number`, `ratio`,
  `seconds`, or `bytes`.
- Both thresholds are optional. Each takes one finite, strict `above` or
  `below` bound. When both are present, critical must be higher than warning
  for `above` and lower for `below`. Compare against raw values.
- A Target can set `spec.health: api-production` even without a `sync` Action.
  The name must resolve in the same catalog. A Stage can set the
  [Health annotation](../CONFIGURATION.md#kargo-stage-metadata) independently
  of any Target.
- Attachment resolution uses the owning Repository's active revision.
  A definition edit takes effect without a new Stage observation. Archiving
  either subject removes its attachment from the active set. Health never
  changes Run scheduling, review, Promotion eligibility, or native Kargo status.

The snapshot manifest includes Health definitions when present and preserves
metric order. Each definition also has a digest of its canonical JSONB spec.
Resolution retains Repository and revision identity even when two definitions
have identical content.

## Workload health observations

The Server derives polling demand from active attachments at startup, after
catalog activation and Stage snapshots, and once per second to catch removals
and changes in Stage freshness. A Stage older than its integration's maximum
observation age cannot supply demand. Another current subject can keep the
same query active. Removing the final attachment cancels outstanding work.

Within a source, identical PromQL expressions share one poll per interval.
A slow source uses only its own [request slots](./gates.md#prometheus-queries).
Each failed query backs off independently with jitter up to one minute, or
the source interval if longer. A success restores the normal cadence.
Release checks have separate demand and evidence.

PostgreSQL holds one current observation per Repository, Health name and
metric name. Each carries the catalog revision, definition digest, evaluation
time, expiry and either a finite value or a bounded diagnostic. Changing the
active revision retires the previous observations. Writes check the active
revision and digest and reject older or equal evaluation times. After a
restart the Server can serve persisted observations and immediately polls
active queries again. No series history is stored.

### Summary reads

Both endpoints require [product read access](./identity.md#api-keys-and-permissions).

- `GET /api/v1/targets/{targetId}/health`
- `GET /api/v1/promotion-stages/{stageId}/health`

Each read resolves the attachment and its observations in a single PostgreSQL
snapshot. Reads never contact Prometheus. Clients receive metric names, titles,
units, thresholds, freshness and results. Queries, private source settings,
upstream responses and series labels stay out of the response.

| Attachment state | Meaning |
| --- | --- |
| `unconfigured` | No Health attachment on the subject |
| `unresolved` | Invalid annotation, stale Stage, ambiguous or missing Repository mapping, or missing definition |
| `unavailable` | The configured Prometheus source is missing or changed type |
| `configured` | Each metric reports its own observation state |

A metric starts `pending`. A successful observation is `fresh` until three
source intervals after evaluation. A query error replaces the previous value
with a `failed` observation. Expired observations are `stale`, including
expired failures. A removed source makes every metric `unavailable`. Only
fresh observations include values. Queries must express any separate scrape
freshness requirement.

The verdict is the worst fresh threshold breach, critical before warning.
Without a breach, the verdict is healthy if every thresholded metric is fresh
and unknown otherwise. Definitions without thresholds omit the verdict.
The independent `incomplete` flag identifies gaps even alongside a fresh
critical metric or a healthy verdict with missing contextual metrics.

### History and change markers

Target Overview and Stage detail show a compact summary only for attached
subjects. Native Kargo health remains a separate observation. Opening Health
loads series for the visible subject and range. Selecting a metric reuses that
response. The URL omits the default six-hour range and first metric. The
browser discards history from a different subject, range, catalog revision or
definition digest.

Both history endpoints require product read access and a `range` parameter.

- `GET /api/v1/targets/{targetId}/health/history`
- `GET /api/v1/promotion-stages/{stageId}/health/history`

| Range | Evaluation step | Points per metric including endpoints |
| --- | --- | --- |
| `1h` | 15 seconds | 241 |
| `6h` | 1 minute | 361 |
| `24h` | 5 minutes | 289 |
| `7d` | 30 minutes | 337 |

The Server runs each distinct expression from the current definition once
over the requested window. Clients cannot supply a query. All expressions
share a 15-second deadline including queue time. The configured source
timeout still bounds individual HTTP requests. Each series must contain one
matrix series with finite numeric samples. Missing steps are null and charts
leave gaps. An empty or invalid response gives that metric a diagnostic.
Other series, markers and the independently polled summary remain usable.
A definition edit changes the query for the entire chart, including the
period before the edit. See [viewer configuration](../CONFIGURATION.md#gate-sources)
for the optional links to Prometheus and Grafana.

Markers use the durable subject ID even when multiple subjects share a
definition. Target markers link to Runs at their recorded finish time and
include the Action and outcome. Stage markers link to Promotions at the time
the Controller observed a terminal Kargo outcome. A successful Promotion
does not establish when traffic shifted. The response includes the newest
100 events within the inclusive window and flags truncation. The event list
keeps overlapping markers individually accessible.

## Target identity and relevance

Repository plus `metadata.name` is a Target's stable catalog key. The Server
assigns a UUID that remains stable while the key is active or later reactivated.
Renaming creates a new Target and archives the old one. Removal archives the
Target with its last accepted definition and never destroys infrastructure.

Accepting a changed head compares paths between accepted revisions against each
Target's `watch` patterns. Affected, new, and reactivated Targets advance their
desired relevance commit. An unaffected Target may therefore retain a desired
commit older than the active catalog revision. For per-commit Targets the
last matching commit supplies that marker, including when a later commit
reverts the change. A matching latest-wins trigger uses the accepted head.
PR preview triggers separately match these same patterns against the PR diff
from its merge base. PR heads never advance tracked-branch relevance.
Watch patterns update relevance;
they do not execute an Action by themselves.

Catalog revision reads resolve immutable definitions through the revision's
catalog snapshot and combine them with revision-specific commit metadata. The
active catalog view joins that revision with mutable Target state from one
repeatable-read PostgreSQL transaction snapshot so a refresh cannot produce a
mixed view. Runs continue to pin the catalog revision, not the shared snapshot,
and therefore retain exact Git provenance.

## Action resolution and parameters

Each Action declares its own `intent`. Use `preview` to inspect infrastructure
or produce a plan, `reconcile` to converge infrastructure on the repository's
desired state, and `operation` for other changes such as a restart or upgrade.
The Action name and command are independent of intent. A preview may still
declare Artifacts and repository Gates.

An Action can publish a [structured Target output set](./artifacts.md#structured-keys)
with `outputs: {}`. This declaration applies to the command or the final
apply Job. Consumers select a JSON key with `targetOutput.target` and
`targetOutput.key`. A published file instead uses `targetOutput.action` and
an optional `targetOutput.name`. Catalog validation checks publisher declarations.
Run creation checks the current set for the requested key.

An Action with `reconcile` or `operation` intent can define a fixed plan and
apply pair for manual, API, dependency, and per-commit Git Runs. Put both commands in
`phases`. Action-level `inputs` bind published Target outputs for the
plan Job alone. Their names must be distinct from apply inputs. The plan
declares the output and each apply input names its source
with `fromPlan`. The input name can differ from the output name.

```yaml
actions:
  sync:
    intent: reconcile
    phases:
      plan:
        command: [./slipramp.sh, preview]
        artifacts:
          report:
            path: /slipramp/artifacts/plan.json
            mediaType: application/vnd.slipramp.terraform-plan+json
            sensitive: true
          saved-plan:
            path: /slipramp/artifacts/plan.tfplan
            sensitive: true
      apply:
        command: [./slipramp.sh, apply]
        review: required
        inputs:
          reviewed:
            fromPlan: saved-plan
            mountPath: /slipramp/inputs/plan.tfplan
```

Both Jobs use the frozen Runtime, Placement, parameters, and Git revision.
The [RustFS stack wrapper](../../examples/infrastructure-ops/terraform/environments/rustfs/slipramp.sh)
initializes Terraform in each fresh checkout and runs `terraform show -json`
on the saved plan. The JSON report lets Slipramp skip review and apply
when the plan has no changes. For OpenTofu, use `tofu show -json` and
`application/vnd.slipramp.opentofu-plan+json`. A binary plan alone follows
the ordinary apply flow. Omit `review` to release apply automatically.

A missing required output fails the Run before apply can start. The Server selects
the sealed Artifact from the same Run and the Harness verifies its digest
before starting the apply command. [Run lifecycle](./plan-apply-runs.md)

A Target can set `queue: strict-fifo` with an effective `maximumActiveRuns`
of one. Set `git.delivery: per-commit` on a named Git trigger to admit each
matching commit. This delivery policy requires strict FIFO. For a phased
Action, place optional review on apply. [Ordered delivery](./plan-apply-runs.md#per-commit-delivery-and-target-fifo)

Target defaults supply Runtime, Placement, timeout, credentials, and resources.
`maximumActiveRuns` is a positive Target scheduling limit and defaults to one;
it applies across all Actions and execution Clusters for the durable Target
identity. Action scalar overrides replace execution defaults; credential and
resource maps merge by key. Resolution copies definitions rather than mutating
the catalog, and Runtime, Target, and Gate definitions always come from the
same revision.

Parameters are `string`, `boolean`, finite `number`, or `enum`, with required and enum
constraints validated before Run creation. Each parameter maps to exactly one
environment variable or argument. Arguments append in lexical parameter-name
order. Unset optional parameters emit nothing. Commands are explicit argument
arrays; shell behavior must be requested explicitly.

One explanation model records effective values and provenance from Action,
Target, Runtime, Placement, supplied parameters, and built-in defaults. Offline
explanation may leave Placement-dependent values unresolved; Server explanation
uses current validated Placement configuration. Explanations do not render
Jobs, inspect Secrets or images, select Artifact contents, or execute Actions.
Run creation remains the authoritative validation boundary.

An Action trigger has a DNS-label name, selects exactly one source variant, and
may supply static parameters validated by those same parameter rules. A `git`
trigger reacts to the containing Target's `watch` paths and may opt into Run
review. A `schedule` trigger supplies a validated five-field UTC cron
expression. A `dependency` trigger selects published input names or ordering
Targets declared by the Action. Git, dependency and schedule triggers resolve
published inputs at Run creation. Automatic triggers reject explicit Artifact
selection. A single-command Git or dependency trigger can request review.
A phased Action puts review on apply.

Published inputs and `dependsOn` entries form a directed graph of Targets in
one Repository. The catalog rejects cycles, including self-references, and
checks ordering Action names. Each ordering Target can appear once per Action.
A dependency trigger selects one or more distinct `inputs` or `targets`.
See [Target dependencies](./runs.md#target-dependencies).

```yaml
triggers:
  - name: nightly-preview
    schedule:
      cron: "0 3 * * *"
    parameters:
      refresh: true
```

## Commit metadata

Commit metadata is presentation data, separate from exact execution SHAs.
Repositories may disable indexing, retain observed heads, or index tracked-branch
history. History indexing is asynchronous and does not block catalog refresh or
turn historical commits into catalog revisions or trigger deliveries.

Commit detail is scoped by Repository and full SHA. It may show Runs pinned to
the commit and Promotions that use it as a base or candidate revision. Equal Git
object IDs in different Repositories never merge product history.
