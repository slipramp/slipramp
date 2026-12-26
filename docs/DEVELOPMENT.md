# Slipramp Development

Run the commands in this guide from the repository root.

## Prerequisites

Go 1.27.2, Git, Node.js 22.23.4 or newer, and [Task](https://taskfile.dev/) are
required. Docker is required for the local PostgreSQL, RustFS, Keycloak,
Prometheus, and Grafana services.
Canonical source artwork is maintained in the sibling `slipramp-assets`
repository, normally checked out beside this repository.
ImageMagick and the libwebp command-line tools are required only when packaging
new mascot source sheets or regenerating the optimized native iOS mascot pack.
Development tool and package versions are pinned by `Taskfile.yml`, `go.mod`,
`package.json`, and `pnpm-lock.yaml`; `task deps` installs the pinned Go tools
and pnpm release into the ignored repository cache.

## Local workflow

The local stack includes a Keycloak realm and Server configuration for the
`kcloud-ops` repository and the development Controllers in `homelab` and
`prod-sjc1`. Run the Server and web process in separate terminals.

```console
task deps
task local:server
task web:dev
```

The web development server listens on all interfaces. To use the local UI from
another device on the same Tailscale network, set the Mac's MagicDNS hostname
or Tailscale IPv4 address for each process, running them in separate terminals:

```console
SLIPRAMP_LOCAL_HOST=macbook.example-tailnet.ts.net task local:server
SLIPRAMP_LOCAL_HOST=macbook.example-tailnet.ts.net task web:dev
```

Then open `http://macbook.example-tailnet.ts.net:5173` on the other device.
Specify only the hostname or IPv4 address, without a scheme or port. This also
publishes the development Keycloak port on all host interfaces and configures
its issuer and browser callback for the selected address. Keep the local stack
on trusted networks because it uses development credentials and unencrypted
HTTP.

Other useful entry points include:

```console
task ios:test
task ios:build
task mascot:dev
task mascot:build
task mascot:generate
task mascot:check
task mascot:deploy
task site:dev
task site:build
task site:deploy
task generate
task charts:check
task charts:package CHART_VERSION=<version>
task release VERSION=<version>
task check
task integration
task acceptance:kind
task acceptance:kargo
go run ./cmd/slipramp-harness command argument
```

`task acceptance:kind` also builds the pinned `ansible-tools` Runtime and a
separate disposable SSH managed host. Its Ansible scenario covers strict host
verification, preview and apply, failure and unreachable outcomes,
cancellation, structured report retention, secret redaction, serialization,
and the direct non-report path. The generated client and host keys exist only
for that disposable cluster.

## Public sites, user guide, and mascot

The authenticated application exposes `/mascot` for reviewing the production
catalog at supported UI sizes. `task mascot:dev` runs the independent public
gallery locally; its pose pages use `/poses/:pose` and contain no product API
or control-plane connection.

The `mascot.slipramp.com` custom domain is attached to the `slipramp-mascot`
Worker once in Cloudflare. Routine `mascot:deploy` and CI deployments update the
Worker and its static assets without rewriting that zone binding.

The public landing page and privacy policy use the same static deployment model.
The `slipramp.com` custom domain is attached to the `slipramp-site` Worker once
in Cloudflare, and routine `site:deploy` and CI deployments update its assets
without rewriting that zone binding. Cloudflare provides the site's hosting-level
traffic analytics; no other analytics service, advertising network, forms, or
accounts are part of the site. Website data is separate from self-hosted
Slipramp installations. Slipramp does not currently include product analytics;
if product analytics are added, they will exclude repository contents,
credentials or secrets, catalog definitions, run inputs or outputs, logs, and
artifacts. Cloudflare Network Error Logging may also collect browser reports
about failures reaching the site.

The public user guide is an independent Astro Starlight site authored in
`docs-site`. `task docs:dev` runs its authoring server, `task docs:build` checks
and builds it, and `task docs:deploy` publishes its static output to the
`slipramp-docs` Worker. Attach `docs.slipramp.com` to that Worker once in
Cloudflare; routine deployments update its assets without rewriting the zone
binding.

## Local identity and observability

Open `http://localhost:5173` and sign in with
`admin@slipramp.local` / `slipramp`. These credentials and the static OIDC
client secret are only for local development. Keycloak runs in development mode
and imports the versioned `slipramp-local` realm when its container is created.
The realm also enables the experimental Keycloak resource-indicator feature and
permits consented dynamic registration of loopback public clients for local MCP
OAuth testing. Its optional scopes for reads, Run writes, Promotion decisions,
Gate management, and Gate overrides add the exact `http://localhost:8080/mcp`
audience to access tokens. The versioned `basic`
client scope supplies the `sub` claim that maps those tokens to the enrolled
Slipramp Principal.
Prometheus is available at `http://localhost:9090`, and the provisioned
Slipramp Server dashboard is available anonymously at
`http://localhost:3000/d/slipramp-server/slipramp-server`. Grafana's local
administrator credentials are `slipramp` / `slipramp-development`.

## Private development integrations

Register the private operational repositories with:

- `kcloud-ops`: clone URL `https://github.com/ianunruh/kcloud-ops`, branch
  `main`, refresh credential `kcloud-ops`, and checkout credential
  `kcloud-ops`;
- `universe`: clone URL `https://gitlab.kcloud.io/watchivy/universe.git`,
  branch `main`, refresh credential `universe`, and no checkout credential.

The local refresh credentials rewrite the HTTPS URLs to SSH and use the
developer's existing SSH agent or default key and `known_hosts`. Confirm that
`ssh -T git@github.com` and `ssh -T git@gitlab.kcloud.io` can authenticate
before registering the repositories. The Kargo integration allows both
repositories because the `kargo-ivy` project promotes `universe`; its review
preparation still runs from the `kcloud-ops` catalog.

Use enrollment token `slipramp-local-homelab-enrollment-token` for the
`homelab` development Controller and `slipramp-local-prod-sjc1-enrollment-token`
for `prod-sjc1`. Each Controller owns `slipramp-dev-runs` in its cluster and
maps checkout credential `kcloud-ops` to Secret `kcloud-ops-git`. Bootstrap the
execution Secrets and private GHCR pull credential in that namespace.

[Local Placements](../deploy/local/placements.yaml) mirror `server.placements`
in `kcloud-ops/k8s/slipramp/base/values.yaml` with `slipramp-dev-runs` as the
Job namespace. Single-node upgrades use `homelab-infrastructure` or
`prod-infrastructure`. The maintenance Placements require amd64 nodes and
expose only `ops-ci` and the cluster's known-hosts credential.

| Kubernetes Actions | Homelab Placement | Production Placement |
| --- | --- | --- |
| `preview-cluster`, `upgrade-control-planes` | `homelab-on-compute` | `prod-on-compute` |
| `upgrade-compute` | `homelab-on-control-planes` | `prod-on-control-planes` |

Kargo promotion preparation runs on `prod-infrastructure`, the only Placement
that exposes `kargo-argocd`. Configure the `prod-sjc1` Controller's Stage
observer and the Kargo PromotionTask to use the `main` integration. The
observer watches `kargo-core`, `kargo-devops`, `kargo-network`, `kargo-platform`,
`kargo-play`, `kargo-sandbox`, `kargo-security`, `kargo-storage`, and `kargo-virt`.
After signing in, create an operator service account and API key with
`slipramp:promotions:submit` for the PromotionTask; there is intentionally no
bootstrap API key in source control.

### Prometheus on the SJC1 devbox

`task local:server` uses the [port-forward configuration](../deploy/local/gate-sources.yaml)
for homelab and production. On `devbox-sjc1`, the systemd Server can use
[cluster-internal Prometheus services](../deploy/local/gate-sources-devbox.yaml)
for Gates and Health. The VM's Istio sidecar routes homelab queries across
the mesh. Browser links open the HTTPS viewers. Both configurations keep
`local-prom` on the local Compose stack.

Set `SLIPRAMP_GATE_SOURCES_FILE=/etc/slipramp-dev/gate-sources.yaml` in
`/etc/slipramp-dev/server.env`. Install the configuration and restart the
Server after each change.

```sh
sudo install -o root -g codex -m 0640 deploy/local/gate-sources-devbox.yaml /etc/slipramp-dev/gate-sources.yaml
sudo systemctl restart slipramp-dev-server.service
```

## Local services and generated code

The controller is exercised through unit tests locally and runs with a
Kubernetes service account in a cluster.

`task local:up` starts PostgreSQL, RustFS, Keycloak, Prometheus, and Grafana
without starting the Server. `task integration` intentionally starts only
PostgreSQL, RustFS, and Keycloak, so the monitoring images are not part of CI.
`task local:down` stops the stack while retaining its named volumes. Database
migrations live in `internal/store/migrations`, queries live in
`internal/store/queries`, and `task generate` refreshes both sqlc output and the
OpenAPI-generated clients.
`task local:server` rebuilds and gracefully restarts the Server after server
source, Go module, or local Placement changes.
Rapid file changes are coalesced, and a failed rebuild leaves the last good
Server binary available. While the repository and database contracts are still
pre-stable, schema baselines may be rewritten instead of migrated compatibly;
recreate the local PostgreSQL volume after such a change.

## Local Health acceptance

The [demo catalog](../deploy/local/health/.slipramp/catalog.yaml) uses the
`local-prom` entry from [local sources](../deploy/local/gate-sources.yaml).
It defines a Target with an `inspect` Action and no `sync`. Validate the
fixture with both local configuration files.

```console
go run ./cmd/slipramp catalog validate --strict --placements deploy/local/placements.yaml --gate-sources deploy/local/gate-sources.yaml deploy/local/health
```

To exercise the UI, put the fixture's `.slipramp` directory at the root of
a test Git repository, register it as `health-demo` in the local stack and
refresh it. Open **Targets → server → Health**. Prometheus supplies the
Server scrape result and resident memory. A synthetic 8% error rate exceeds
the critical threshold even when the Server is up. The Prometheus link opens
the selected expression. The Grafana link opens the local Server dashboard
for the same time window. Monitoring works without dispatching any Runs.

To share the definition with an observed test Stage, include `health-demo` in
the test integration's Repository allowlist. Use the exact registered clone
URL in the [Stage metadata](./CONFIGURATION.md#kargo-stage-metadata).

```yaml
metadata:
  annotations:
    slipramp.com/promotion-repository-url: https://example.com/health-demo.git
    slipramp.com/health: server-health
```

A Stage with native status `Healthy` should still show a critical workload
verdict. Completed Runs appear only on the Target. Terminal Kargo outcomes
appear only on the Stage.

For an automated check with no Git host, Controller or Kargo installation,
start the local dependencies and run the live Prometheus test. The test uses
constant PromQL vectors, a temporary PostgreSQL database and an in-process
proxy to simulate an outage for one waiting Gate. It leaves the Prometheus
service running normally.

```sh
task local:up
TEST_DATABASE_URL='postgres://slipramp:slipramp-development@127.0.0.1:5432/slipramp?sslmode=disable' \
TEST_PROMETHEUS_URL=http://127.0.0.1:9090 \
go test -race -count=1 ./internal/store -run '^TestHealthPrometheusIntegration$'
```

### Troubleshooting Health

| Symptom | What to check |
| --- | --- |
| Health is absent | Check the active Target's `spec.health` or Stage's `slipramp.com/health` annotation. |
| Unresolved Stage | Check the latest Controller snapshot, observation age, integration allowlist and exact clone URL. A single active Repository must match. |
| Unavailable source | Check the source name and type in the Server's Gate source file. After restoring the source, restart the Server. |
| Pending, failed or stale reading | Check the last evaluation time, source connectivity, TLS and the query's result count. A query must return one finite sample. Polling retries automatically with backoff. |
| Current reading but missing history | Use the Prometheus viewer to check retention and series cardinality across the whole range. Try the one-hour window. Missing evaluation steps leave gaps. Refresh retries the history request. |
| Missing viewer link | Check `publicUrl` and the exact Repository and Health names in `grafanaDashboards`. Both links are optional. |

Compare instant and range failures with the [Health operation metrics](./METRICS.md#slipramp-operation-metrics).
