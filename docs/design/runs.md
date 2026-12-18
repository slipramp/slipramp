# Runs and scheduling

This document defines immutable Run creation, scheduling, reconciliation,
rerun, Git-trigger, and scheduled-trigger contracts. [Controller execution](./execution.md) defines local
Job behavior; [Logs and Artifacts](./artifacts.md) defines durable output.

## Immutable creation

Manual, API, MCP, Git-trigger, dependency, scheduled-trigger, and Promotion preparation
requests use one Run creation service. A request selects a durable Target UUID and Action name. The
service resolves the active catalog, validates parameters and Artifact bindings,
and freezes:

- Repository and checkout commit;
- catalog revision and independent Target relevance marker;
- Target, Action and its declared intent, Runtime, and effective Placement contract;
- normalized parameters and selected input Artifacts;
- Run source and optional actor snapshot.

Run creation requires a valid Action intent in the selected revision. An exact
rerun requires a valid intent in the frozen snapshot. A latest rerun resolves
the current Action. Repository Gates can be attached to any intent. Global
and Target locks and windows use the frozen intent to govern
`reconcile` and `operation` Runs at assignment. [Release Gates](./gates.md)

For unpinned requests, catalog resolution uses the immutable revision ID read
with the Target relevance marker, so concurrent refresh cannot mix the two.

Authenticated idempotency keys are scoped to the submitting Principal. Creation
and any required parent linkage commit atomically, including Git delivery and
Promotion preparation linkage. An ambiguous response can therefore be retried
without producing a detached execution.

Run source and actor are separate facts. Browser requests use `manual`, ordinary
API-key requests use `api`, MCP uses `mcp`, Git and dependency deliveries, PR previews and scheduled Runs
have no human actor, and Promotion preparation records its Promotion source.
Clients cannot choose a source value directly.

## Scheduling and lifecycle

PostgreSQL is the scheduling authority. A Controller claims the oldest eligible
queued Run for its Cluster while enforcing:

- the Run's review state and attached repository Gates
- current global and Target locks and weekly windows for mutating Actions
- the Target's active Run limit, which defaults to one;
- the installation's Cluster concurrency limit;
- any tighter Placement concurrency limit;
- ordinary FIFO order among Runs eligible under those constraints.

Target, Placement, and Cluster capacity are current deployment policy, not part
of the immutable Run snapshot. Raising a Target limit admits additional queued
Runs; lowering it blocks new assignments without canceling active Runs.
Infrastructure commands are never retried implicitly.

Queue explanation is derived at one read time and is not persisted as mutable
state. Pending review takes precedence, followed by unsatisfied locks, weekly
windows, attached repository Gates, exhausted Target capacity, Controller
reachability, Cluster or Placement capacity, and ordinary eligibility. Queue
age and FIFO position describe the queue at the time of the read.

Lifecycle phase, terminal outcome, review state, cancellation intent, Job
identity, observed container image identities, exit code, diagnostics, and
observation freshness are separate facts. A disconnected Controller or stale
observation does not rewrite phase or fail an active Run.

Run history is read from PostgreSQL in descending creation order. Filters may
combine Repository, commit, input Artifact, Target, Action, source, trigger,
Cluster, Placement, lifecycle phase, review state, and pagination. Trigger-name
filtering requires a source that carries a named automatic trigger, currently
`git`, `dependency`, `pull-request` or `schedule`. This allows `limit=1` to select the exact latest Run for one
named trigger without maintaining a separate latest-result projection.

The Runs tab on a Target groups its Runs by checkout commit and orders commits
by their newest Run. All commits on the page start expanded. Each group can
be collapsed or paginated independently. The URL records collapsed commits
and Run pages by commit SHA, so a rerun that moves an older checkout to the
top preserves the state of other visible commits.

Run creation inserts a queued `command` or `plan` execution. The Run references its
current execution by kind. A command execution uses the Run UUID so a
Controller can recover an existing Job by its deterministic name. The
execution owns the Job UID, container image identities, observation timestamps,
exit code, and diagnostic message.

