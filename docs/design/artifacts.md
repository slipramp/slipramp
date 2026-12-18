# Logs and Artifacts

This document defines durable Run output, live log ingestion, declared Artifact
transfer, report projections, input provenance, and retention.

## Storage model

PostgreSQL is authoritative for Artifact identity, producing Run, declaration,
media type, sensitivity, lifecycle, size, digest, object key, retention, and
provenance. S3-compatible storage contains bytes only. The Server is the sole
object-store client; Controllers and the Harness transfer through authenticated
Server endpoints.

Each assignment includes a credential derived from the execution UUID and an
installation signing key. It permits the input downloads and declared output
names of that execution. Rotating the signing key invalidates active
transfer credentials, so affected Runs must be canceled and started again.

## Live and retained logs

The Controller follows Pod output once and posts bounded chunks with monotonic
byte offsets. The Server writes object bytes before committing their digest and
offset metadata. Retrying identical bytes at the same offset is idempotent;
recovery starts from the durable cursor and verifies any replayed prefix.

Live viewing and retained logs share this ingestion path. Reconnectable SSE uses
the next durable byte offset as its event ID. Clients validate offsets, suppress
overlap after reconnect, and distinguish sealed completion from an explicitly
failed partial log. Pod output is the source during execution but never the
durable record.

Before reporting a terminal outcome, the Controller gives each seal request
two minutes to complete. The Server reads the committed chunks in bounded
parallel batches and verifies the final byte size and SHA-256 digest in offset
order. Verification stops at the end of the snapshot, even while the log is open.
If shutdown interrupts sealing, the Controller retries the same size and digest.
The Server acknowledges a new or matching seal with HTTP 204. An empty HTTP
200 leaves the seal unconfirmed and triggers a retry.

If the source disappears after a durable prefix, the log enters `failed` without
a digest. Failed prefixes remain streamable as incomplete evidence but are not
offered as complete downloads.

## Declared outputs and inputs

The Harness uploads only output names frozen into the Run snapshot. The Server
streams bytes to object storage and commits authoritative metadata only after
the write and validation succeed. Each upload attempt writes to its own object
key so rejected or concurrent requests cannot overwrite accepted contents. A
failed upload leaves no authoritative Artifact record; orphan reconciliation
removes abandoned objects after a grace period and a final PostgreSQL check.

An output path defaults to `/slipramp/artifacts/<artifact-name>`. An input mount
path defaults to `/slipramp/inputs/<input-name>`, including in the apply phase.
Catalog validation and Run snapshots use the resolved paths.

An explicit Artifact input selects one retained Artifact. Its declaration names a
producer Action and compatibility rule. The supported rule is
`exact-catalog-revision`: the consumer is pinned to the producer's Target,
commit, catalog revision, and relevance marker. Multiple inputs must agree on
that provenance. Artifact contents are never embedded in Run creation requests.

This contract supports preview/apply flows without making preview mandatory.
In a phased Run, the plan receives Action-level published inputs frozen at
creation. Apply can access only its own plan bindings.
`phases.apply.inputs.<name>.fromPlan` resolves against the
plan's declared outputs. The Server binds the sealed Artifact ID and SHA-256
digest before queuing apply. The Harness downloads it using apply's execution
token and verifies the digest before installing the file at `mountPath`.
The Run owns a `plan-log` and, when apply runs, an `apply-log`. The Run log stream
defaults to the current execution. A client can select a retained log by
Artifact ID and reuse that ID with its byte offset when reconnecting. Sealed
logs can also be downloaded by ID.

Direct Actions remain independently runnable when their catalog declarations
allow it.

### Published Target outputs

#### Structured keys

An Action opts into a Target-wide output set with `outputs: {}`. Its command,
or its apply phase for paired Jobs, writes `/slipramp/artifacts/outputs.json`.
An explicit `outputs.path` overrides this path. The Harness transfers it as a
reserved sensitive Artifact named `target-outputs`. The JSON object matches
`terraform output -json`. Each entry requires a JSON `value` (including null)
and a boolean `sensitive`. Optional `type` metadata stays in the source file.
Scripts can produce the same envelope without Terraform.

The Server accepts up to 1 MiB and 1,024 keys. Keys contain 1–256 characters
with no control characters or surrounding whitespace. Duplicate keys, missing
flags and malformed documents fail ingestion with value-free diagnostics.
PostgreSQL indexes key names, sensitivity flags and private per-key HMACs on
the source Artifact. Each HMAC covers the key and canonical JSON value,
preserving exact integers. Rotating the Artifact token secret invalidates
comparisons with older fingerprints. Product responses omit the fingerprints.
Values stay in object storage. The current reference protects the source from
expiry. Superseded sources follow normal Run Artifact retention.

