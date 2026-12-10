# Slipramp Contributor Instructions

Slipramp is a GitOps-driven infrastructure control plane for homelabs and small teams. Consult `docs/DESIGN.md` when changing architecture, domain semantics, or a governing decision. Consult `docs/ROADMAP.md` when landing or rescoping planned work. Update either document when a change would otherwise leave it inaccurate.

## Project Phase

Slipramp is in early, ongoing development with its core execution and Kargo Promotions capabilities implemented. Its contracts are not yet stable. When requested work requires changing a contract, prefer a clean breaking change over compatibility aliases, deprecated fields, dual code paths, migration shims, legacy API routes, or support for obsolete YAML and database shapes. Do not preserve backwards compatibility unless explicitly requested. Update all callers, fixtures, generated code, and documentation together. Contract instability does not justify unrelated changes to stable code.

## Change Scope and Stability

- Keep changes focused on the requested behavior. Do not refactor stable code solely for stylistic consistency or because another organization is arguably cleaner.
- For cleanup and refactoring work, first identify concrete problems and their evidence. Prefer no change when the benefit is subjective or marginal; an audit that produces no edits is valid.
- Prefer deleting, reusing, and collapsing mechanisms over adding abstractions. Add a new interface, helper layer, configuration option, or generalized mechanism only when current behavior requires it or when it reduces the total number of concepts.
- Limit cleanup to the changed feature and the smallest necessary adjacent surface. Avoid unrelated renames, file moves, formatting rewrites, and repository-wide consistency changes.

## Maintainer-Facing Prose

Do not include conversation, prompt, or iteration history in code comments, documentation, commit messages, pull request descriptions, or other maintainer-facing prose. Describe the resulting behavior, constraints, tradeoffs, and decisions directly. Preserve durable technical rationale when it helps future maintainers understand a non-obvious constraint.

## Core Model and Naming

Use the established names consistently:

- A `Repository` supplies versioned definitions.
- A `Target` is a named operational unit containing user-defined `Action`s. `sync` is optional.
- A `Runtime` defines the portable container environment and process conventions.
- A `Placement` is Server configuration selecting a cluster, namespace, service account, credentials, resources, and other Kubernetes settings. Do not call it an executor or execution profile.
- A `Cluster` is a Kubernetes execution destination represented by its in-cluster `Controller`.
- The `Slipramp Server` is the central deployable process. The `control plane` is the overall central subsystem, not a binary name.
- A `Run` is an immutable action execution. Record its `run source`; do not introduce invocation as a separate domain concept.
- An `Artifact` is durable run output, including logs and plans.
- A `catalog revision` is the immutable validated catalog produced from a Git commit.
- `repository refresh` means fetching and indexing Git. Reserve `sync` and target reconciliation for the optional target action.
- The `Harness` is an internal execution component and should not become a requirement for user tools or runtime images.

## Architecture Boundaries

- The Slipramp Server must not have a kubeconfig, Kubernetes client, or direct Kubernetes API access.
- Run one Controller replica in each execution cluster. It reaches out to the Server over a small authenticated HTTP API, manages local Jobs, and reports status and logs. Require HTTPS across untrusted networks; plaintext HTTP is valid only when a trusted encrypted network such as a tailnet already protects the transport.
- Keep Controller delivery at least once and idempotent through deterministic Run and Job identifiers. Do not add message brokers, leader election, bidirectional RPC, or distributed leases without an explicit design change.
- Treat multiple Kubernetes clusters as a first-class requirement. Never assume the Server and execution Jobs share a cluster.
- Jobs clone their exact Git commit directly from the repository. Never copy repository contents, source bundles, or Git source archives into S3.
- PostgreSQL is authoritative for product state and artifact metadata. S3-compatible storage is only for artifact contents, including streaming and completed logs. RustFS is the local implementation.
- The Slipramp Harness wraps the action process, forwards signals, preserves exit status, streams logs, and transfers declared artifacts without requiring tools to know about Slipramp.
- Inject credentials using conventions tools already understand: environment variables, files, mounted directories, Kubernetes Secret references, service accounts, or placement-defined pod mechanisms. Never persist secret values in PostgreSQL.
- Stream logs from day one and retain them through the same artifact ingestion path used for live viewing.
- Allow artifacts such as Terraform plans to be selected explicitly as inputs to later Runs and pin consumers to the producing Git commit and catalog revision.

## Product Behavior

- Safety policy is opt-in. Direct actions such as an unreviewed `terraform apply` must remain valid when that is the operator's chosen workflow.
- Preview and plan flows are optional capabilities, not mandatory approval gates.
- Do not assume every Target has a `sync` Action.
- Manual and API Run creation are supported. Named Git triggers may start actions with static, validated parameters from newly accepted heads whose changed paths match the target's `watch` patterns. Git-triggered actions may consume published Target outputs and cannot require explicit artifact selection. Scheduled actions use the same input rules. Webhook triggers remain later work.
- Default Git triggers use Target-scoped latest-wins coalescing. When an affected Target's desired commit advances, supersede older undispatched deliveries and finish older queued Git Runs as canceled; never cancel active Git Runs or supersede manual and API Runs. Preserve ordinary FIFO scheduling among eligible Runs.
- A Git trigger may opt into per-commit delivery on a strict FIFO Target. Admit matching first-parent commits in branch order using each commit’s catalog. Preserve admission order across delivery backoff, plan, review, and apply.
- Git-trigger delivery attempts use durable bounded backoff and terminal failure history; isolate failing deliveries so later eligible work proceeds. Run creation and delivery linkage commit atomically. Delivery retries never retry the resulting infrastructure command.
- Never interpret removing a Target as infrastructure destruction.
- Serialize active Runs for the same Target by default and do not retry infrastructure commands implicitly.

