# Plan and apply Runs

**Proposed design**

A Terraform stack that deploys every matching commit needs to plan each commit
against the state left by its predecessor. If commits A and B land together,
the desired order is A's plan, optional review, and apply, followed by B's
plan. An operator sees one `sync` Run per commit, with the plan, decision, apply
result, and logs available under the same Run ID.

The current scheduler assigns the oldest eligible Run. Independent plan and
apply Runs leave a gap in which B can plan before A applies. The current Git
trigger also delivers once per accepted head and supersedes older queued Git
work as Target relevance advances. Closing the plan-to-apply gap and retaining
every matching commit therefore require changes at both assignment and Git
delivery. [Runs and scheduling](./runs.md)

## Catalog contract

An Action can declare a single `command` or a fixed `plan` and `apply` pair
under `phases`. The two phases share the Action's parameters, Runtime,
Placement, and checkout. A `fromPlan` binding names an output declared by the
plan phase of the same Run. Catalog validation rejects missing or ambiguous
bindings. These inputs are resolved by the Server during execution, so a Git
trigger still supplies only static parameters and requires no caller-selected
Artifact. Single-command Actions and independently runnable preview and apply
Actions remain available.

The Target queue policy and Git delivery policy are separate.
`queue: strict-fifo` serializes all admitted work for the Target and requires an
effective `maximumActiveRuns` of one. `delivery: per-commit` opts a Git trigger
into delivery for each matching commit and requires strict FIFO on its Target.
Omitting both settings selects the existing eligible FIFO and latest-wins
behavior.

```yaml
apiVersion: slipramp.com/v1alpha1
kind: Target
metadata:
  name: rustfs-buckets
spec:
  path: terraform/environments/rustfs
  watch:
    - terraform/environments/rustfs/**
    - terraform/modules/rustfs-bucket/**
  runtime: terraform-rustfs
  placement: infrastructure-admin
  credentials:
    operations: operations
  maximumActiveRuns: 1
  queue: strict-fifo

  actions:
    sync:
      intent: reconcile
      triggers:
        - name: sync-on-change
          git:
            delivery: per-commit
      phases:
        plan:
          command: [./slipramp.sh, preview]
          artifacts:
            terraform-plan:
              path: /slipramp/artifacts/plan.tfplan
              mediaType: application/vnd.hashicorp.terraform.plan
              sensitive: true
        apply:
          review: required
          command: [./slipramp.sh, apply]
          inputs:
            plan:
              fromPlan: terraform-plan
              mountPath: /slipramp/inputs/plan.tfplan
```

The Repository selects the tracked branch. `apply.review` is optional. Omitting
it makes successful planning release apply to ordinary assignment checks.
The example uses the [RustFS stack wrapper](../../examples/infrastructure-ops/terraform/environments/rustfs/slipramp.sh).

## Run and Job state

The Run is the public identity and the unit of Target ordering. It freezes the
Action, commit, catalog revision, Target relevance marker, parameters, Runtime,
and Placement. It owns the aggregate outcome, source, review, and cancellation.
Each Job has an internal execution record with its own ID, phase, assignment
and observation timestamps, Job UID, observed image identities, exit status,
and diagnostics. A single-command Action has one execution. A phased Action
has one plan execution and, after plan succeeds, one apply execution. A unique
constraint on the Run and phase makes the handoff idempotent.

Reuse the queued, assigned, preparing, running, and finished transitions for
individual executions. The Run stays in progress between executions. Its
current phase, review, and scheduling reason explain a wait for approval, a
Gate, or capacity. Cluster and Placement capacity count assigned, preparing,
and running executions. A Run waiting between Jobs retains its Target position
while releasing those execution slots.

The existing Controller poll returns one runnable execution with its Run ID.
Use the execution ID for deterministic Job identity, worker recovery, log
offsets, cancellation commands, and observations. Redelivery returns the same
execution and a late observation for plan cannot update apply. The Controller
continues to manage its Cluster's Jobs, and PostgreSQL remains authoritative
for scheduling and handoff. [Controller execution](./execution.md)

## Plan, review, and apply

1. **Plan.** Create the Run and queue its plan execution in one transaction.
   The plan Job clones the frozen commit, streams logs, and uploads its
   declared outputs through the Harness. When the Controller reports successful
   completion, lock the Run, verify the required output is sealed and belongs
   to this plan execution, and record the plan result and apply execution in
   one transaction. Persist the bound Artifact ID and digest with apply. A
   failed plan or missing required output fails the Run. Duplicate terminal
   reports reuse the committed transition.
