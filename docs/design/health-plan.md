# Target and Stage health implementation plan

**Status** — Proposed. Start with [1A](#1a-share-prometheus-access). Each
section in the implementation sequence is a separate unit of work. Check off
completed items, record unresolved decisions beside the relevant step, and
update the [roadmap](../ROADMAP.md) as each phase lands. Move implemented
contracts into the [design documents](../DESIGN.md).

## Operator experience

An operator opens a production Stage after a successful Promotion. Kargo
reports the Stage as ready. A separate metrics summary shows elevated latency,
the measured value, and when it was observed. The operator opens **Health**,
sees the latency rise near the Promotion marker, and follows the marker to the
exact Freight and review. A link opens the same query in Prometheus for deeper
investigation.

A Target gets the same experience with markers for its Runs. A database
Target might show replication lag and connection utilization. A storage
Target might show capacity and disk errors. Neither needs a `sync` Action,
Kargo, or a particular Runtime.

Keep these facts independent throughout the API and UI.

| Question | Authority |
| --- | --- |
| Did the Action or Promotion succeed? | Run or Kargo Promotion history |
| Which commit did the Target last reconcile? | Target reconciliation checkpoints |
| What does Kargo report about the Stage? | Controller Stage observation |
| How is the workload behaving? | Repository-defined Health metrics |
| May this work be released? | Explicit release policy, including Gates |

Health is opt-in. An attachment alone never affects scheduling, Promotion
eligibility, review, Kargo health counts, or a completed outcome. Leave
time-series retention, arbitrary dashboard construction, trace exploration,
log search, and alert routing to dedicated tools.

## Proposed catalog contract

Define a named `Health` resource in the Repository's `.slipramp` catalog.
One definition describes one workload or environment. A Target and a Stage
that observe the same workload can share it. Use separate definitions for
staging and production so the queries select the intended environment
explicitly. The example assumes two Prometheus recording rules.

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

Reference one optional name in a Target's spec.

```yaml
spec:
  health: api-production
```

Attach it to a Kargo Stage using the existing Repository mapping.

```yaml
metadata:
  annotations:
    slipramp.com/promotion-repository-url: https://github.com/example/ops.git
    slipramp.com/health: api-production
```

- Resolve references against the active catalog of the owning Repository.
  A Target may omit `spec.health`. If present, it must name a Health resource
  in the same catalog. A Stage is external to the catalog. To resolve its
  Health annotation, its Repository URL must match exactly one active
  Repository allowed by its integration. An unresolved attachment makes
  metrics unavailable and leaves native Stage operations intact.
- Use stable metric names and preserve declaration order. Require one finite
  value per instant query. Start with `number`, `ratio`, `seconds`, and `bytes`.
  Compare raw values before display conversion. A ratio of `0.01` displays
  as 1%. Allow metrics without thresholds for context such as traffic volume.
- Each optional threshold uses exactly one strict `above` or `below` bound.
  When both are set, require the same direction and a more extreme critical
  bound. Evaluate critical first. A metric without thresholds contributes
  no severity.

## Observation and trust boundaries

Reuse the named Prometheus entries in
[Gate source configuration](../CONFIGURATION.md#gate-sources). Operators
configure the endpoint, credentials, TLS, cadence, timeout, concurrency, and
optional public viewer once. Keep the existing source file for the first
phase. Webhook sources cannot supply Health metrics.

| Consumer | When it queries | What it retains |
| --- | --- | --- |
| Health summary | Periodically while an active attachment exists, even with no viewers | Latest observation per metric in PostgreSQL |
| Health chart | On demand for an authorized subject and bounded time range | Series remain in Prometheus |
| Release Gate | While unreleased work needs evaluation | Current Gate observation and immutable release evidence |

Share the Prometheus client and per-source request limits. Keep the existing
[Gate coordinator](../../internal/gate/evaluation.go) responsible for Gate
demand, freshness, and evidence. Health polling and chart traffic must leave
room for release checks, including when the concurrency limit is one. Avoid
introducing a general monitoring provider framework.

The Server resolves the subject, attachment, and query. Product clients may
select a named metric and time range. They cannot supply PromQL, an endpoint,
or a credential. Apply [product read authorization](./identity.md#api-keys-and-permissions)
to summaries, charts, markers, and links. Keep these reads separate from the
public Server health endpoint. The Controller only reports Stage metadata
over its existing outbound API. The Server has no Kubernetes access.

Document the trust granted to Repository authors and viewers. A catalog
query can expose numeric data available to the configured Prometheus
credential. Use a source scoped to data suitable for those readers. Bound
request cost and response size. Exclude credentials, private URLs, raw
responses, and series labels from product results and diagnostics. Only
construct external links from operator-configured public destinations.

### Current state

Record the definition digest, Repository and catalog provenance, metric
name, evaluation time, validity deadline, and either a finite value or a
bounded diagnostic. Distinguish an absent attachment, a first observation
pending, a failed query, and an expired observation. Start with the Gate
freshness convention of three source intervals. This measures query freshness.
Workloads that need scrape freshness should express it in their queries.

Show the worst fresh threshold breach and flag missing or stale metrics
alongside it. With no known breach, show healthy if every metric with a
threshold is fresh and unknown if any of those metrics lack a fresh value.
A definition with no thresholds shows values without an overall verdict.
Never turn a gap into a zero or infer recovery from it.

## Implementation sequence

### Phase 1 — Embedded health

#### 1A. Share Prometheus access

- [ ] Start in [the Prometheus evaluator](../../internal/gate/prometheus.go)
      and [source configuration](../../internal/gate/sources.go). Extract the
      request and single-value parsing code needed by both consumers. Leave
      comparison, policy digests, overrides, and evidence in `internal/gate`.
- [ ] Add a bounded range query returning a single ordered series. Cap the
      window, points, response bytes, and duration. Preserve gaps and reject
      unexpected cardinality. Keep range parsing separate from instant checks.
- [ ] Test authentication, timeout, malformed and oversized responses,
      empty and multiple series, non-finite samples, gaps, and cancellation
      with a local HTTP fixture. Run `go test -race ./internal/gate` and tests
      for the extracted client.

**Done when** existing Gate inputs still produce identical outcomes and
evidence, and a range query can be tested independently of a release.

#### 1B. Catalog and attachments

- [ ] Extend `internal/catalog`, `internal/catalogschema`, CLI validation and
      explanation, and catalog snapshot persistence. Include Health in
      canonical snapshot identity. Add a forward migration and regenerate
      queries and schema. Test identical snapshots and Health-only edits.
- [ ] Validate names, references, metric count, query length, units, finite
      thresholds, and ordering. Deployment validation checks the configured
      source type without contacting Prometheus. Include example catalogs.
- [ ] Extend the OpenAPI Stage observation and
      [Controller normalization](../../internal/controller/kargo/stages.go).
      Carry the optional reference separately from native `healthStatus`.
      Test invalid annotations, missing or ambiguous mappings, catalog changes,
      and Stage archival. Keep a bad Health reference local to that attachment.

**Done when** a Target and Stage can resolve the same definition, identically
named Health resources in different Repositories stay isolated, and
installations without Health retain their current behavior.

#### 1C. Background observations and summaries

- [ ] Derive demand from active attachments. Reconcile on startup and after
      catalog or Stage changes. Deduplicate identical source and query work
      per interval while retaining each definition's own thresholds and
      provenance. Stop after the last attachment disappears.
- [ ] Enforce the shared source budget with priority for waiting Gate checks.
      Bound retries with jitter and backoff. Isolate failing sources. Test
      concurrent charts, polling, and Gate evaluation at low concurrency.
- [ ] Persist current observations with a forward migration and generated
      SQL. Prevent late responses from replacing newer results or appearing
      under a changed definition. Re-evaluate after Server restart and
      surface removed sources, stale Stage mappings, and recovery explicitly.
- [ ] Add authenticated summary reads for Targets and Stages through OpenAPI.
      Serve summaries from PostgreSQL. Test freshness with a controlled clock,
      authorization, restart, and attachment changes against PostgreSQL.

**Done when** monitoring continues with no viewers or waiting releases, a
Prometheus outage leaves ordinary product reads usable, and fresh critical
metrics remain visible alongside unavailable ones.

#### 1D. Charts and change markers

- [ ] Add bounded history reads for the attached metrics. Resolve marker
      history by durable Target or Stage ID even when metrics are shared.
      Return timestamp, event type, outcome, and a link to the Run or
      Promotion. Label completion times accurately. A successful Promotion
      alone cannot establish when a workload began serving traffic.
- [ ] Show a compact summary on Target Overview and Stage detail. Add a
      shared Health view at `/targets/:targetId/health` and
      `/promotion-stages/:stageId?view=health`. Include values, units,
      thresholds, observation age, sparklines, charts, and accessible text
      equivalents. Hide unconfigured sections. Keep native Kargo status
      visibly separate from measured health.
- [ ] Fetch series only for the visible Health view. Validate the range and
      selected metric in the URL, omit defaults, preserve unrelated state,
      and test Back, refresh, and invalid URLs. Keep the summary usable when
      history fails. Support the configured Prometheus viewer first. Add a
      Grafana link when a dashboard mapping is configured.
- [ ] Add local fixtures, bounded operational metrics, troubleshooting,
      configuration examples, and catalog documentation. Test a Target
      without `sync`, a Stage with conflicting native and measured health,
      missing history, and recovery after an outage.

**Done when** an operator can move from a symptom to the relevant Run or
Promotion and the underlying query without leaving the normal detail workflow.

### Phase 2 — Change analysis

- [ ] **Before and after.** Compare equal windows around a selected marker.
      State the anchor, aggregation, coverage, and units. Handle a zero
      baseline, missing samples, overlapping changes, and definition changes.
      Identify charts evaluated with today's query over historical data.
      Report correlation without attributing a regression to a change.
- [ ] **Promotion review.** Show source Stage metrics for the exact candidate
      Freight and origin. The [Stage inventory](./kargo.md) retains the latest
      snapshot. Establish observed Freight intervals before claiming a
      historical association. Split intervals on identity changes or stale
      observations. Show unknown for gaps or ambiguous candidates. Keep
      Kargo verification and soak evidence separate.
- [ ] **Dependencies.** Show linked upstream Target summaries on existing
      dependency edges. A declared ordering or output relationship alone
      cannot establish a runtime outage or its cause.
- [ ] **Inbox.** Define persistence and recovery windows for workload
      degradation. Track a stable episode across retries and restarts.
      Follow [Inbox acknowledgement semantics](./notifications.md#operational-inbox).
      Deduplicate shared attachments, preserve acknowledgement through data
      gaps, and assign a new occurrence after recovery and recurrence.
      Keep monitoring backend outages separate from workload incidents.

**Done when** comparison and review fixtures cover missing and conflicting
evidence, and a persistent incident appears once, clears on observed recovery,
and can recur independently.

### Phase 3 — Optional health-based release policy

- [ ] Let an explicitly attached repository Gate reference a Health name
      and metric with its own release condition. Resolve the effective query
      and source into the Gate digest. Verify that changes invalidate stale
      observations and overrides. A display threshold alone never blocks work.
- [ ] Evaluate through the [release Gate path](./gates.md) with fresh evidence
      and the existing atomic assignment and Promotion release checks. Cover
      sustained conditions, missing data, concurrent edits, and overrides.
      Freeze the resolved definition and evidence used for release.
- [ ] Offer an opt-in post-release observation window for regression checks.
      Define the baseline, minimum coverage, and handling of intervening
      changes. Report findings separately from the immutable execution
      result. Exclude automatic rollback, cancellation, and command retries.

**Done when** health affects release only through an explicit Gate, a chart
or cached summary cannot authorize work, and post-release findings preserve
history.

## Verification across phases

Use focused tests for each step. Change OpenAPI sources first and run
`task generate` for affected contracts, catalog schema, and SQL. Include
generated Go, TypeScript, and Swift outputs with their sources. Run
`task check` and `task integration` for each completed phase. Exercise a
shared Target and Stage against a real Prometheus fixture as part of Phase 1
acceptance, including a source outage while a Gate is waiting.
