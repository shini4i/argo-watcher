# API Reference

The server exposes a REST API on its own port (default `8080`), with every endpoint under `/api/v1` except the probes, `/ws` and `/swagger`. Prometheus metrics are served on a separate port; see [Observability](../operations/observability.md).

## Conventions

- Request and response bodies are JSON.
- A submitted task returns `202 Accepted` with its id.
- Validation failures return `406 Not Acceptable` with an `error` field naming the problem.
- Request bodies are capped at 1 MiB; a larger one returns `413 Request Entity Too Large`.
- `GET /api/v1/tasks` returns at most 1000 tasks per request, which is also its default page size.
- `GET /api/v1/tasks` accepts `status` more than once, and returns the tasks in any of the named statuses. An unknown status returns `400 Bad Request`.
- Authentication failures return `401 Unauthorized`, and `503 Service Unavailable` when the credential could not be checked because the OIDC provider was unreachable.
- Server-side problems return `500 Internal Server Error`.
- `GET /api/v1/tasks` and `GET /api/v1/apps/summary` answer `200` with an `error` field and no results when the state backend could not be read. Check `error` before reading an empty list as "nothing deployed".

## Security headers

Every response, on every route, carries four browser-facing headers:

| Header | Value |
|---|---|
| `Content-Security-Policy` | see below |
| `X-Content-Type-Options` | `nosniff` |
| `X-Frame-Options` | `DENY` |
| `Referrer-Policy` | `strict-origin-when-cross-origin` |

The policy is strict where the Web UI allows it — `default-src 'self'`, `script-src 'self'`, `object-src 'none'`, `base-uri 'self'`, `form-action 'self'`, `frame-src 'none'`, `frame-ancestors 'none'` — and looser in four places that the application cannot design away:

- `style-src` allows `'unsafe-inline'`. The UI's styling engine and the Swagger page both inject stylesheets and style attributes, and a nonce cannot cover the attributes. It also allows `https://fonts.googleapis.com`, the stylesheet the UI loads its font from.
- `font-src` allows `https://fonts.gstatic.com`, the host that stylesheet serves the font files from.
- `img-src` allows any `https:` origin. An avatar comes from the OIDC `picture` claim or from Gravatar, so its host is not known in advance.
- `connect-src` allows any `https:` origin. A provider may serve its token and userinfo endpoints from hosts other than its issuer, and a policy that breaks sign-in is the worse trade.

One directive is filled in from the deployment. `connect-src` names `ws://` and `wss://` on the host the request was addressed to, because `'self'` does not resolve to a WebSocket scheme in every browser. It also names the origin of `OIDC_ISSUER_URL`, which an issuer on plain `http` depends on — nothing else in the policy matches it.

A proxy that adds a `Content-Security-Policy` of its own does not replace this one. The browser enforces both, so anything either policy forbids is blocked.

## Cross-origin requests

A request whose `Origin` header names anything other than the host it was addressed to is refused with `403 Forbidden` before any handler runs. This is deliberately not left to CORS: a `text/plain` `POST /api/v1/tasks` is a CORS *simple* request, so the browser sends it and the deployment would already have started by the time the browser decided whether the calling script may read the response.

Callers that are not browsers — the CLI client, argo-watcher-mcp, `curl` — send no `Origin` and are untouched by this. The Web UI is served by the same binary on the same origin, so it is untouched too. A browser application served from a different origin cannot use the API, and there is no allowlist to add it to: `DEV_ENVIRONMENT=true` admits the local frontend dev server and nothing else.

## Authentication

A credential does two things: it authorizes the [GitOps updater](../guides/gitops-updater.md)'s write-back, and — when [OIDC](../guides/oidc.md) is enabled — it is what lets you read the API at all. Any one of:

| Credential | How to send it |
|---|---|
| Application deploy token | `Authorization: <token>` (raw; `Bearer <token>` also accepted) |
| Deploy token | `ARGO_WATCHER_DEPLOY_TOKEN: <token>` |
| JWT | `Authorization: <token>` (raw; `Bearer <token>` also accepted) |
| OIDC session | `Oidc-Authorization: <access token>` |

An application deploy token and a JWT share the `Authorization` header. The server tells them apart by the `awt_` prefix an application deploy token always carries, so a client needs no configuration to send either.