2. **Review.** If required by the Action, mark apply pending review in the
   handoff transaction and surface the Run in the Inbox with its plan evidence.
   Reuse existing Run review permissions, actor attribution, and the review
   endpoint. An approval binds to the stored Artifact and releases apply to
   the scheduler. A rejection finishes the Run and releases its queue position.
   Action-level review applies to manual and API Runs as well as triggered
   Runs. Existing trigger-level review still controls release before the first
   Job for single-command Actions. A phased Action uses `apply.review` for its
   review decision.
3. **Apply.** Recheck current global and Target mutation policy and attached
   Action Gates at assignment, with evidence recorded in the same transaction
   as assignment. Plan has preview intent for release checks. Apply has the
   Action's reconcile intent. The apply Job clones the same commit and the
   Harness mounts the bound Artifact at the declared input path. For Terraform,
   the Runtime and repository commands must reproduce compatible tool and
   provider versions and the working directory expected by the saved plan.
   For `sync`, record the attempt at apply assignment and success at apply
   completion. Apply's terminal result finishes the Run.

Artifacts remain owned by the Run and record the producing execution. Scope
transfer credentials, output names, and log cursors to the execution so each
Job can access its declared inputs and outputs. Keep the saved plan available
until the Run finishes. The Run detail shows plan and apply logs separately
and exposes any structured plan report already produced by the repository.
[Logs and Artifacts](./artifacts.md)

Cancellation while waiting ends the Run and prevents apply assignment. During
an active Job, the queue position is held until the Controller reports a
terminal result. Serialize cancellation, review, and handoff on the Run row.
An explicit rerun creates a new Run with a fresh plan and review when required.
Infrastructure commands receive no automatic retries.

## Per-commit delivery and Target FIFO

### Admit Git work in branch order

Repository refresh currently fetches a shallow head and validates its catalog.
Per-commit delivery needs the first-parent range since the previously processed
head, oldest first. Compare each commit with its first parent and evaluate
changed paths against the `watch` patterns and triggers in that commit's
catalog. A merge commit represents changes that landed on the tracked branch.
Initial indexing establishes a baseline. A history rewrite requires an explicit
rebaseline decision before ordered delivery resumes.

For each valid match, persist the exact catalog revision and a delivery with
its Target, trigger, static parameters, matching commit, and queue position.
Persist the processed range and its deliveries atomically with refresh state
and deduplicate by Repository, Target, Action, trigger, and commit. A later
head can advance Target relevance while an earlier delivery remains runnable.
Carry the delivery's own matching commit as the Run's relevance marker. Apply
latest-wins coalescing and desired-head rejection only to deliveries admitted
under that policy. [Repository refresh](./catalog.md#refresh-and-activation)

Before implementation, specify how refresh reports an invalid intermediate
catalog, how a Target or trigger introduced and removed within one refresh is
handled, and how operators resolve history rewrites. These cases affect the
durable refresh cursor and must have visible outcomes.

### Enforce ordering through assignment

Allocate a durable order within a strict-FIFO Target. Git deliveries take a
position when refresh admits them. Manual, API, and other Runs take a position
at creation. Run creation and delivery linkage commit together, transferring
the delivery's position to its Run. This orders Git work by the branch and
keeps a delivery retry from changing its place in the queue.

In the scheduler, identify each strict Target's oldest unfinished entry before
filtering for review, Gates, Controller Cluster, or capacity. An undispatched
delivery in backoff and a Run waiting on approval both block later work for
that Target. An exhausted delivery leaves terminal failure history and releases
its position. A terminal Run also releases the head. Other Targets remain
eligible while a strict Target waits.

Enforce head selection under the Target lock in the same transaction as
assignment. Use the same predicate for the queue explanation, including when
the blocking entry is a pending delivery. This applies across all Clusters and
Placements used by the Target.

## Implementation sequence and acceptance

1. **Phased Runs.** Add the execution records and migrate existing Job metadata
   into the single-execution shape. Wire catalog validation and Run creation,
   Controller polling and recovery, Artifact and log scoping, and apply review
   and Gate release. Update the OpenAPI sources and regenerate the clients and
   Server interfaces. Start with manual creation to verify the lifecycle
   independently of Git ordering.
2. **Ordered Git delivery.** Add first-parent refresh, durable admission order,
   the scheduler's Target-head predicate, and queue explanations. Exercise the
   feature through repository refresh and Controller assignment.

The acceptance case lands matching commits A and B between refreshes, then
holds A in review. B's plan can start only after A's apply finishes. Additional
coverage should verify approval with a newly closed apply Gate, rejected or
canceled Runs, missing plan Artifacts, duplicate observations after restart,
and delivery backoff that preserves order while other Targets continue.