## API Contract

- OpenAPI is the source of truth for every Slipramp Server HTTP endpoint used by the web application or Controllers.
- Keep `api/openapi.yaml` small and split paths and schemas into a handful of domain-sized files. Group related operations and models; do not create one huge file or one file per endpoint or schema.
- Generate Go request/response types, Server interfaces, and the controller client, plus TypeScript types and the frontend client, from the same bundled contract.
- Never edit generated files by hand. Change the OpenAPI sources and regenerate all targets with the repository command.
- Pin generator versions, validate and bundle the specification in CI, and fail CI when generated output is stale.
- Standard requests use the generated frontend client. A small handwritten SSE transport may handle live-log reconnection while using generated event payload types.

## Web Layout

- Keep cards and card-like surfaces at a single level. Give the outer container the border, background, and shadow. Group its contents with headings, spacing, or dividers.

## Web URL State

- Treat the URL as the source of truth for user-visible page state that should survive refresh, browser navigation, bookmarking, or sharing. This includes filters, search queries, pagination, sorting, tabs and views, selected domain items, and route-level dialogs.
- Validate URL state at the route boundary, omit default values from canonical URLs, preserve unrelated parameters, and reset dependent state such as pagination when its filters change. Use repeated parameters for multi-value selections.
- Replace browser history for high-frequency or corrective changes such as typing, toggles, and invalid-value normalization. Push history for meaningful navigation such as changing views, selecting domain items, and opening dialogs so Back restores the prior UI.
- Keep only ephemeral interaction state client-local, including unfinished form input, menu and popover visibility, live-stream pause state, animation state, scroll position, and incremental rendering batches. Persist durable user preferences locally when they are not part of a shareable page view.
- Do not re-run route loaders for search-parameter changes that only affect client-side presentation. Add proportionate tests for URL parsing, canonicalization, and state transitions.

## Technology and Quality

- Use the Go module path `github.com/slipramp/slipramp` and the latest stable Go release selected by the project.
- Use React Router v8 in Framework/SSR mode, TypeScript, and Mantine UI v9 for the web application.
- Use PostgreSQL directly for durable state and S3-compatible storage for artifact contents.
- Format and lint Go through golangci-lint v2 (`golangci-lint fmt` and `golangci-lint run`).
- Keep Go code spacious and readable rather than dense. Treat 120 columns as a practical upper bound, but keep declarations and expressions on one line when they fit comfortably. Prefer focused functions, named intermediate values, and distinct chunks of logic over compressed expressions or large functions that mash unrelated work together.
- Keep structured log calls compact: put each key/value pair on one line, and attach stable fields such as `component` to the component logger with `logger.With`.
- Use strict TypeScript, Oxlint, and Oxfmt. Do not add ESLint, Prettier, or Stylelint.
- Pin tool and dependency versions. Treat warnings as failures.
- Keep generated output reproducible and include proportionate unit and integration tests with changes.
- When adding a persisted report kind or other constrained value, include the forward database migration and integration coverage that writes the new value.
- Prefer explicit argument arrays over an implicit shell. Shell behavior must be requested explicitly by the definition.

## Go Package Layout

- Organize packages that will accumulate many product capabilities by feature or domain, not by appending every operation to the package's main file.
- Keep component-named files such as `handler.go`, `postgres.go`, and `server.go` focused on shared construction, dependencies, and lifecycle. Put feature types and behavior in focused files such as `controllers.go`, `clusters.go`, `repositories.go`, and `runs.go`.
- Keep a feature's narrow interfaces, domain types, and methods together when that makes the ownership clear. Split them further only when the feature itself becomes large.
- Mirror the production grouping in test filenames and keep SQL queries grouped by the same domain names.
- Give cross-feature helpers a specific purpose-revealing name; do not create catch-all files such as `utils.go` or `helpers.go`.

## Brand and mascot source assets

Canonical Slipramp brand and mascot source artwork, prompts, prototypes, and export masters live in the sibling `../slipramp-assets` repository, normally checked out at `~/Workspace/slipramp-assets`. Do not recreate a top-level `assets/` directory here. This repository tracks only production outputs required to build and distribute Slipramp.

Read `../slipramp-assets/AGENTS.md` before changing source artwork. If that workspace is unavailable, do not regenerate or replace source artwork without maintainer direction. Normal builds, tests, and releases must not depend on the sibling checkout.

Production artwork is licensed under CC BY-SA 4.0 as listed in `LICENSE-ARTWORK.md`; the remaining repository content is Apache-2.0. Preserve the artwork attribution and share-alike terms, keep the covered-path list current, and follow `TRADEMARKS.md` when naming or branding derivatives.
