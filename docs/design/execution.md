# Controller execution

This document defines the outbound Controller protocol, Kubernetes ownership,
Job materialization, Harness behavior, credential injection, cancellation, and
recovery contracts.

## Controller identity and delivery

A Controller has one stable Cluster name, a cluster-scoped enrollment
credential, and a separate Controller-owned bearer credential. Enrollment
registers the bearer digest and the Controller's current build version.
Repeating the same enrollment is idempotent and refreshes the reported build;
credential replacement is rejected. Subsequent requests derive Cluster
identity from that credential. Authenticated traffic updates last contact
without a separate heartbeat protocol. The latest reported Controller build is
part of the Cluster product view.

Delivery uses a small versioned HTTP API and is at least once. Long polls return
Run assignment, Placement preflight, Run or Promotion cancellation, or Kargo
creation and reconciliation. Deterministic resource identity makes repeated commands safe without a
broker, bidirectional RPC, distributed lease, or leader election.

The Server checks cancellation first. Within a Cluster it alternates between
eligible Run and Promotion cancellations and gives other eligible work one
turn after each cancellation delivery.
Placement preflights precede ordinary work. Within ordinary work, the scheduler
rotates per Cluster across Kargo creation, Kargo reconciliation, and Run
assignment so an always-ready source cannot starve the others.

The Server remains authoritative for scheduling and capacity. The Controller
also bounds concurrent new Run workers as local defense in depth. Recovered Jobs
are always observed even when they exceed a newly lowered local worker limit.
Duplicate assignments reuse the existing worker; repeated cancellations
coalesce.

Retryable transport and Server failures leave durable Server work eligible for
redelivery. Invalid requests, conflicts, identity mismatches, and unusable
durable log state stop the affected worker while retaining its Kubernetes
resources for diagnosis. Credential rejection or malformed polling responses
stop the Controller rather than silently discarding work.

## Namespace and object ownership

Every execution namespace is exclusively owned by one Controller and one
Slipramp control plane. A Controller may own several configured namespaces and
rejects assignments outside them. It scans each owned namespace before polling
after restart.

Duplicate active Controllers, reused Cluster names, and shared namespaces are
configuration errors, not failover mechanisms. Another installation may reuse a
namespace only after the previous installation's Jobs are removed.

Every Job operation verifies namespace, deterministic name, Run and Cluster
labels, and admitted Job UID. Once a worker pins the UID, it never adopts a
replacement. Pod observation, log access, cancellation, and deletion also
require matching labels and an owner reference to that exact Job. Mismatches
retain resources for diagnosis.

## Job contract

The assignment includes `executionId` for the Job and `runId` for the owning Run.
The Controller uses the execution ID for the Job name, cancellation, and the
observation and log endpoints under `/controller/v1/executions/{executionId}`.
The Harness transfers Artifacts under `/execution/v1/executions/{executionId}`.
A phased Job also carries its execution UUID in
`slipramp.com/execution-id` and its public Run UUID in `slipramp.com/run-id`.
When upgrading from the Run-scoped endpoints, let active Jobs finish before
deploying the Server, Controllers, and Harness together.

Each execution uses a deterministically named Job with:

- stable Run and Cluster labels;
- `restartPolicy: Never` and `backoffLimit: 0`;
- an execution deadline;
- a pinned Harness installer image;
- a pinned checkout image with Git, shell, and SSH support that runs the mounted
  Harness executable;
- an Action container from the resolved Runtime;
- private volumes for checkout, credentials, and declared Artifact transfer;
- optional operator-defined Action volumes and mounts from the resolved
  Placement.

The checkout container clones the exact commit into a Pod-local volume. The
Action container mounts it at the Runtime working directory, or `/workspace`,
and starts from the Target's repository-relative path through the injected
Harness.