### Reads

With OIDC **disabled** — the default — every endpoint is readable without a credential. [Network Exposure](../operations/network-exposure.md) lists what that means in practice, and what to put in front of the instance.

With OIDC **enabled**, the endpoints the Web UI consumes require one, group membership is not needed, and two stay open on purpose: `GET /api/v1/tasks/{id}` (guarded by the unguessable task id, and closable with `OIDC_REQUIRE_TASK_READ_AUTH`) and `GET /api/v1/config`, which the Web UI reads before it can hold a token. [Protected endpoints](../guides/oidc.md#protected-endpoints) has the full table.

### Submitting a task

`POST /api/v1/tasks` takes an **optional** credential:

- **With a valid credential** the task is authorized: the git write-back runs, and the task can supersede an in-flight deployment of the same images.
- **Without one** the task is still accepted (`202`) and monitored normally — the expected setup when image tags are committed elsewhere (Argo CD Image Updater, your pipeline). The write-back is skipped, and it cannot cancel a deployment that did present a credential. With [`MAX_ANONYMOUS_ROLLOUTS`](server-env.md#core) set, it is rejected `429` once that many uncredentialed deployments are in progress on the replica.
- **With an invalid or expired one** the request is rejected `401`.
- **With a credential scoped to other applications** the request is rejected `401`. An application deploy token, and a JWT carrying `allowed_apps` or `allowed_app_prefixes`, authorize only the applications they name or whose names start with one of their prefixes, unless their scope is the wildcard (`all_apps` for a deploy token, `"*"` in `allowed_apps`).

Because the endpoint is open, its payload is bounded: 1 to 50 images per task, an `app` that is a valid Kubernetes object name (lowercase letters, digits, `-` and `.`, at most 253 characters), no other name longer than 255 characters, and a `timeout` above 86400 seconds is clamped to it. That cap is what limits how long one request keeps the watcher polling Argo CD — a task still being monitored is not given up on by the staleness sweep.

An unauthorized task on an application that relies on the built-in updater fails in a way that does not name the credential: usually `Image "<name>" is not part of application "<app>"`, or a timeout when image validation is off. [Image tag is never committed](../operations/troubleshooting.md#image-tag-is-never-committed-write-back-skipped) explains how to confirm it.

### Managing the deploy lock

`POST` and `DELETE /api/v1/deploy-lock` are **registered only when OIDC is enabled**, and require a session in one of the `OIDC_PRIVILEGED_GROUPS`. With OIDC disabled they are not routes at all: the request falls through to the Web UI's catch-all and answers `200 OK` with an HTML body. Check the `Content-Type`, not the status code, to tell "not exposed" from a successful call.

`GET /api/v1/deploy-lock` needs no privileged group, but with OIDC enabled it needs a credential like every other read. It answers `true` or `false`, or `503` when the lock state cannot be read; deployments are rejected as locked until it can.

### Managing application deploy tokens

`GET`, `POST /api/v1/app-tokens` and `DELETE /api/v1/app-tokens/{id}` are **registered only when OIDC is enabled and `STATE_TYPE=postgres`**, and each requires a session in one of the `OIDC_PRIVILEGED_GROUPS` — listing tokens included, since the list names who holds a credential for which applications. As with the deploy lock, an unregistered route falls through to the Web UI's catch-all: check the `Content-Type`.

`POST` takes a scope of `apps` (a list of application names), `app_prefixes` (a list of name prefixes), or both; or `all_apps: true` (a wildcard) alone. Each prefix must end with `-` after at least one segment, so `"whatever-"` is accepted and `"whatever"` or `"-"` are refused. The two lists share the cap of 200 entries, and each entry is at most 253 characters. An optional `description` and `expires_in_days` round out the body. An entry in `apps` containing `*` is refused rather than read as a pattern. It answers `201` with the token's `secret` — the only time that value exists anywhere. `406` means the scope or the payload was refused.

`DELETE` revokes a token, effective on its next use. The row is kept, so who issued it and when it was withdrawn stay on record.

## Health and probe endpoints

Two unauthenticated endpoints report health. They answer different questions, and wiring the wrong one to a probe has consequences.

| Endpoint | Checks | Use as |
|---|---|---|
| `GET /livez` | Only that the process is still serving | Liveness probe |
| `GET /readyz` | Not shutting down, **and** the state backend answers | Readiness probe |

Both return `{"status":"up"}`, or `503` with `{"status":"down","reason":"..."}` — `shutting down` during a graceful shutdown, `state backend unreachable` when the database cannot be pinged. The database ping is capped at two seconds, so a database that accepts the connection but never answers still fails `/readyz` within the chart's default `readinessProbe.timeoutSeconds` of 3 rather than hanging the probe.

!!! warning "Never point a liveness probe at `/readyz`"
    A liveness failure restarts the container, and a restart cannot fix a database that is down. Probing the state backend for liveness turns a recoverable outage into a fleet-wide `CrashLoopBackoff` while every replica could still serve task history and the unreachable banner. That is why `/livez` checks no dependency.

A startup probe is unnecessary: the server binds its listener only after its configuration, Argo CD client and state backend are initialised, and exits rather than starting degraded.

**Argo CD reachability is deliberately absent from both probes.** An Argo CD outage degrades Argo Watcher — deployments are rejected fast and the Web UI shows a banner — but the server must keep serving precisely then. Alert on the `argocd_unavailable` metric or poll `GET /api/v1/reachability` instead.

### Readiness during shutdown

On `SIGTERM` the server fails `/readyz` immediately, then keeps serving normally for five seconds so the endpoint removal can propagate through kube-proxy and any ingress controller, and only then closes its listener and drains in-flight requests, WebSocket connections, and queued git write-backs. Without a readiness probe that window is wasted and traffic keeps arriving at a pod that has stopped accepting it. The whole sequence is bounded to fit the default 30-second `terminationGracePeriodSeconds`.

### Repository cache

Each replica keeps its own cache under `REPO_CACHE_PATH`. Both endpoints cover every running replica, whichever one serves the request. Like the deploy lock, they are **registered only when OIDC is enabled** and need a session in one of the `OIDC_PRIVILEGED_GROUPS`. The Web UI offers them in the drawer that opens from the logo.

`GET /api/v1/repo-cache` lists the running replicas:

```json
{
  "replicas": [
    {
      "name": "argo-watcher-0",
      "usage": {"total_bytes": 10737418240, "used_bytes": 524288000, "available_bytes": 10213130240, "repos": 3},
      "purge_pending": false,
      "last_purge": {"finished_at": "2026-01-01T12:00:00Z", "removed": 2, "failed": false}
    }
  ]
}
```

- `name` is the replica's hostname, which is the pod name on Kubernetes. Pass it as `?replica=` below.
- `usage` is refreshed every 5 seconds. The byte counts are those of the filesystem holding `REPO_CACHE_PATH`, or of its nearest existing parent before the first clone creates it. `available_bytes` leaves out the blocks reserved for root, which argo-watcher cannot write. `repos` counts the cached clones. `usage` is `null` when the replica cannot read the volume.
- `last_purge` is `null` until the replica has finished a purge. When `failed` is `true`, the reason is in that replica's log.
- A replica that shuts down leaves the list at once. One that crashes leaves it after 30 seconds.

`DELETE /api/v1/repo-cache` asks every running replica to delete its cached GitOps clones. Add `?replica=<name>` to purge only one.

- It answers `202` with `{"requested": N}`, the number of replicas asked. Each one picks the request up within 2 seconds, and `purge_pending` stays `true` until it is done. Asking again meanwhile does not queue a second purge.
- It answers `409` while a deployment that presented a valid credential is in progress on any replica, and purges nothing. Deployments without a credential do not block it, because they never write to git.
- It answers `404` when the named replica is not running.
- Each replica waits for its write-backs already in progress before it deletes anything. A deployment submitted meanwhile is accepted, and its write-back waits for the purge to finish. The next write-back to each repository clones it again.
- With Postgres, a replica that restarts before it purged does so when it returns under the same name within a day.

## Endpoints

Rendered from the OpenAPI spec generated from the handlers, so it cannot drift from the code. Expand a route to see its schemas, or try it against your own server.

<swagger-ui src="swagger.json"/>

The server bundles the same explorer at `/swagger/index.html`, which is handier against a live instance.