For plan/apply Runs, a [Terraform or OpenTofu no-op](./plan-apply-runs.md#no-op-plans)
finishes the Run successfully without review or an apply execution.
Other successful plans atomically bind each declared apply input to a sealed
plan Artifact ID and digest and queue a distinct apply execution. Each Job
has its own UUID, observations and log Artifact. The Run retains its Target
slot through review and apply while the Cluster and Placement can serve
other Targets between Jobs.
[Phased catalog example](./catalog.md#action-resolution-and-parameters)

Assignment, observations, and terminal decisions update the execution and the
public Run lifecycle in one PostgreSQL transaction. The Run domain validates
Controller transitions under locks on both records. A queued cancellation,
review rejection, or Git supersession finishes the execution before assignment.
Duplicate terminal reports preserve the first completion time and result.

## Operator cancellation

Runs and Promotions both expose a `cancellation` object with `state` and, once
requested, `requestedAt` and the original `requestedBy` actor snapshot.
Posting to the resource's `/cancel` endpoint requires its write permission.

Run history and the Target Overview and Runs tabs support **Cancel selected**.
The table header checkbox selects eligible Runs on the current page. On the
Runs tab, **Select all** includes all expanded commits on the page. Refreshing
preserves checked Runs by ID, drops those that leave the view or become
ineligible, and leaves new arrivals unchecked. The web application requests
cancellation separately for each selected Run and reports individual failures.
If a request fails, the Run stays selected while it remains eligible.

Operator cancellation is derived from lifecycle phase, terminal outcome and
reason, and `cancellation_requested_at`; it is not another persisted status or
execution phase. The derived states are:

- `not-requested`: no operator intent exists, including queued Runs canceled by
  Git supersession or review rejection;
- `requested`: intent is durable while the Run remains assigned, preparing, or
  running;
- `completed`: the requested cancellation produced a terminal canceled outcome
  with reason `CancelRequested`;
- `overtaken`: another terminal outcome won the race before cancellation
  completed.

| Current phase / cancellation state | Authoritative operation | Resulting phase / cancellation state | Terminal outcome |
| --- | --- | --- | --- |
| queued / not-requested | Operator requests cancellation under the Run row lock | finished / completed | canceled with `CancelRequested`; no Controller command |
| assigned, preparing, or running / not-requested | Operator requests cancellation under the Run row lock | same phase / requested | none; intent becomes eligible for Controller delivery |
| assigned, preparing, or running / requested | Controller reports canceled with `CancelRequested` | finished / completed | canceled with `CancelRequested` |
| assigned, preparing, or running / requested | Controller reports succeeded, failed, or timed-out | finished / overtaken | reported outcome and reason |
| assigned, preparing, or running / not-requested | Controller reports an ordinary terminal outcome | finished / not-requested | reported outcome and reason |
| queued / not-requested | Git latest-wins supersedes the Run | finished / not-requested | canceled with `SupersededByGitChange` |
| queued / not-requested | A PR preview is superseded or the PR closes | finished / not-requested | canceled with `SupersededByPullRequest` |
| queued / not-requested | Review is rejected | finished / not-requested | canceled with `ReviewRejected` |
| any phase / requested, completed, or overtaken | Operator repeats cancellation | unchanged | unchanged |
| finished / not-requested | Operator requests cancellation | unchanged; request is rejected | unchanged |

The request and an ordinary terminal observation serialize on the same Run row.
If completion commits first, the new request is rejected. If intent commits
first, the terminal outcome is accepted and cancellation becomes overtaken.
Equal request and observation timestamps are valid; row-lock order, not clock
precision, determines which operation established intent first.

Only a Controller observation backed by current cancellation intent may report
the canceled outcome, and it must use `CancelRequested`. Git supersession and
review rejection finish queued Runs with their own reasons and never set
operator cancellation intent.

## Reconciliation markers

`sync` is an optional recognized Action name. Each new Run freezes the Target's
desired relevance commit independently from its checkout commit. Explicitly selected
Artifact inputs inherit the producing Run's marker and must agree. Published
Target outputs supply data independently of that marker.

Assignment of the `sync` command or apply Job advances the Target's last-attempted
checkpoint. Successful completion advances its last-successful checkpoint.
A no-op `sync` advances both checkpoints when planning finishes. Failed,
canceled, and timed-out attempts remain factual attempts without replacing an
earlier success.

An active Target with `sync` is:

- `matched` when its last-successful marker equals the desired commit;
- `different` when both markers are known and differ;
- `unknown` when no trustworthy successful marker exists.

Archived Targets always report `unknown`. This comparison describes recorded
Runs only; it is not a claim of continuous infrastructure convergence.

## Reruns

Finished Runs support two explicit modes:

- An exact rerun copies the frozen execution snapshot, checkout commit, catalog
  revision, relevance marker, parameters, Placement, and retained inputs.
- A latest rerun resolves the same Target and Action against the active catalog,
  reapplies parameter values, and captures current Placement configuration and
  Target relevance.

Latest reruns resolve published Target outputs again. They reject explicitly selected Artifact inputs because those inputs pin the consumer to
the producing revision. Both modes create a new Run linked to its immediate
parent and derive source and actor from the new request.

## Git-trigger delivery

A named Action trigger uses `git: {}`, optional static parameters, and optional
`review: required`. The containing Target supplies required `watch` patterns.
Triggered Actions may consume published Target outputs and cannot require explicit Artifact selection. Catalog validation normalizes
static parameters with the ordinary Run rules.

After initial indexing, an accepted changed head atomically activates the
catalog, updates Targets, and creates durable deliveries for matching triggers.
By default Git triggers deliver once per matching accepted head. On a Target
with `queue: strict-fifo`, a trigger can set `git.delivery: per-commit` to
reserve one position per matching first-parent commit, even when several
commits arrive between refreshes.
Each delivery freezes revision, parameters, and review requirement.

Default Git deliveries use Target-scoped latest-wins coalescing. When desired
relevance advances or a Target is archived, older undispatched deliveries are
superseded and older queued Git Runs finish as canceled. Active Git Runs finish
normally. Manual, API, MCP, schedule, and Promotion Runs are never superseded.

Dispatch pins creation to the delivery revision and uses the delivery UUID as
the idempotency key. Run insertion locks current Target state and refuses work
whose commit is no longer desired for latest-wins deliveries. Per-commit
Runs inherit their delivery’s position and frozen revision. A pending
delivery, plan, apply review, or running apply holds the strict Target queue
until the delivery fails terminally or its Run finishes. Other Targets can
continue. [Ordered delivery](./plan-apply-runs.md#per-commit-delivery-and-target-fifo)

Delivery state is derived from the existing `run_id`, `superseded_at`,
`failed_at`, `failure_count`, and `next_attempt_at` fields; no persisted status
duplicates those facts. The terminal markers are mutually exclusive. Pending
eligibility is time-dependent: `next_attempt_at` is due at an inclusive
boundary.

| Current state | Authoritative fields | Guarded operation | Result |
| --- | --- | --- | --- |
| Pending, eligible | No terminal marker; `next_attempt_at <= now` | Link the matching Run | Run linked |
| Pending, eligible | No terminal marker; selected `failure_count` still matches | Record a retryable creation failure | Pending in retry backoff |
| Pending, eligible | No terminal marker; selected `failure_count` still matches | Record a permanent failure or exhaust the attempt limit | Terminally failed |
| Pending, eligible or in backoff | No terminal marker | Supersede for a newer desired commit | Superseded |
| Pending in retry backoff | No terminal marker; `next_attempt_at > now` | Time reaches `next_attempt_at` | Pending, eligible |
| Run linked | Matching `run_id` | Repeat the same linkage | Run linked, unchanged |

Creation failures retain bounded diagnostics, attempt count, and next due time.
Permanent frozen-definition failures terminate immediately. Operational
failures use bounded exponential backoff, isolating a failing delivery so later
eligible work continues in ordinary creation-time FIFO order. A failure update
compares the selected failure count and due time, so duplicate or concurrent
dispatchers record at most one transition for the attempt. Exhaustion produces
terminal failure history. Retrying a delivery may create its immutable Run; it
never retries the Run's infrastructure command.

## Target dependencies

A published input requires an available key or file. An explicit
`dependsOn: [{target: hosts, action: deploy}]` requires a successful upstream
Action even when there is no input. Starting a consumer never starts a producer.
Manual and scheduled requests bind the current publications at creation.
An unmet explicit ordering requirement fails creation.

A named `dependency` trigger can watch selected `inputs` and ordering
`targets`. A successful tracked Run, including a no-op, requests delivery when
any selected key or file appears or changes. Files compare SHA-256 digests.
Keys compare private fingerprints of their JSON values. `always: true`
requests delivery even for identical values. A selected ordering Target
triggers on each success of the specified Action. PR previews, failed Runs,
intermediate plans and repeated observations cannot propagate.

PostgreSQL records the delivery in the transaction publishing the output.
It pins the consumer's active catalog revision and records the first producer
Run as the cause. Further changes coalesce while that named delivery is
pending. A pending latest-wins Git delivery for the same Action with matching
parameters and sufficient review covers the work. Retiring or changing the
consumer Action supersedes its undispatched dependency deliveries.

Latest-wins Git and dependency deliveries wait before Run creation for
pending producers, missing outputs and unsuccessful upstream attempts.
Waiting extends through intermediate Actions with automatic propagation.
A later successful producer can release the wait. Waiting consumes no
execution capacity or creation retry attempts. Per-commit Git deliveries
keep their independent admission order.

The dispatcher rechecks readiness, freezes all available inputs together,
and links one Run using the delivery ID for idempotency. The source records
the cause. The snapshot records the actual producer Run for each value.
Further publications leave that snapshot unchanged. Delivery failures use
the same bounded retry policy and history as Git deliveries.

The Target dependencies endpoint lists direct upstream and downstream
relationships. It compares each current publication to the last successful
consumer and reports waiting, blocked, missing, outdated or current.
These facts are independent of Git reconciliation markers.

## Scheduled Action triggers

A named Action trigger may instead declare `schedule.cron` with optional static
parameters. Cron uses exactly five fields—minute, hour, day of month, month, and
day of week—and is always evaluated in UTC. Timezone configuration and
seconds-level schedules are not supported. Scheduled triggers cannot require review. Scheduled Actions may
have any intent and may consume published Target outputs. Explicit Artifact selection is unavailable. Static parameters use the
ordinary catalog parameter normalization and validation rules.

The Server keeps the next future occurrence for each active named schedule. On
startup and whenever a Target's active catalog revision changes, it calculates
only the next occurrence after the current time. It never replays missed
occurrences. Removing or changing a schedule changes only future evaluation and
does not mutate or cancel Runs already created.

At an occurrence, the scheduler asks the ordinary Run creation service to
resolve the currently active Target and catalog and freeze the normal immutable
snapshot. The Run source records the trigger name and scheduled UTC timestamp;
there is no human actor. A deterministic occurrence idempotency key and the Run
insert transaction prevent duplicate creation across repeated evaluation or a
Server restart near the occurrence.

If the previous Run from the same Target, Action, and named schedule is still
unfinished, including queued, the occurrence is skipped. Queued or active Runs
from other sources do not suppress creation; Target capacity may still keep the
new scheduled Run queued. A creation failure is logged with
bounded, non-sensitive context and is not retried. The next cron occurrence is
the next attempt. Scheduled triggers add no delivery API, distributed lease,
leader election, Kubernetes scheduling, notifications, or retention behavior.

## Optional Run review

Git triggers can request review before their first Job. A phased Action can
request review with `phases.apply.review: required`. After the plan output
is bound, apply stays queued until an operator approves it. The review states are
`not-required`, `pending`, `approved`, or `rejected`.

Approval records one immutable Principal-attributed decision and makes the
existing Run eligible for normal scheduling. It does not assign the Run.
Rejection records the decision and finishes the Run as canceled.
An optional normalized comment is part of the immutable decision.

Decisions are accepted only for queued pending Runs. Repeating the same decision
by the same Principal is idempotent; conflicting content or a decision after
another lifecycle transition is rejected. Supersession applies equally to
pending and approved-but-still-queued Git Runs. Exact and latest reruns are
new requests. A phased rerun starts with a fresh plan and uses the apply
review setting from its selected definition.

Repository-controlled review is a voluntary operational guard. A repository
maintainer can remove it, so it is not a Server-owned security policy,
separation-of-duties boundary, or source-wide enforcement mechanism.


## GitHub pull request previews

Product API contract 9 includes the `pull-request` Run source.
A signed GitHub App webhook wakes the Server. Startup and a two-minute scan
reconcile eligible open PRs into registered GitHub repositories' tracked branches,
including events missed during downtime. The Server verifies the base repository,
author association, and same-repository head with its installation credentials.
Git fetches the base and head objects into a temporary bare repository and compares
paths against their merge base. Both paths of a rename participate in matching.

The accepted base catalog supplies each matched Target's preview Action, Runtime,
Placement, Gates, credentials and static parameters. The Controller checks out
the PR head. The Run records both SHAs, the catalog revision, PR number, trigger
and delivery ID. A base awaiting repository refresh delays admission. PRs leave
tracked-branch relevance and reconciliation history untouched. Pull request
triggers require Actions without Artifact inputs. Their off-branch results
remain available on the preview Run and cannot replace published Target outputs.

PostgreSQL records the current matches. Run creation links its delivery in the
same transaction. A new head or base cancels older queued PR Runs and lets
active Runs finish. Closing the PR stops new admission. Ordinary Target
capacity, ordering and Gate checks apply. Creation retries transient failures
up to five times. Each accepted Run executes once under normal Controller
redelivery semantics.

The Server renders one comment for the current matches using durable Run state.
It edits after a change and retries failed publication with bounded backoff.
On a lost create response it finds the App's own marked comment before posting.
PRs that cease to match receive a final update. Earlier Runs retain their own
history, and their completion cannot replace a newer head's results.