Placement policy owns service account, resources, security context, node
selection, and permitted pod extensions. Extensions cannot replace
Slipramp-owned containers, init containers, restart policy, service account,
node selector, or deadline. Placement Action volumes use Kubernetes Volume and
VolumeMount contracts, are frozen into the Run snapshot, and mount only into
the Action container. Repository catalog resources cannot add or override
them.

The Controller records the first Kubernetes `status.imageID` observed for the
Harness, checkout, and Action roles. A conflicting later identity is rejected.
Observed image identity records what Kubernetes executed; it does not impose a
digest-only image policy.

While preparing, the Controller reports one actionable Pod scheduling,
container startup, or init failure on the execution. Normal startup has no
diagnostic. The Controller uses fixed summaries and extracts only resource
names and key names from recognized missing Secret errors. It never needs
to read Secret contents. A fresh Preparing observation replaces or clears
the diagnostic, and Running clears it. If the deadline removes the Pod
before the Action starts, the last unresolved issue remains visible
alongside the terminal Job result.

## Harness contract

The Harness:

1. downloads the bound Artifact files and selected JSON values from Target outputs;
2. starts the Action command as an explicit argument array;
3. connects the child process to standard streams;
4. forwards termination signals and enforces the cancellation grace period;
5. preserves the child exit status;
6. uploads declared output Artifacts.

The Harness checks cancellation before starting the Action, including after
downloading input Artifacts, and skips execution when cancellation is already
requested.

The execution-scoped transfer credential is removed from the child environment.
Artifact transfer failure makes an otherwise successful execution fail and
never hides a nonzero child exit code. Output uploads retry transient transport
failures and retryable Server responses with bounded exponential backoff; they
never rerun the Action command. Runtime images and tools require no Slipramp
libraries or protocol support.

Repository scripts may optionally write a declared generic step-report Artifact
for structured outcomes and elapsed durations. This uses the ordinary output
Artifact upload after the process exits and does not require a Harness library
or incremental execution protocol.

## Optional tool adapters

Tool-specific Runtime images and commands remain optional conventions layered
on the generic Action contract. Slipramp publishes a versioned `ansible-tools`
base image with pinned Ansible Core, Ansible Runner, Python, OpenSSH client
tools, and the `slipramp-ansible` report helper. Operators may derive from it to
add pinned collections and dependencies, or use an unrelated image and invoke
`ansible-playbook`, `ansible`, Runner, a task runner, or another noninteractive
entrypoint directly. Inventories, playbooks, roles, connection plugins, and
dependency installation remain repository and Runtime concerns.

`slipramp-ansible` runs Ansible Runner locally without nested container
isolation. Preview mode adds Ansible's `--check --diff`; apply mode does not.
The helper keeps ordinary Ansible output on the Run log, forwards termination
signals, preserves Runner's exit status, and packages available events into the
declared report after success, failure, unreachable hosts, or cancellation. A
packaging failure overrides only an otherwise successful command. The helper
is not part of the Harness or Controller, and Jobs retain `backoffLimit: 0`, so
Slipramp never retries a playbook implicitly.

## Credential injection

Execution credentials are resolved in three layers:

1. A Placement exposes logical sources backed by cluster-local Kubernetes
   Secrets, service accounts, or workload identity.
2. A Runtime declares logical requirements and environment, `envFrom`, file, or
   directory injection conventions.
3. A Target binds Runtime requirements to Placement sources; Actions may extend
   inherited bindings.

Jobs reference Kubernetes Secrets directly. Values never pass through product
state. Environment names and mount paths cannot collide. Placement pod
extensions may use admission-injected workload identity. Operator-owned Action
volumes and mounts provide explicit projected tokens, CSI volumes, persistent
volumes, and other cluster-native filesystem mechanisms without exposing them
to checkout or Harness containers.

Git checkout uses its own mapping from logical credential names to local Secrets
with conventional Git configuration, SSH private key, and known-hosts entries.
These credentials are mounted only for checkout.

