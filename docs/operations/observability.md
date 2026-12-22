# Observability

The server exposes Prometheus metrics at `/metrics` on its own port, `METRICS_PORT` (default `9101`), apart from the API port. Point Prometheus at the pod, not the ingress. With the Helm chart, set `podMonitor.enabled: true` to have Prometheus Operator scrape it; otherwise add a target:

```yaml
scrape_configs:
  - job_name: argo-watcher
    static_configs:
      - targets: ["argo-watcher.example.com:9101"]
```

## Metrics

Fourteen metrics, all defined in [`internal/prometheus/metrics.go`](https://github.com/shini4i/argo-watcher/blob/main/internal/prometheus/metrics.go), plus the standard Go runtime ones (`go_*`, `process_*`).

| Metric | Type | Labels | Description |
|---|---|---|---|
| `failed_deployment` | gauge | `app` | Failed deployments of a confirmed application since its last success; reset to 0 on success. Includes deployments aborted because Argo CD became unreachable mid-rollout. |
| `deployments_total` | counter | `app`, `result` | Deployments of a confirmed application by the terminal status they reached (`deployed`, `failed`, `aborted`, `app not found`, `cancelled`). Counted once, when the deployment ends. All five series appear at `0` as soon as Argo CD confirms the application, so a first deployment registers as an increase — see the note below. |
| `accepted_deployments` | counter | | Deployments accepted, counted at submission — before Argo CD is asked anything. |
| `unconfirmed_deployment_failures` | counter | | Deployments that failed before Argo CD confirmed the application: a missing or misspelled name, Argo CD unreachable, or a resumed task whose window had already elapsed. |
| `in_progress_tasks` | gauge | | Tasks between submission and a terminal state. |
| `argocd_unavailable` | gauge | | `1` while the Argo CD API is unreachable. |
| `state_unavailable` | gauge | | `1` while the state backend (database) is unreachable. |
| `deployment_duration_seconds` | histogram | `app` | End-to-end time of a **successful** deployment, from the start of monitoring to `deployed`. Failures are excluded: their duration is just the timeout. |
| `argocd_refresh_duration_seconds` | histogram | `app` | Argo CD application refresh requests. Recorded only when the status check asks for a refresh, and — for a deployment's first request — only when it succeeded. |
| `gitops_writeback_duration_seconds` | histogram | `app` | Time the write-back held the per-repo lock: clone, commit, push, retries and backoff. |
| `gitops_lock_wait_duration_seconds` | histogram | `app` | Time spent waiting for that lock. High values mean write-backs are queued behind each other. |
| `gitops_batch_size` | histogram | | Applications coalesced into one batch flush. Only with `GIT_BATCH_WRITEBACK`; clustered at `1` means no contention to collapse. |
| `gitops_writeback_skipped_unvalidated` | counter | `app` | Deployments of a `argo-watcher/managed` application whose task carried no valid credential, so the tag was never committed. Any non-zero value is a misconfiguration. |
| `unauthenticated_reads` | counter | `path`, `app` | Reads served without a credential on the endpoints left open while OIDC is enabled (currently `GET /api/v1/tasks/{id}`). |

!!! note "Why some deployments are counted without an `app` label"
    `POST /api/v1/tasks` accepts a task without a credential, and the application name is free text — so nothing may become a label value until Argo CD has answered for that application. A deployment is therefore counted twice on its way through: once in `accepted_deployments` at submission, and once in `deployments_total{app,result}` when it ends. The gap between the two is mostly deployments naming an application Argo CD never confirmed — read it as an upper bound, since deployments still in flight, one superseded before its first check, or one whose replica died before it widen the gap as well. `unconfirmed_deployment_failures` counts the failures on that side of the confirmation. `unauthenticated_reads` labels a read `app="unknown"` until Argo CD has confirmed the task's application, and when the read did not resolve to a task.

    The same openness means anyone who can reach the endpoint and knows a managed application's name can raise `gitops_writeback_skipped_unvalidated`. Treat a rise as "investigate", not automatically "our pipeline regressed".

!!! note "Why `deployments_total` starts at zero"
    `increase()`, `rate()` and `delta()` measure the change between samples inside their
    window. A counter series that first appears already holding `1` has no change to
    measure, so a deployment that is an application's only one in the window would be
    invisible to every range-scoped panel and alert — and a one-off failure would be
    missing from a success rate while a retried one was not. Argo CD confirming an
    application therefore creates all five of its `result` series at `0`, before the
    rollout it is about to record. Two consequences: a `deployments_total` series can
    exist for an application that has not finished a deployment yet, and the zeros only
    help once they have been scraped. A deployment that reaches a terminal state inside a
    single scrape interval — one in `argo-watcher/fire-and-forget` mode, or one whose app
    is already in the desired state on the first poll — can still land its first outcome
    on a zero Prometheus never saw, and an application's first deployment after a restart
    is subject to the same race.

## Idle applications

Every metric with an `app` label keeps a series per application for as long as the process runs. One-off applications, such as per-merge-request review environments, would otherwise be exported forever. So once an application has recorded no metric for `METRICS_APP_IDLE_TTL` (default `24h`), every series labelled with its name is deleted. A check runs every `METRICS_APP_EXPIRY_INTERVAL` (default `1h`). An application with a rollout in flight is never expired, however long that rollout waits. Metrics without an `app` label are never expired. Set `METRICS_APP_IDLE_TTL=0` to keep every series.

Prometheus keeps the history it already scraped. What changes:

- An application that deploys again after expiry starts new series. `rate()` and `increase()` read this as a counter reset.
- A non-zero `failed_deployment` disappears with the rest, so an alert on it resolves once the application has been idle for the window. Keep the window longer than the time you expect someone to act on that alert.
- Each replica tracks activity on its own, like the metrics themselves.

!!! note "Aggregate the gauges across replicas"
    `failed_deployment` and `in_progress_tasks` count what one process saw. Each
    deployment is monitored by a single replica, so a failing application reads as
    healthy on every replica that did not handle it, and the backlog on any one pod
    is only its own share. Aggregate before alerting — `max by (app)` for the former,
    `sum` for the latter, as the examples below do. The aggregation is harmless on a
    single replica. See [High Availability](high-availability.md#known-limits).

The cached reachability behind `argocd_unavailable` and `state_unavailable` is also readable at `GET /api/v1/reachability`, which returns `{"available":bool,"reason":"argocd"|"database"|"both"}` (`reason` omitted when available). The Web UI's banner uses `reason` to name what is down.

## Suggested alerts

Thresholds are starting points; tune them.

```yaml
groups:
  - name: argo-watcher
    rules:
      - alert: ArgoWatcherCDUnreachable
        expr: argocd_unavailable == 1
        for: 5m
        labels:
          severity: critical
        annotations:
          summary: Argo Watcher cannot reach the Argo CD API
          description: No task will progress until connectivity is restored.

      - alert: ArgoWatcherStateUnreachable
        expr: state_unavailable == 1
        for: 5m
        labels:
          severity: critical
        annotations:
          summary: Argo Watcher cannot reach its state backend
          description: |
            Pods are unready and, with STATE_TYPE=postgres, deploy requests are
            rejected as locked because the lock state cannot be read.

      - alert: ArgoWatcherFailingDeployments
        expr: max by (app) (failed_deployment) > 3
        for: 10m
        labels:
          severity: warning
        annotations:
          summary: "{{ $labels.app }} has failed {{ $value }} times in a row"
          description: Check the most recent task in the Web UI for the failure reason.

      - alert: ArgoWatcherUnconfirmedDeployments
        expr: increase(unconfirmed_deployment_failures[1h]) > 0
        for: 10m
        labels:
          severity: warning
        annotations:
          summary: Deployments are failing before Argo CD confirms the application
          description: |
            The app name resolves to no Argo CD application (a typo, or a renamed
            app a pipeline still deploys), Argo CD stayed unreachable for the
            deployment's whole rollout window, or a deployment was picked up from
            a dead replica after its window had elapsed. The counter names no app
            by design — the failed tasks in the Web UI do.

      - alert: ArgoWatcherTaskBacklog
        expr: sum(in_progress_tasks) > 50
        for: 15m
        labels:
          severity: warning
        annotations:
          summary: Task backlog growing on argo-watcher
          description: Check Argo CD sync performance and DEPLOYMENT_TIMEOUT.

      - alert: ArgoWatcherSlowRefresh
        expr: histogram_quantile(0.95, sum by (app, le) (rate(argocd_refresh_duration_seconds_bucket[10m]))) > 30
        for: 15m
        labels:
          severity: warning
        annotations:
          summary: "{{ $labels.app }} Argo CD refresh is slow"
          description: |
            A refresh that never settles (an app with a constantly-reconciling
            CronJob, for example) stalls the deployment check. Set TASK_REFRESH
            (or ARGO_REFRESH_APP) to false for such applications.

      - alert: ArgoWatcherSlowGitWriteback
        expr: histogram_quantile(0.95, sum by (app, le) (rate(gitops_writeback_duration_seconds_bucket[10m]))) > 60
        for: 15m
        labels:
          severity: warning
        annotations:
          summary: "{{ $labels.app }} git write-back is slow"
          description: |
            Points to push contention or a repository with a very large working
            tree (history depth is not a factor — the clone is shallow and a fetch
            downloads only new commits).
            Compare gitops_lock_wait_duration_seconds for the same app.

      - alert: ArgoWatcherWritebackSkipped
        expr: increase(gitops_writeback_skipped_unvalidated[1h]) > 0
        for: 5m
        labels:
          severity: warning
        annotations:
          summary: "{{ $labels.app }} deploys without git write-back"
          description: |
            The application is annotated for write-back but its deployments carry
            no valid credential, so the tag is never committed. Check that the
            pipeline sets ARGO_WATCHER_DEPLOY_TOKEN or BEARER_TOKEN, and that
            nothing redirects the client to a different host.
```

## Example dashboard

A ready-made Grafana dashboard lives at [`monitoring/grafana/dashboards/argo-watcher.json`](https://github.com/shini4i/argo-watcher/blob/main/monitoring/grafana/dashboards/argo-watcher.json). Its **Overview** row covers availability, in-progress tasks, the success rate, deployment counts, failing apps and unconfirmed failures — all scoped to the selected time range, so the tiles cannot contradict each other — plus a breakdown of how those deployments ended and a **Clients Without Auth** table listing the applications whose pipelines still poll without a credential (see [Tracking the read-auth migration](#tracking-the-read-auth-migration)). The **Per-Application Breakdown** row is driven by an `Application` template variable and shows that app's deployment counts, failures, and the refresh / write-back / lock-wait / end-to-end durations as p50, p95 and p99 over the whole range. `gitops_batch_size`, `state_unavailable` and `accepted_deployments` have no panel yet.

Import it through **Dashboards → New → Import** — a **Data source** picker at the top of the dashboard selects which Prometheus to query, so no datasource UID has to match. Or run it next to the dev server:

```bash
docker compose --profile monitoring up
```

That starts Prometheus (scraping the dev `backend`) and Grafana with the datasource and dashboard provisioned, at <http://localhost:3001> — anonymous admin, no login. Drive a few deployments through the client to fill the panels.

![Argo Watcher Grafana dashboard](https://raw.githubusercontent.com/shini4i/assets/main/src/argo-watcher/grafana-dashboard.png)

The **Git Write-back Duration** and **Git Lock Wait Duration** panels only fill for applications using write-back (`argo-watcher/managed`); they stay empty for status-only deployments.

### Useful queries

```promql
sum(in_progress_tasks)                          # live workload
topk(5, max by (app) (failed_deployment))       # which apps need attention
sum by (result) (increase(deployments_total[1h]))   # outcome breakdown
sum by (app) (increase(deployments_total[1h]))      # deployment frequency per app

# Success rate over the window. Cancelled deployments are excluded from the
# denominator: superseding one deployment with another is routine, not a failure.
sum(increase(deployments_total{result="deployed"}[1h]))
  / sum(increase(deployments_total{result!="cancelled"}[1h]))

# Upper bound on submissions that never reached an Argo CD application — typos and
# renamed apps, plus deployments still in flight, superseded before the first check,
# or left behind by a replica that died.
sum(increase(accepted_deployments[1h])) - sum(increase(deployments_total[1h]))
```

## Tracking the read-auth migration

With [OIDC](../guides/oidc.md) enabled the browser-facing reads require a credential, but `GET /api/v1/tasks/{id}` stays open by default: the client polls it throughout every deployment, and a client too old to send a credential there would fail every deployment it drives. `unauthenticated_reads` measures how much of the fleet is still in that state:

```promql
# Unauthenticated reads per application over the last day. The first arm counts
# series created inside the window, which increase() alone reports as zero. It
# applies only when the job was scraped successfully at the window's start, and
# never to a target whose own scrape failed there; without that, every such
# series would look new and count its whole lifetime.
round(sum by (app) (
  (((max_over_time(unauthenticated_reads[1d]) unless unauthenticated_reads offset 1d)
      and on(job) count by (job) (up offset 1d == 1))
    unless on(job, instance) (up offset 1d == 0))
  or increase(unauthenticated_reads[1d])
)) > 0
```

Each application named is a pipeline running such a client; group by `path` for the endpoint breakdown. A read labelled `unknown` came from a task whose application Argo CD has not confirmed yet, or from an id that matched no task. When the query stays empty across a full deployment cycle for every project, nothing depends on the exemption and you can close it with `OIDC_REQUIRE_TASK_READ_AUTH=true` — see [Closing the task lookup](../guides/oidc.md#closing-the-task-lookup). The example dashboard's **Clients Without Auth** table shows the same list for the selected time range.

The query joins `unauthenticated_reads` to Prometheus's `up` series on `job` and `instance`, so both must carry the same labels. When Prometheus holds less history than the window, when the `job` labels differ, or when a series's own target was down at the window's start, only `increase()` counts for it: an application whose first unauthenticated read falls inside the window then shows one read fewer, and one with a single read is not listed. When only the `instance` labels differ, a replica that was down at the window's start counts its whole lifetime instead.

Two caveats: the counter records that a credential was *present*, not that it was valid, and once the endpoint is closed the counter stops moving and its series disappears from `/metrics` after the next restart — which matters if you alert on it with `absent()`.

Nothing is logged per read; the endpoint is polled continuously during a deployment, so a line per read would bury everything else.
