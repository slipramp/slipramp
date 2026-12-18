# Plan and apply Runs

Manual, API, dependency, and per-commit Git Runs support plan and apply phases.

A Terraform stack that deploys every matching commit needs to plan each commit
against the state left by its predecessor. If commits A and B land together,
the desired order is A's plan, optional review, and apply, followed by B's
plan. An operator sees one `sync` Run per commit, with the plan, decision, apply
result, and logs available under the same Run ID.

Default Git triggers coalesce queued work as Target relevance advances.
A per-commit trigger reserves a place for each matching commit. The Target's
strict queue holds that place through both phases and any intervening review.
[Runs and scheduling](./runs.md)

## Catalog contract

An Action can declare a single `command` or a fixed `plan` and `apply` pair
under `phases`. The two phases share the Action's parameters, Runtime,
Placement, and checkout commit. The plan alone receives the Action’s
published Target inputs. Each Job clones its own working tree. A
`fromPlan` binding names an output declared by the
plan phase of the same Run. Catalog validation rejects missing or ambiguous
bindings. These inputs are resolved by the Server during execution, so a Git
trigger still supplies only static parameters and requires no caller-selected
Artifact. Single-command Actions and independently runnable preview and apply
Actions remain available.

Manual and API Runs use the [phased Action definition](./catalog.md#action-resolution-and-parameters).
The following Git example also uses the Target queue and Git delivery policies.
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
            report:
              path: /slipramp/artifacts/plan.json
              mediaType: application/vnd.slipramp.terraform-plan+json
              sensitive: true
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
it releases any required apply Job to ordinary assignment checks.
The example uses the [RustFS stack wrapper](../../examples/infrastructure-ops/terraform/environments/rustfs/slipramp.sh).

## Run and Job state

The Run is the public identity and the unit of Target ordering. It freezes the
Action, commit, catalog revision, Target relevance marker, parameters, Runtime,
and Placement. It owns the aggregate outcome, source, review, and cancellation.
Each Job has an internal execution record with its own ID, phase, assignment
and observation timestamps, Job UID, observed image identities, exit status,
and diagnostics. A single-command Action has one execution. A phased Action
has one plan execution and at most one apply execution. A unique
constraint on the Run and execution kind makes the handoff idempotent.

Reuse the queued, assigned, preparing, running, and finished transitions for
individual executions. The Run API exposes the current Job kind in `executionKind`
and its lifecycle position in `phase`. Between Jobs, `apply` is `queued` and
review and scheduling state explain a wait for approval, a Gate, or capacity.
Product API contract 8 supports selecting the execution log by Artifact ID.
Cluster and Placement capacity count assigned, preparing, and running executions. A Run waiting between Jobs retains its Target position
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
   completion, lock the Run, honor cancellation, and verify each required
   output is sealed and belongs to this plan execution. A failed plan or
   missing required output fails the Run. A [no-op](#no-op-plans) finishes
   the Run successfully. Otherwise, record the plan result and queue apply
   with its bound Artifact IDs and digests in the same transaction.
   Duplicate terminal reports reuse the committed transition.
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
   as assignment. Plan has preview intent for release checks. Apply uses the
   Action's reconcile or operation intent. The apply Job clones the same commit and the
   Harness mounts the bound Artifact at the declared input path. For Terraform,
   the Runtime and repository commands must reproduce compatible tool and
   provider versions and the working directory expected by the saved plan.
   For `sync`, record the attempt at apply assignment and success at apply
   completion. Apply's terminal result finishes the Run.

Artifacts remain owned by the Run and record the producing execution. Scope
transfer credentials, output names, and log cursors to the execution so each
Job can access its declared inputs and outputs. Keep the saved plan available
until the Run finishes. Run detail shows the plan log during review and lets
operators open either execution's retained log after apply starts. Structured
plan reports produced by the repository are also available on the Run.
[Logs and Artifacts](./artifacts.md)

Cancellation while waiting ends the Run and prevents apply assignment. During
an active Job, the queue position is held until the Controller reports a
terminal result. Serialize cancellation, review, and handoff on the Run row.
An explicit rerun creates a new Run with a fresh plan and review when required.
Infrastructure commands receive no automatic retries.

### No-op plans

Declare the JSON representation of each saved Terraform or OpenTofu plan
as a sensitive [plan report](./catalog.md#action-resolution-and-parameters).
When every declared plan report is sealed and confirms no changes, the Server
finishes the Run as `succeeded` with reason `PlanNoChanges`. It keeps the plan
log and Artifacts, skips review and apply, and releases the Target slot.
For `sync`, this transition records both the attempt and the success.

Empty plans and plans containing only unchanged resources and outputs qualify.
Output-only changes, moves, imports, pending actions, and incomplete, errored
or explicitly applyable plans keep the ordinary apply flow. Without an
`applyable` flag, reported drift can require a state refresh and prevents
skipping apply. A missing report or a plan phase without any recognized
plan report also keeps the ordinary flow.

## Per-commit delivery and Target FIFO

### Admit Git work in branch order

Initial indexing establishes a baseline. Each subsequent refresh walks the
tracked branch's first-parent commits after the last accepted head, oldest
first. Each commit's catalog supplies the Target, watch patterns, trigger,
and static parameters. A merge contributes its combined changes relative to
its first parent. Changes that a later commit reverts still count.

Refresh saves the matching catalog revisions and ordered deliveries in the
same transaction that advances the accepted head. Delivery identity includes
the Repository, Target, Action, trigger, and commit, so repeated refreshes
cannot enqueue a duplicate. The Run uses the matching commit as its relevance
marker. Admitted work survives later changes to the trigger or removal of its
Target, including a Target that exists for only one intermediate commit.

An invalid intermediate catalog produces a refresh-history rejection with
its SHA and diagnostic. Refresh skips that commit and continues evaluating
later commits. An invalid tip keeps the previous baseline. If ordered delivery
is enabled and the previous baseline falls outside the new first-parent
history, refresh records the failure and waits. An administrator can restore
the original history or confirm the new head with
`POST /api/v1/repositories/{repositoryId}/refresh-attempts?rebaselineAt=<full-sha>`. This accepts
the validated head without admitting the skipped range. Pending ordered work
keeps its position. [Repository refresh](./catalog.md#refresh-and-activation)

### Enforce ordering through assignment

PostgreSQL allocates a durable order within each strict-FIFO Target. Git deliveries take a
position when refresh admits them. Manual, API, and other Runs take a position
at creation. Run creation and delivery linkage commit together, transferring
the delivery's position to its Run. This orders Git work by the branch and
keeps a delivery retry from changing its place in the queue.

The scheduler identifies each strict Target's oldest unfinished entry before
filtering for review, Gates, Controller Cluster, or capacity. An undispatched
delivery in backoff and a Run waiting on approval both block later work for
that Target. An exhausted delivery leaves terminal failure history and releases
its position. A terminal Run also releases the head. Other Targets remain
eligible while a strict Target waits. If the queue policy changes, work already
in progress can finish, and outstanding strict entries retain their positions.

Assignment rechecks the head under the Target lock. Queue explanations identify
the blocking delivery or Run. This applies across all Clusters and
Placements used by the Target.

## Acceptance

1. **Manual and API phased Runs.** A plan Job uploads its declared outputs.
   The Server binds each apply input to a sealed Artifact from that plan,
   retains the Target slot, and checks optional review and Gates before
   assigning apply. Each execution has its own Controller identity and log.
2. **Ordered Git delivery.** A Target takes work in admission order through
   repository refresh, Run creation, and Controller assignment.

The acceptance case lands matching commits A and B between refreshes, then
holds A in review. B's plan can start only after A's apply finishes. Additional
coverage should verify approval with a newly closed apply Gate, rejected or
canceled Runs, missing plan Artifacts, duplicate observations after restart,
and delivery backoff that preserves order while other Targets continue.