The Ansible reference Runtime uses Ansible Core's managed SSH-agent support to
consume a private key from a Secret-backed environment variable while running
as a non-root user. It mounts `known_hosts` separately and configures OpenSSH to
require that trusted file. This is a tested convention, not product policy;
owner-only key files, external agents, certificates, workload identity, and
alternate connection plugins remain valid Runtime choices.

## Placement inventory

The Server exposes its validated effective Placement configuration as a
sanitized product view. It includes Cluster, namespace, effective service
account, timeout and resource defaults, logical credential source names,
configuration checksum, Controller reachability, last contact, and active
Target usage by resolved Action Placement.

The inventory excludes Secret references, Secret values, node selectors, and
arbitrary pod-template content. It reports Server configuration plus Controller
observation; it does not contact Kubernetes or claim that referenced cluster
objects exist.

## Placement preflight

An operator may explicitly start an active preflight for a connected
Placement. A preflight is a durable product record, not a Run: it does not
resolve a catalog, clone Git, invoke an Action, stream a Run log, or consume Run
scheduling capacity. Only one preflight may be active for a Placement at a
time. The request snapshots the effective Placement configuration and the
requesting Principal; a later configuration reload does not change that probe.
The Server retains the ten newest completed preflights for each Placement and
prunes older records in the same transaction that accepts a terminal report.
Active preflights are never subject to history pruning.

The responsible Controller receives the preflight through its existing
outbound command poll. It creates a deterministic Job in the Placement
namespace using the Placement service account, pod-template policy, node
selector, and resource defaults. The harmless probe command runs in the pinned
checkout image, whose shell support is already part of the Controller contract.
The probe has a bounded active deadline and does not mount Placement credential
Secrets or use repository, Runtime, Harness, or Artifact access.

The Controller records the admitted Job UID, observes it to a terminal state,
and reports bounded warning Events as sanitized diagnostics. It deletes the Job
with a UID precondition and foreground propagation, then confirms deletion.
Probe outcome and cleanup outcome are distinct durable facts; inability to
clean up makes the overall preflight fail. Command redelivery and repeated
reports are idempotent. A Controller restart reuses a matching deterministic
Job, while an ambiguous delete-before-report may harmlessly execute the probe
again.

Creating a preflight while the Controller is unreachable is rejected rather
than leaving an indefinitely queued probe. A successful preflight establishes
only that Slipramp can launch, observe, and clean up this representative
Placement workload. It does not establish that a particular Action image, Git
credential, logical credential binding, Secret key, external network path, or
infrastructure command will work.

## Cancellation and recovery

Queued cancellation finishes in PostgreSQL without Controller work. Once a Job
exists, cancellation is delivered before new assignment. The Controller marks
intent for the checkout and Action containers; the Harness sends `SIGTERM` and
force-stops the child after its grace period.

The Harness records an internal cancellation acknowledgement in its Kubernetes
termination message when it observes the projected cancellation file. The
Controller reports `canceled` only when both the Pod intent annotation and this
acknowledgement are present. A process that reaches a terminal result before the
Harness observes intent retains its normal success, failure, or timeout outcome,
so the Server derives the operator request as overtaken. A signal handler may
exit gracefully with any child exit code after `SIGTERM`; the acknowledgement,
not a rewritten exit code, establishes cancellation completion.

For terminal Jobs, durable log closure and accepted terminal reporting precede
UID-checked Job deletion. Complete logs seal with size and digest. If the log
source disappears after a nonempty durable prefix, that prefix becomes an
explicitly incomplete failed log before terminal reporting and cleanup.

When Kubernetes has marked a Job with `FailureTarget`, a terminated Action
retains that failure or timeout outcome even if its signal handler exited
successfully. The pending failure does not finish an Action that is still
running.

Storage, reporting, or deletion failures retain the Job for recovery. Kubernetes
TTL cleanup is disabled because it could remove the only remaining log source
during an outage. All closure, reporting, and deletion steps are idempotent and
resume after Controller restart.
