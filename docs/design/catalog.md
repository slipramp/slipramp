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
4. Normalize the persisted Runtime, Target, and Gate definitions and create or reuse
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
lowercase SHA-256 digest of a versioned canonical JSON manifest whose Runtime
and Target entries are sorted by name. Each entry includes its kind grouping,
name, source path, source document number, and complete persisted JSON
definition. Operational timestamps and revision or Repository identity are not
snapshot content, so equal catalogs deduplicate across commits and
Repositories. Snapshot creation, revision creation, mutable Target updates, and
activation commit in the same PostgreSQL transaction.

## Catalog format and validation

Catalog resources use `slipramp.com/v1alpha1`. YAML files below `.slipramp` are
discovered recursively in lexical path order and may contain multiple Runtime or
Target documents. Strict decoding rejects unknown fields and duplicate mapping
keys.

One staged catalog implementation is shared by Server refresh,
`slipramp catalog validate`, and `slipramp catalog explain`:

- Discovery and decoding retain source positions and aggregate independent
  diagnostics.
- Portable validation checks repository-owned contracts while accepting
  unknown, well-formed Placement names.
- Deployment validation resolves the configured Placement set and verifies
  existence, credential offerings, and resource constraints.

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