All declaring Actions on a Target share one current reference. Recording a
successful command or apply replaces the reference atomically with the Run
outcome, so an empty object clears all keys. A [no-op plan](./plan-apply-runs.md#no-op-plans)
skips the apply Job and leaves the current set in place. Failed, canceled, replayed,
off-branch and pull request executions leave the set unchanged. Catalog
activation clears the reference if the publishing Action retires its
declaration. Removing the Target or Repository also clears it.

`GET /api/v1/targets/{targetId}/outputs` returns the current keys and flags
with producing Run, Action, commit and finish time. It omits sensitive values
for every role. The source Artifact uses sensitive download permissions.
Before publication the response has no producer. A successful empty set
retains its producer.

A same-Repository `targetOutput: {target: network, key: subnet_ids}` input
binds the current source Artifact and that key's sensitivity at Run creation.
A missing key prevents creation. The frozen Artifact ID, size and digest
identify the source set. The Server verifies that source before returning
only the selected JSON value to the execution, including for sensitive keys.
The Harness verifies the transfer digest of the selected bytes. Replacing outputs starts work only for opted-in
[dependency triggers](./runs.md#target-dependencies).

#### Published files

An Action publishes a declared Artifact with `publish: true`. Within the same
Repository a consuming Action can declare a `targetOutput` input naming that
Target and Action. The producer Artifact name defaults to the consumer's input
name. Set `targetOutput.name` when the names differ. Catalog validation checks
that the producer declares the publication. Each input takes exactly one source.

Target status lists the input names that require manual Artifact selection for
each Action. Action explanations and frozen Run inputs expose the same selection
requirement per input.

PostgreSQL tracks the current Artifact ID for each declared publication. A
successful terminal Run observation updates the references for its sealed,
published outputs in the same transaction as the outcome. The most recently
recorded success supplies the value, including when multiple Runs overlap.
Replayed observations and unsuccessful Runs leave the publication intact.
For phased Actions, a published plan file becomes current when apply succeeds
or a no-op plan finishes the Run successfully.
Runs checking out a pull request head different from their catalog commit
leave tracked-branch publications intact.
Catalog activation removes retired declarations and releases their current Artifacts.
A reintroduced declaration requires a new publication.

Creating a consumer Run freezes the current published Artifact IDs, digests,
and producing Run provenance in the same transaction as the Run. If a required
publication has no value, creation fails and identifies the missing source.
The consumer uses its own Git revision and relevance marker unless explicitly
selected Artifacts also pin its revision. Propagation requires a dependency trigger.
Execution credentials can download only the bindings frozen for that Run.

A published output inherits `sensitive: true` from the producing Run's
Artifact declaration. Product downloads require sensitive Artifact read access.
The consuming Run receives the original bytes at its declared mount path.
Changing sensitivity in Git affects future producer Runs. Each existing Artifact
and its consumer bindings retain the sensitivity recorded at upload.

## Structured reports

Declared media types may opt into registered Run report adapters. Report source
Artifacts are sensitive because tool output may contain secret values. An
adapter validates the source and produces a bounded, versioned, value-free
projection for product summaries and structured detail.

Current adapters cover Terraform plan JSON, OpenTofu plan JSON, pyinfra deploy
output, Ansible playbook event reports, and a generic step report for repository
scripts. Terraform and OpenTofu remain distinct tools and media types even when
they share a compatible projection model. Projections retain tool identity,
version, mode, aggregate counts, and normalized changes while excluding
provider values and other unnecessary source data. The Ansible projection
retains bounded play, task, host, and outcome structure, excludes arbitrary
module result values, and hard-redacts tasks whose results indicate `no_log`.

The generic step report is a final, descriptive hierarchy with at most one
level of child steps. It records bounded identifiers, display names, outcomes,
and elapsed durations without arbitrary result payloads. Array order preserves
the script's reported execution order; step relationships do not create a
Slipramp workflow, retry, dependency, or live progress protocol.

The Ansible runtime helper records the checkout's repository directory in its
version 2 source envelope. The adapter uses that directory to make task paths
repository-relative and omits paths outside it; it does not infer the checkout
location from container path names. The Server owns task redaction, so clients
render the validated projection directly. Host recap totals and host-task event
counts are separate: loops, rescued failures, and ignored failures can make
them differ. The projection schema remains version 1; source and projection
versions evolve independently.

The original source remains the immutable Artifact. PostgreSQL stores report
kind, projection version, bounded summary, and projection object metadata; the
object store holds source and projection bytes. Reading projection detail or
source content uses sensitive-Artifact authorization.

The Web presents Ansible recap totals and complete or partial status before
progressively disclosing play, task, and per-host outcomes in event order. It
supports bounded filtering and pagination, collapses successful unchanged
tasks by default for large reports, preserves redaction labels, and keeps batch
host results keyboard and screen-reader navigable. When projection detail or
source content has expired, retained summary metadata remains visible with an
explicit expiry notice; source download continues to require sensitive
Artifact authorization while retained.

Reports are descriptive output. They do not determine Run outcome, prove
infrastructure state, or create an approval gate.

## Retention and usage

One installation-wide retention period applies to sealed Artifacts and failed
partial logs. Sealed Artifact age starts at sealing; failed-log age starts when
the producing Run finishes. The Server first marks eligible metadata `expired`,
deletes every owned object idempotently, then marks metadata `deleted` and
clears object-location metadata, including log-chunk transfer records. Artifact
history, report summaries, and provenance remain after byte deletion.

Artifacts cannot expire while their producing or consuming Run is unfinished or
while a nonterminal Promotion protects them. Current published Target outputs
remain retained until replaced or their declaration or Repository is removed.
S3 lifecycle rules do not expire owned objects independently.

Storage usage is derived from authoritative metadata for retained and
not-yet-deleted content, including durable prefixes of open or failed logs. It
reports logical recorded bytes, not object-store capacity, physical allocation,
replication overhead, free space, or provider billing.
