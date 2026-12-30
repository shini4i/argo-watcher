# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Changed

- `GET /api/v1/tasks` accepts `status` more than once and returns the tasks in any of the
  named statuses. `GET /api/v1/tasks/{id}` now includes the task's `timeout` and `refresh`,
  as does the task list with Postgres.
- The web UI serves its own fonts instead of loading them from Google, which saw the address
  and browser of everyone who opened it. The UI now also looks the same without internet
  access, and the `Content-Security-Policy` header no longer allows the Google font hosts.

### Fixed

- **Deploy this version again** keeps the original deployment's refresh setting, and its
  timeout when that is longer than the server's default. Both were lost, so rolling back a
  slow application could be reported as failed while it was still progressing.
- The **Failed** filter on the task list, and its count, include every failed deployment.
  Those marked `aborted` were left out, although the list shows them in red.
- Changing one filter on a history page opened from a link remembers only that filter. The
  link's date range was remembered too, and hid newer deployments on later visits.
- A deployment whose timeout runs out while Argo CD is unreachable is marked `aborted`, with
  the connection error as the reason. It could be marked `failed` with the application's
  state from before the outage.
- With Postgres, a git write-back waiting for its repository lock now waits out a database
  restart of up to about 30 seconds. One failed query used to fail the deployment, and the
  new image tag never reached git.
- With Postgres, a database failover that leaves connections open but silent no longer
  stops a replica from taking over abandoned deployments, or holds up new submissions, for
  minutes. Those queries now have a time limit.
- A deployment submitted while the database is unreachable is refused with `503` and an error
  naming the database. It was refused with `406` and "lockdown is active", or the error
  blamed Argo CD.
- A newline or space around `WEBHOOK_AUTHORIZATION_HEADER_VALUE` is ignored, as it is for
  the other tokens. A trailing newline used to make every webhook fail.
- The Overview shows an error when it gets a page instead of data, for example from a proxy
  asking for a sign-in. It showed zeros, as if nothing had been deployed.
- The Overview refreshes itself every minute while its tab is visible. A page left open kept
  the numbers from when it was loaded.
- A session that expires while the Overview is open is renewed, or leads to a new sign-in, as
  on the task pages.

## [1.9.1] - 2026-12-28

### Added

- The **Repository cache** section of the side panel shows how full the cache volume of
  every running replica is, with used and free space and the number of cached repositories.
  Each replica can be purged on its own, or all of them at once. The same data is available
  to privileged sessions from `GET /api/v1/repo-cache`.

### Changed

- `DELETE /api/v1/repo-cache` now purges every running replica, or only the one named in
  `?replica=`. Each replica deletes its cache in the background, so the endpoint answers
  `202` with the number of replicas asked instead of `200` with the number of repositories
  removed. The outcome appears in `GET /api/v1/repo-cache`.

### Fixed

- The server logs its configured log level once at startup instead of twice. The entry now
  carries the level as `log_level`, so the JSON object no longer holds two `level` keys.
- Relative times in the web UI, such as "4 minutes ago", now keep counting while a page
  stays open. They froze until a full reload on the task list, the overview and the task
  page.
- The app tokens page marks a token as expired when its expiry passes. It kept showing
  the token as active until the page was reloaded.
- A deployment submitted while Argo CD is briefly unreachable, for example during its
  restart, now waits for it instead of being marked `aborted` at once. The wait counts
  against the deployment's timeout.
- With Postgres, a deployment left without a replica is marked `aborted` only an hour after
  its own timeout has passed. Rollouts with a long timeout were given up on an hour after
  submission, so a restarted server could abort one it should have resumed.
- A graceful shutdown now waits for a git write-back in progress when batching is off, as
  it already did with batching on. The process could exit in the middle of a push.
- A write-back to `HEAD` now fails at once and names the setting that needs a branch name.
  It used to retry the clone until its attempts ran out, with an error that did not say why.
- With batching on, two applications sharing one override file no longer differ when the
  push fails. The second was reported as written although its tag never reached Git.
- One refused request no longer signs the user out of the web UI. The session is renewed and
  the request repeated; signing out is left for a session that cannot be renewed.
- When the provider issues no refresh token, an expired session leads to a sign-in that
  returns to the same page. The web UI tried to renew it in a hidden frame, which never
  worked. The redirect waits while a new deploy token is on screen.
- Logging out of the web UI tells the provider which session to end, so providers such as
  Keycloak no longer ask to confirm it.
- `GET /api/v1/deploy-lock` answers `503` when the lock state cannot be read. It answered
  `true`, so the web UI showed a lock nobody had set and kept showing it after the database
  recovered. Deployments are still rejected while the state is unknown.
- The web UI retries a failed read of the deploy lock or reachability state every 5 seconds,
  unless access is refused. It could show a wrong state until the next change or reconnect.
- Requests no longer queue behind each other while the OIDC provider is slow to answer the
  first lookup of its endpoints. They share one lookup.
- `POST /api/v1/tasks` answers `406` for an empty `images` list. It answered `503`, which
  looked like an outage.
- The client keeps polling when the connection drops partway through a status reply. It
  failed the CI job while the deployment carried on.
- A webhook or Mattermost URL that answers with a `301`, `302` or `303` redirect is logged as
  a failed notification. The redirect was followed without the message, so a lost
  notification could look delivered. A webhook receiver that redirects after accepting the
  message needs that code in `WEBHOOK_ALLOWED_RESPONSE_CODES`.
- The deploy tokens page shows times in the timezone picked in the settings, UTC by default.
  It always used the browser's.
- The history page says that it shows the last 24 hours while no date range is picked. It
  read "No history yet" after a day without deployments, although older ones existed.
- An unreachable server shows one message at a time in the web UI. Every automatic refresh
  added another one that had to be closed by hand.

### Security

- The server's pages can no longer be shown in a frame, not even by another page on the same
  host. `X-Frame-Options` is now `DENY`, and the content security policy forbids frames.
- Notifications no longer follow a redirect from `https` to `http`, which would send the
  receiver's credential in the clear.

## [1.9.0] - 2026-12-21

### Changed

- Update backend and frontend dependencies to their latest releases, including `golang-jwt`
  5.4, `go-git` 5.19.4, `retry-go` 5.1 and `golang.org/x/crypto` 0.62. The client image
  moves to Alpine 3.25.
- The web UI no longer uses react-admin or react-router; it now runs on TanStack Router and
  TanStack Query. Its JavaScript bundle is a quarter smaller. Existing links, filters and
  saved preferences keep working.
- `DB_DSN` is now used as written. A `$` in it was treated as a variable reference, so a
  password such as `pa$word` was cut short. A `DB_DSN` that refers to other variables, such
  as `${DB_HOST}`, must now contain the values themselves.
- The web UI has a new visual design in both themes. Surfaces are neutral, and colour is used
  only for status and links. Navigation entries have text labels, and application initials
  are gone.
- Overview shows the recent outcomes of every application, and its time window selector is at
  the top of the page. Durations read as `1m 04s` instead of `1 minute`.
- The reason shown under a failed task no longer has a **Full reason** button. It opened the
  same page as **View**.
- `POST /api/v1/tasks` answers `406 invalid payload` for an `app` that is not lowercase
  letters, digits, `-` and `.`, or is longer than 253 characters. Such a task used to be
  accepted and end as `app not found`. Deploy token `apps` and `app_prefixes` entries, and
  the JWT `allowed_app_prefixes` claim, are now limited to 253 characters instead of 255.
- With `STATE_TYPE=postgres` and no `DB_DSN`, the server refuses to start while any of
  `DB_HOST`, `DB_PORT`, `DB_USER`, `DB_PASSWORD` or `DB_NAME` is blank, as
  `argo-watcher --migrate` already did. A blank setting used to fall back to the driver's
  default, so the server could connect to a different database.

### Removed

- The client no longer logs an equivalent cURL command for each submission when `DEBUG` is
  set. `DEBUG` still prints the configuration the client read.

### Fixed

- An aborted deployment now reads `Aborted` in the web UI and is marked red like any other
  failure. It was shown as a lowercase `aborted` in neutral grey.
- Signing out, or being signed out by an expired session, no longer clears the pinned
  applications and the time window chosen on Overview. Both are kept under new
  localStorage keys; values saved by earlier releases are moved there on first load.
- The Recent and History tables no longer make the whole page scroll sideways on windows
  narrower than about 1670px. Columns shrink to fit, Updated is hidden below 1536px and
  Project below 1366px. Below about 1100px the table scrolls inside its own box.
- The Recent and History pages report an error when the server cannot read its database,
  instead of showing an empty list.
- Auto-refresh no longer stays paused when the task list becomes empty under the pointer.
- The "running for" time on a task's page keeps advancing while the task is in progress.
- Error messages include the server's reason, so a refused rollback no longer says only
  "rejected" or "down".
- A short database outage as a deployment ends no longer causes it to be counted and
  announced twice, or to end up `aborted` after it had finished. Saving the status is now
  retried for about 15 seconds.
- `argo-watcher --migrate` now honours `DB_DSN`. It ignored the setting and failed unless
  every individual `DB_*` variable was set.
- With `GIT_MAX_ATTEMPTS=1`, write-back now starts from a fresh clone as documented, so a
  broken repository cache no longer fails every deployment.
- The client ignores spaces and empty entries in `IMAGES`. A list such as `app, web` made
  the deployment wait for an image that could never match.

### Security

- The trailing-slash redirect no longer sends a visitor to another host when the path hides
  dot segments or a backslash behind percent-encoding.
- The web UI no longer follows redirects on API requests and encodes the task id taken from
  the page address. A crafted task link could otherwise send a signed-in user's access token
  to another host. A proxy that redirects `/api/v1/*` now makes the UI report a network error.
- Override write-back no longer follows a symlink in the GitOps repository to a file outside
  the clone.
- Override write-back refuses an image tag that is not a valid tag, optionally followed by
  `@sha256:<digest>`. A crafted tag could otherwise set other Helm values or manifest fields.
- `GIT_OP_TIMEOUT` now covers the SSH connection and handshake. A Git host that accepted the
  connection and stayed silent could otherwise block write-backs to that repository until
  the process restarted.
- Submissions waiting for their application's lock can no longer use up every database
  connection. A crafted application name could make them wait on a Git repository's lock
  and block write-backs until the process restarted.
- A submission the database refuses now answers with a generic error instead of the
  database's own message. The cause is in the server log.
- A submission is refused unless `app` is a valid Kubernetes object name. A prefix-scoped
  deploy token could otherwise reach another application through a name such as
  `team-/../victim`. A reply from Argo CD about a different application now ends the task as
  `app not found`.
- A task's failure reason no longer quotes an Argo CD response that could not be parsed.
- Override write-back now refuses a task that gives one managed image two different tags, as
  inline write-back does. It used to write both tags under one parameter name. An image
  listed twice with the same tag is written once.
- The task page's start and end times show the clock time only, and the History date range
  shows dates only. Both used to show a full date and time.

## [1.8.1] - 2026-12-16

### Added

- Privileged users can purge the GitOps repository cache with the **Purge** button in the
  drawer that opens from the logo, or with `DELETE /api/v1/repo-cache`. The purge is refused
  while a deployment that presented a valid credential is in progress; a deployment submitted
  during the purge waits for it to finish. It clears the cache of the replica that serves the
  request only.

### Fixed

- The repository cache no longer grows without bound. Each write-back that found its
  branch moved stored a new full copy of the repository's files, so a 200 MB repository
  could fill gigabytes. A fetch now downloads only the new commits. Purge the cache once
  after upgrading to reclaim the space.

## [1.8.0] - 2026-12-15

### Added

- Per-application metrics now expire. Once an application records no metric for
  `METRICS_APP_IDLE_TTL` (default `24h`), every series labelled with its name stops being
  exported, so one-off review environments no longer accumulate in Prometheus. The check
  runs every `METRICS_APP_EXPIRY_INTERVAL` (default `1h`); `METRICS_APP_IDLE_TTL=0` keeps
  the previous behaviour. An idle application's non-zero `failed_deployment` goes with
  it, so alerts on it resolve after the window.

## [1.7.0] - 2026-12-14

### Changed

- Prometheus metrics moved off the API port. `/metrics` is now served only on
  `METRICS_PORT` (default `9101`), so an ingress in front of the API no longer publishes
  every application name. The Helm chart points its scrape target at the new port; the API
  port answers `/metrics` with the Web UI.
- Update backend and frontend dependencies to their latest releases, including `pgx` 5.13,
  Material UI 9.6, Vite 8.4 and `golang.org/x/crypto` 0.59. The frontend toolchain moves to
  Node.js 26, the current LTS. `react-router` stays on 7, because react-admin 5.15.7 still
  peer-requires `^6.28.1 || ^7.1.1`.

### Fixed

- The example dashboard's **Clients Without Auth** table, and the matching query in the
  observability docs, no longer list applications that stopped sending unauthenticated
  reads. When Prometheus held no successful scrape from the start of the selected range,
  for example because it keeps less history than the range, every application was listed
  with its lifetime count. The same applied to a replica whose own target was down at the
  start of the range while another replica was up.
- Going Back from a task to the Recent or History list no longer brings back a filter you
  never set or already removed, such as an `app:` chip from an old visit. The list now also
  returns to the page you were on. Page and sort no longer appear in list URLs.

### Security

- Build with Go 1.27.5 for GO-2026-7037, GO-2026-7038, GO-2026-7039, GO-2026-7049 and
  GO-2026-7052 in `net/http`, `mime/multipart` and `encoding/json`. Bump `golang.org/x/net`
  to 0.64.0 for GO-2026-7051, and `golang.org/x/crypto` to 0.60.0.

## [1.6.0] - 2026-11-30

### Added

- Application deploy tokens can be scoped by name prefix through `app_prefixes`, and a
  new **Application prefixes** field in the issue dialog sets it. A prefix such as
  `whatever-review-` covers every application whose name starts with it, including ones
  created later, so randomly named review environments no longer need an all-apps
  token. Prefixes combine with exact names on one token, must end with `-`, and are
  refused alongside `all_apps`.
- CI JWTs accept an `allowed_app_prefixes` claim with the same rules. It combines with
  `allowed_apps`: a token is authorized when either one covers the application.

### Changed

- Issuing an application deploy token with a `*` anywhere in an `apps` entry, such as
  `whatever-*`, is now rejected `406` with a pointer to `app_prefixes`. Before, it was
  stored as a literal name that matched nothing.
- Rolling back migration `000014` refuses while any prefix-scoped token exists. Delete
  those tokens first.
- An `app not found` task whose lookup Argo CD answered with `permission denied` now
  explains that the application does not exist or argo-watcher's Argo CD account cannot
  read it. Argo CD gives that answer for both cases, and the bare `permission denied`
  pointed everyone at RBAC.

### Security

- Build with Go 1.27.4 for GO-2026-6859 in `net/http`, and bump `golang.org/x/net` to
  0.62.0 for CVE-2026-78661.
- Web UI: bump `swagger-ui-dist` to 5.36.0, whose bundled DOMPurify 3.4.17 fixes
  CVE-2026-116802, CVE-2026-116803 and CVE-2026-116804. Bump react-admin to 5.15.7, which
  replaces the `decode-uri-component` 0.2.2 copy affected by CVE-2026-118664 with a
  patched fork.

## [1.5.2] - 2026-11-03

### Added

- The example Grafana dashboard has a **Clients Without Auth** table: the applications
  whose pipelines read `GET /api/v1/tasks/{id}` without a credential in the selected
  range, from `unauthenticated_reads`.

### Changed

- Issuing an application deploy token with `"*"` or `"all_apps"` in `apps` is now rejected
  `406` with a pointer to the `all_apps` flag. Before, either was stored as a literal
  application name, so the token authorized nothing.

### Fixed

- `unauthenticated_reads` names the application of a task submitted without a credential
  once Argo CD has confirmed the app (migration `000013`). Before, every such read was
  labelled `app="unknown"`, and with the Postgres backend credentialed tasks were too.

## [1.5.1] - 2026-10-29

### Fixed

- A deployment taken over by another replica now fails on `Degraded` after
  `DEGRADED_GRACE_PERIOD` instead of running to its deadline. The baseline image hash is
  stored with the task (migration `000012`), so the new owner no longer recomputes it from
  the already rolled-out application.
- A JWT with `"allowed_apps": ["*"]` authorizes every application again. The wildcard was
  documented before 1.1.0 started enforcing the claim, and since then such tokens were
  rejected `401` for every application.

## [1.5.0] - 2026-10-28

### Added

- Inline write-back: `argo-watcher/write-back-mode: inline` writes the image tag straight into
  the `Application` manifest's `valuesObject` instead of an override file. Fields are picked
  with a `# {"$argo-watcher": "<app>:<alias>"}` line comment, and only the marked value
  changes; the rest of the file keeps its formatting and comments. The default stays
  `override`.

### Changed

- A deployment no longer fails the moment the application turns `Degraded`. It fails only
  once the application stays `Degraded` with the new images for `DEGRADED_GRACE_PERIOD`
  seconds (default `120`), so a short outage unrelated to the release, such as an HPA
  briefly missing metrics, no longer fails it (#631). A broken release now takes up to two
  minutes longer to fail. `DEGRADED_GRACE_PERIOD=0` restores the previous behaviour.

## [1.4.3] - 2026-10-26

### Added

- The client warns when both `BEARER_TOKEN` and `ARGO_WATCHER_DEPLOY_TOKEN` are set. It
  already sent only `BEARER_TOKEN` in that case; a pipeline moving to an application deploy
  token now learns that the old shared token is ignored, instead of finding out later.
  The warning is printed whether or not `DEBUG` is on.
- `MAX_ANONYMOUS_ROLLOUTS` caps how many deployments without a valid credential one replica
  accepts and monitors at once. Submission takes no credential, and each task keeps a monitor
  polling Argo CD for up to its timeout, so without a cap any caller can start as many as it
  likes. A submission past the cap is rejected `429`; deployments that present a credential
  are never refused. Unset or `0` keeps the current behaviour: no cap.

### Changed

- The client rides out an argo-watcher restart or a short network outage while it waits for
  a deployment. Status polls retry transient failures for up to five minutes per request,
  backing off from two seconds to fifteen, instead of three times two seconds apart. The
  submission is still never retried, since a late resubmission could supersede a newer
  deployment with an older tag. A task survives a server restart only with
  `STATE_TYPE=postgres`.
- The hourly cleanup of app-not-found tasks now looks them up through an index instead of
  reading the whole `tasks` table. A redundant index on the task id is dropped, which saves
  storage and some work on every insert. Migration `000011` briefly blocks writes to `tasks`
  while it builds the new index.

### Fixed

- The Overview page no longer marks an application as Failing, or lists it under Needs
  attention, because of one old failure it has since deployed over. An application is now
  Failing only when its latest deployment failed, or when at least two of its last ten
  deployments (the squares on its card) failed. The failure count on each card still covers
  the whole selected window.
- The full failure reason on a task's page now wraps to the panel width. Argo CD often
  quotes whole object specs as JSON without spaces, and those lines stretched the whole page
  wider than the window, so it scrolled sideways.
- The Argo CD link the client prints keeps the application name as one path segment. A name
  containing `/` or `..` could previously point the link outside `/applications`. A name
  that is exactly `.` or `..` now fails with `invalid application name` instead.

### Security

- The server no longer sends `ARGO_TOKEN` in the clear when Argo CD answers an `https`
  request with a redirect to plain `http`. The token cookie is now marked Secure for an
  `https` `ARGO_URL`, and the redirect is refused with `refused to follow a redirect away from
  https ... Point ARGO_URL at the https endpoint` instead of being followed. The refusal is
  not retried, since it is a misconfigured proxy rather than a blip. An `ARGO_URL` set to
  `http://` keeps working.
- Raise the `dompurify` pin to 3.4.16, which fixes `IN_PLACE` sanitization leaving a node in
  place when an `afterSanitize` hook removes it.
- Build with Go 1.27.3, which fixes eleven standard-library vulnerabilities the server and
  client reach, in `net/http`, HTTP/2, `crypto/tls`, `crypto/x509` and `mime/multipart`.
  `golang.org/x/net` moves to 0.61.0 for the matching HTTP/2 fixes.

## [1.4.2] - 2026-09-28

### Security

- `DB_SSL_MODE` no longer defaults to `disable`, and the assembled DSN carries an `sslmode`
  term only when you set one. The term was always present, and pgx resolves a
  connection-string setting *after* the environment, so it silently outranked `PGSSLMODE` and
  `PGSSLROOTCERT`: an operator hardening the database hop the standard libpq way got cleartext
  with no error and no warning. Unset, the driver now negotiates TLS first and falls back to
  cleartext only if the server refuses, which is pgx's own default. A database that does not
  speak TLS keeps working, at the cost of one extra round trip per connection. Both the server
  and `argo-watcher --migrate` are affected. Set `DB_SSL_MODE=verify-full` with `PGSSLROOTCERT`
  for a database on another host.

### Added

- `DB_SSL_MODE` is validated against the modes libpq defines, by both the server at startup and
  `argo-watcher --migrate`, so a typo names the variable instead of surfacing later as a driver
  parse error. The migrator checks it too because it runs first in a deployment.
- The server now warns when `DB_SSL_MODE` is set alongside `DB_DSN`. An operator-supplied DSN is
  used verbatim, so the mode never reaches the driver; staying silent would be the same quiet
  downgrade this release removes.

### Changed

- Clicking an application on the Overview page opens History filtered to that application and
  the selected window, instead of Recent Tasks. Recent Tasks covers only the last 24 hours, so
  a 7 d or 30 d window usually opened on an empty list.

## [1.4.1] - 2026-09-15

### Fixed

- A deployment whose image is declared only by an Argo CD sync hook — a PreSync migration Job, a
  PostSync registrar — is no longer failed with `Image "<name>" is not part of application`. The
  check read the application's managed resources, which Argo CD reports with every hook resource
  removed, so such an image looked absent however correctly it was named. It now reads the
  application's rendered manifests, where hooks are present. Applications that needed
  `argo-watcher/skip-image-validation` for this reason no longer do. Rendered manifests are
  produced by the repo server rather than read from a cache, so an application whose manifests
  fail to render now logs a warning and keeps polling, where the failure was previously silent.

## [1.4.0] - 2026-09-15

### Added

- A new guide, **Wait for an Argo CD Deployment from CI**, compares Argo Watcher with
  `argocd app wait`, polling the Argo CD API, and `kubectl rollout status`, and spells out what the
  client waits for and how the common task outcomes reach the pipeline.

### Changed

- The **Mine / Everyone** switch on Recent Tasks now defaults to **Everyone** for a signed-in user
  as well. The list is read mostly by DevOps and SRE, whose first question is what the whole estate
  is doing. Picking Mine is still remembered for your next visit. A scope remembered from 1.3.0 is
  discarded on upgrade, because that release also recorded the default as though you had chosen it.
- The README, documentation home page, OpenAPI description, and container image label now lead with
  the concrete problem — waiting for an Argo CD deployment from a CI pipeline and learning whether
  the built image rolled out — instead of the "feedback loop for GitOps" tagline. The README gains a
  short **Why not `argocd app wait`?** section pointing at the new guide.
- The server now refuses to start on two settings it previously accepted and then failed on at
  runtime. `ARGO_URL` must be an absolute `http`/`https` URL with a host — a bare host was read as a
  relative path, which made every Argo CD call fail with `unsupported protocol scheme` and silently
  dropped the API token, since a cookie jar keys its cookies by scheme. `ARGO_API_TIMEOUT` must be
  between 1 and 3600 seconds — anything outside that range left Argo CD calls with no timeout at
  all. Both are reported by name at startup.
- A malformed `argo-watcher/managed-images` entry now fails the deployment immediately, naming the
  entry at fault, instead of quietly skipping the write-back. Rejected shapes are an entry with no
  `=`, an empty alias or image, whitespace inside either, a second `=`, and the same alias listed
  twice. Whitespace around the `=` is accepted and trimmed. Pointing two aliases at one image is
  unaffected.
- `WEBHOOK_URL` and `MATTERMOST_URL` must be absolute `http`/`https` URLs with a host. A blank or
  malformed value used to start cleanly and then fail every notification for the life of the
  process; it is now refused at startup, by name. Surrounding whitespace is trimmed rather than
  rejected.
- A replica now opens at most 30 PostgreSQL connections — 20 for task and state queries, 10 for the
  advisory locks the git write-back serializes on. The pool was previously unbounded, so a burst of
  concurrent deployments could exhaust the server's `max_connections` and take every other client of
  that database down with it. Size `max_connections` for at least 30 per replica.
- Waiting for a lock no longer holds a database connection open. A write-back queued behind another
  one used to occupy a connection for as long as the holder ran, which is minutes.
- The client now stops at its next checkpoint on `SIGINT`/`SIGTERM` instead of being killed
  mid-poll, so a cancelled CI job ends promptly rather than sleeping out its retry interval.
- The Web UI keeps its WebSocket alive with a protocol-level ping instead of a text `heartbeat`
  message, and notices a browser tab that closes straight away rather than at the next 30-second
  tick — so a stale connection is no longer written to for up to half a minute. A client that sends
  a message on `/ws` is now disconnected: the socket only broadcasts, and never accepted input.
- The Web UI reads `GET /api/v1/config` once per page load and shares the answer, instead of four
  separate requests that each decided for themselves what to do when it failed.

### Fixed

- A `DB_PASSWORD` containing a space now works. Both connection strings mangled it, each in its own
  way: the migration runner escaped the credentials as though they were a query string, where a space
  becomes a literal `+`, and the server left them unquoted in a format that ends a value at the first
  space. PostgreSQL was sent a password nobody had configured and both failed to authenticate with an
  error naming nothing. `DB_USER` and `DB_NAME` are quoted on the same terms; supplying `DB_DSN`
  yourself is unchanged, since that string is yours to encode.
- A deployment is no longer refused because the machine that minted its JWT is a second ahead of the
  server. Token validation now allows 30 seconds of clock skew, which had made `iat` in the future —
  routine between a CI runner and the server — an authentication failure with nothing naming the
  cause. The same tolerance also honours a token for 30 seconds past its expiry.
- An `app not found` task now stays readable for an hour on the in-memory backend, as it already did
  on PostgreSQL. It was previously removed by the first cleanup pass, so a client polling for the
  outcome could be answered `404` instead of being told the application does not exist.
- The readiness probe now fails within two seconds against a database that accepts the connection
  and then answers nothing, such as a failover in progress. The check had no timeout, so the probe
  hung instead of reporting the replica unready, and Kubernetes never took it out of service. The
  cap sits under the chart's default `readinessProbe.timeoutSeconds` of 3, so the answer arrives
  before the probe is abandoned.
- A `GET /api/v1/config` response that is not this server's configuration — a proxy interstitial, a
  sign-in page in front of the API, a gateway's own error envelope — is now reported as a
  configuration failure. The Web UI previously read any of them as a server with nothing configured
  and started as though authentication were disabled, leaving every request to fail with `401` and
  no way to sign in.
- An application with failures in the window is no longer badged **Failing** in the success green on
  the Overview. The badge took its colour from the application's most recent task while taking its
  text from the window as a whole, so an app that had failed several times but happened to deploy
  last read as healthy at a glance.
- Task list columns no longer offer a sort that does nothing. Six headers were clickable and
  reordered nothing, because neither the API nor the frontend has ever supported sorting.
- A task list request answered with an empty body — an intermediary or a sign-in page in front of
  the API — is now reported as a connection failure instead of rendering as an estate with no
  deployments.
- A superseded deployment is no longer reported as `failed`. When two deployments of the same
  application ran close together, the older one could finish deciding its own outcome just after
  the newer one cancelled it, and write that outcome over the cancellation — so the pipeline was
  told the deployment failed rather than that a newer one took over. A terminal status is now
  written only while the deployment is still running, matching the rule already applied when a
  deployment is cancelled. The same applies to a deployment the staleness sweep has given up on.
- `gitops_writeback_duration_seconds` and `gitops_lock_wait_duration_seconds` are recorded again
  with `GIT_BATCH_WRITEBACK` enabled. Turning batching on silently stopped both, so the Grafana
  dashboard's write-back and lock-wait panels went blank and the documented alert on write-backs
  over 60s stopped firing — at exactly the moment contention made them worth watching. Both keep
  the meaning they have without batching: the wait is measured from when a deployment's write-back
  was queued, so an application waiting behind an in-flight batch is reported as waiting, and the
  duration is the clone, commit and push its batch ran.
- A deployment that fails because the image tag could not be committed to the GitOps repository
  now says so. The reason read `ArgoCD API Error: …` even though nothing had been asked of Argo CD,
  and a git remote that could not be reached was recorded as `aborted` — the status meaning the
  rollout's outcome could not be read — rather than `failed`. Such a failure now reads
  `Git write-back error: …` and is always `failed`: the write-back did not complete, so there is
  no rollout to wait on either way.
- The Web UI now loads in a browser that blocks site data, such as a Safari private window or a
  Firefox with cookies blocked. Reading the saved theme threw before the page mounted, so nothing
  rendered at all. Preferences that are normally remembered — theme, timezone, refresh interval,
  filters, page size — simply do not persist there.
- A deployment no longer fails with `Image "<name>" is not part of application` when one of the
  application's desired manifests cannot be read. Argo Watcher used to check the requested image
  against only the manifests it could decode, so an unreadable one that declared the image looked
  like proof of its absence. The check now stands aside and the deployment runs to its real outcome.
- Recent Tasks no longer remembers an application filter. Opening the list from an Overview card
  filtered it to that application and kept the filter for every later visit, so returning to the
  main page after viewing a task showed only that application's deployments. The History page still
  remembers its application, which is picked there rather than arriving from a link.
- The Web UI browser tab is titled "Argo Watcher" on first load instead of "Argo Watcher
  React-admin".
- The troubleshooting page no longer lists an uncommitted tag as a cause of "Image is not part of
  application" — that check compares image names only — and the task lifecycle table notes that a
  `cancelled` task still exits non-zero.
- With the PostgreSQL backend, the task handed to the start notification carried `created` in Unix
  milliseconds and an empty `updated`; both are now Unix seconds, matching the API responses and the
  in-memory backend, so a webhook template that renders `{{ .Created }}` or `{{ .Updated }}` gets
  the documented value.
- A deployment still running when Argo Watcher is restarted is no longer recorded as `failed`. On
  the PostgreSQL backend it is handed to another replica, which watches it to its real outcome —
  previously the shutdown cut off the deployment's git write-back and that was reported as the
  deployment failing, and a failed task is never picked up again. Only a deployment the replica had
  accepted itself was affected; one already taken over from another replica was handed on correctly.
  With the in-memory backend there is no other replica to hand it to, so an interrupted deployment
  is still reported as failed rather than disappearing without a result.

- Two deployments of the same application and image submitted at the same moment no longer both
  run. Each used to check for a rollout to supersede before either had been recorded, so neither
  cancelled the other, both were monitored, and both wrote back — leaving the Git repository on
  whichever tag happened to be pushed last while both deployments reported success. Superseding and
  recording a deployment are now a single step, so the later submission always wins.

- A retried Argo CD API call no longer resends the session token once per attempt. The retry reused
  one request object, so the HTTP client appended the token again each time and the header grew with
  every attempt. A proxy refusing the oversized header answers with a client error, which Argo
  Watcher reads as the deployment failing rather than as Argo CD being unreachable — so a transient
  blip could end a healthy deployment as `failed`.
- `from_timestamp` and `to_timestamp` no longer accept a value that no window limit can bound.
  `NaN`, `Inf` and numbers far outside the range of a real timestamp were parsed as valid, and
  because every comparison against `NaN` is false they slipped past the look-back limit and reached
  the database as written. Such a value is now ignored, as any other unparseable one already was.
- Spaces around the `=` in an `argo-watcher/managed-images` entry no longer break the image
  write-back. `app = myimage` left the alias and the image each carrying a space, so neither matched
  and the tag was never committed — the deployment then timed out reporting that the image was not
  part of the application, naming everything except the annotation that caused it.
- A replica that no longer holds a deployment can no longer record its outcome. Ownership is now
  checked by the database on every status write, because a replica can spend seconds reaching its
  verdict after its claim has moved on — whether another replica took it over, or this one handed
  it back while shutting down. The second case mattered most: only an in-progress deployment is
  picked up again, so a `failed` written on the way out ended a deployment another replica would
  have finished watching. The same deployment is also no longer counted or announced twice.
- The task list no longer shows an empty estate when the database cannot be read. A failed read was
  indistinguishable from "no deployments ran": `GET /api/v1/tasks` now answers with an `error`
  field and no tasks, and a deployment is refused rather than recorded with the wrong rollback flag
  when its history could not be read.
- With the in-memory backend, deployments created in the same second are now ordered by when they
  were submitted. They used to be ordered by task id, which is a random uuid, so the older of the
  two could count as the current version — recording a redeployment as a rollback, or missing a
  rollback. The PostgreSQL backend stores microseconds and was never affected.

### Security

- A failure to read the database no longer puts the driver's own text — the schema, the SQL error
  code, the database host — into the body of `GET /api/v1/tasks` or `POST /api/v1/tasks`. Both are
  served without a credential when OIDC is off. The cause stays in the server log.
- A `ARGO_URL` containing basic-auth credentials no longer has its password written into the startup
  error, and from there into the container log, when the value is rejected. The configuration
  endpoint already stripped userinfo for the same reason.
- A notification that cannot be delivered no longer writes the receiver's URL into the server log.
  `WEBHOOK_URL` is a credential for most receivers — a Slack or Mattermost incoming hook carries its
  secret in the path — and a single timeout logged the whole URL at `ERROR`, where anyone with read
  access to the logs could take it and post into the channel. The failure is still reported with its
  cause, so a timeout, a refused connection and a rejected certificate remain distinguishable.
  `MATTERMOST_URL` is redacted on the same path.

## [1.3.0] - 2026-09-09

### Added

- New **Overview** screen at `/overview`, reachable from the dashboard icon in the top bar. It
  shows per-application health for a 24 h / 7 d / 30 d window: headline counts, cards for the
  applications that are failing or deploying, and a searchable list of everything else. Every card
  and row links into the task list filtered to that application. Applications you pin stay at the
  top whatever the window; pins live in your own browser, and **Copy view link** produces a
  `?pinned=` URL that reproduces the set for someone else.
- `GET /api/v1/apps/summary` returns per-application aggregates for a time window — deployment,
  failure and in-flight counts, median duration, the newest task's status and reason, and the last
  ten outcomes. The counts are computed by the database over the whole window, so they are exact
  rather than a sample of one page. The endpoint requires a credential wherever `GET /api/v1/tasks`
  does, and the look-back is capped at 90 days.
- `GET /api/v1/tasks` accepts an `author` parameter matching the task author exactly and
  case-insensitively. It is independent of `search`, so a caller can scope to one person and still
  run a free-text query inside that scope.
- A **Mine / Everyone** switch on Recent Tasks scopes the list to your own deployments, defaulting
  to Mine once you are signed in. It is hidden in anonymous mode, which has no identity to scope by.
- Keyboard shortcuts on Recent Tasks, listed beside the pagination controls: `/` focuses search,
  `a` shows all tasks, `i` in-progress, `f` toggles failed, and `m` toggles the Mine scope.
- A failed task now carries its reason inline in the list — the extracted headline plus **Copy** and
  **Full reason** — so finding out why a deployment failed no longer needs a click. Cancelled tasks
  are left out: their reason only restates the status.

### Changed

- The rollback flag moved out of the Status cell: it is now a labelled chip beneath the
  application name, which is what it qualifies. Column widths are fixed, so a long application
  or author name no longer stretches the table.
- A task row no longer expands: its status reason is always visible, so the expander is gone.
  **View** remains the way to open a task, and clicking elsewhere in the row does nothing.
- The task detail screen leads with the failure: the application name is the title, the task id is a
  copy chip beside it, the reason is the first block on the page with the raw Argo CD text one click
  away, and the lifecycle reads left to right. It also links to the previous deployment of the same
  application. **Back** now returns to the task list when the page was opened from a deep link,
  instead of leaving the app.
- The task detail page offers one re-deploy action, **Deploy this version again** (previously
  **Rollback to this version**). The old **Retry deploy** wording is gone — it issued the same
  request. **Open in Argo CD UI** is now **Argo CD**.
- Update backend and frontend dependencies to their latest releases. Building from source now
  requires Go 1.27, and the bundled web UI moves to Material UI 9.4, react-admin 5.15.3 and React
  19.2.8. `react-router` deliberately stays on 7 — react-admin still peer-requires
  `^6.28.1 || ^7.1.1`, so v8 is out of range.

### Fixed

- The local dev stack (`task bootstrap` / `docker compose up`) no longer fails to start. Its
  `backend` and `mock` services pinned `golang:1.26.4`, below the Go version `go.mod` requires,
  and the official Go image refuses to fetch a newer toolchain — so both exited immediately with
  `go.mod requires go >= 1.26.7`.
- The History date range picker no longer loses a selection while you are making it. Any
  re-render of the surrounding filters reset the open calendar, so a range with the start
  clicked but not the end was discarded and the view jumped back to the committed month.
- `GET /api/v1/tasks/{id}` now reports `is_rollback` and `rollback_target_id`. The task list
  served both, but the single-task response omitted them, so a client reading one task could not
  tell a rollback from an ordinary deployment. The task detail page now flags one as such.

## [1.2.0] - 2026-09-07

### Changed

- A `WEBHOOK_FORMAT` that quotes a value itself must stop doing so. Values reaching a JSON
  body are now escaped before the template renders them, so a format such as
  `{"text": {{printf "%q" .StatusReason}}}` escapes an already-escaped value and the receiver
  shows a literal `\n` where a line break belongs. Drop the `printf` and put the value inside
  quotes instead: `{"text": "{{.StatusReason}}"}`. A format written the way the guide
  documents needs no change.
- `LOCKDOWN_SCHEDULE` times are now required to be `HH:MM`, the documented format. A time
  carrying seconds (`Sat 22:00:00`) previously parsed with the seconds ignored and is now
  refused at startup.

### Fixed

- Webhook notifications no longer break when a value contains a quote or a newline. The body
  is assembled by a Go template, which escapes nothing, so a `StatusReason` — which carries
  newlines and quotes Argo CD's own messages — produced invalid JSON and the receiver rejected
  it. Failure notifications were the ones affected, since a successful deployment has no
  reason to report, so the integration looked healthy while exactly the alerts worth having
  went missing. Values are now escaped before the template renders them, which also stops an
  `author` submitted through the open task endpoint from adding keys of its own to the body.
  A `WEBHOOK_CONTENT_TYPE` that is not JSON is left alone and keeps receiving literal text.
- A git write-back that succeeded is no longer reported as a failure when the database
  hiccups. The advisory lock that serializes write-backs is held in a Postgres transaction
  for the whole clone-commit-push, and the driver returns that transaction's `COMMIT` error
  in the same place it reports a failure to take the lock. A connection dropped during those
  seconds — a failover, or a pooler's idle-in-transaction timeout — therefore read as "the
  lock failed, nothing ran", and every application in the batch was marked failed and
  announced as such while its commit was already on the remote and Argo CD was syncing it.
  The lock's outcome and the write-back's are now kept apart: once the write-back has run,
  its own result is what the deployment is judged on, and a transaction that fails to close
  is logged instead. The lock is released either way.
- A write-back to a file named by `argo-watcher/write-back-filename` now preserves the keys
  it does not own. The override file was rewritten from `helm.parameters` alone, so anything
  else it held was dropped; it is now edited in place. A file Argo Watcher writes itself holds
  nothing else and is byte-identical either way.
- A deployment whose images match none of the application's `argo-watcher/managed-images`
  no longer clones the repository to write nothing, and no longer creates an override file
  holding an empty parameter list.
- A `LOCKDOWN_SCHEDULE` window that can never open is rejected at startup instead of freezing
  nothing. A same-day window does not wrap, so `Sat 22:00 - Sat 06:00` was never active; name
  the following day instead (`Sat 22:00 - Sun 06:00`). An out-of-range `Fri 25:00` behaved the
  same way and is rejected too.
- A `LOCKDOWN_SCHEDULE` time with no colon no longer panics the server on startup.
  `Fri 1320 - Mon 06:30` crashed with a stack trace where every other malformed schedule
  reports the mistake.
- A long author address no longer stretches the task table sideways. The Author cell
  already refused to wrap, but nothing capped its width, so an address with no break
  opportunity — a GitLab bot such as `project_1758_bot_<hash>@noreply.example.net` —
  set the column's minimum content width and pushed the Images and Details columns out
  of view. The address is now capped at a fixed width and ellipsised, with the full
  address available in its tooltip and on the task detail page.

### Security

- Updated `golang.org/x/crypto` to v0.56.0 for GO-2026-6354 and GO-2026-6355, two denial of
  service advisories in its SSH client. `govulncheck` reported both as reachable through the
  GitOps write-back's push.

## [1.1.1] - 2026-09-02

### Fixed

- The task search box now searches every task in the current view, not just the rows
  already on screen. It filtered the loaded page in the browser, so finding a failed
  deployment meant first paging to whichever page happened to hold it — while the
  All/In progress/Failed counts beside it, which always queried the server, reported
  the deployment as present. Searching is now done by the server, so a match is found
  wherever it sits in the result set, and the status counts narrow to the search along
  with the table. The term is matched case-insensitively against the application name,
  the author, and each `image:tag`.

- Deployments no longer go missing from Prometheus range queries. A `deployments_total`
  series was created only when its first deployment ended, so it came into existence
  already holding `1` — and `increase()`, `rate()` and `delta()` measure the change
  between samples, which for such a series is zero. Any application whose only
  deployment in a window was its first was therefore counted as none. The effect was
  loudest on a dashboard's success rate, where a retried failure incremented an existing
  series and registered while a one-off success did not, so the same hour could read
  100% or 0% depending on which outcome happened to repeat. All five `result` series are
  now created at `0` as soon as Argo CD confirms the application, so the first
  deployment registers as an increase like every later one.

  Two things follow. Series now appear for an application that has not finished a
  deployment yet, which is what makes the first one visible. And the zeros only help
  once scraped: a deployment reaching a terminal state inside a single scrape interval —
  fire-and-forget, or an app already in the desired state on the first poll — can still
  record its first outcome on a zero Prometheus never saw.

- Deploying an earlier version no longer fails at the migration hook. That hook runs
  `--migrate` from the older image, which found the database at a schema version newer
  than the migrations that image carries and stopped with `no migration found for
  version N`, so the deployment never started. Migrations are forward-only, so there is
  nothing for the older build to apply: it now leaves the newer schema untouched, logs
  that it did, and starts. Going back to an earlier version has never rolled the schema
  back, and still does not.

  One caveat applies to this release only. Builds before it predate the guard and call
  `Up()` unconditionally, so going back to 1.1.0 or earlier still fails at the hook —
  this release advances the schema to version 10, which those builds do not carry. Drop
  back to 9 first, with `migrate -path db/migrations -database "$DSN" down 1`, or roll
  forward instead. Every later pair of versions is unaffected.

### Changed

- A migration that removes something an older build still reads now records the oldest
  build the resulting schema tolerates, in a new `schema_compatibility` table. A build
  below that floor refuses to start and names both versions, instead of starting and
  then failing on a column that is gone. No migration records a floor today, so nothing
  changes for existing deployments.

- `GET /api/v1/tasks` accepts a `search` query parameter: a case-insensitive substring
  matched against an application name, an author, or an `image:tag`. Terms longer than
  255 characters are rejected with HTTP 400.

- The example Grafana dashboard now scopes every Overview panel to the selected time
  range, so the tiles can no longer contradict one another. "Apps With Failures" and
  "Failing Applications" previously read the `failed_deployment` gauge, which counts
  failures since an application's last success and ignores the time picker entirely —
  they could report failures while the success rate for the same window read 100%. Both
  now read `deployments_total`, as do the deployment totals. A new tile surfaces
  `unconfirmed_deployment_failures`, the failures that never reach `deployments_total`
  because Argo CD never confirmed the application and no other panel could show them.

  "Deployment Outcomes" became a pie chart over the whole range, replacing a stacked bar
  graph whose legend total double-counted whenever the rate interval exceeded the graph
  step. The four duration panels became p50/p95/p99 stat tiles over the range, replacing
  quantile time series that rendered as disconnected spikes wherever observations were
  sparse. The `Application` variable no longer assumes the scrape job is named
  `argo-watcher`, so the dashboard works unmodified across environments.

### Security

- A task submission can no longer set the fields the server owns. `status_reason` and
  `updated` are written by the server as a deployment progresses, but both were ordinary
  JSON fields on the submission payload, and `POST /api/v1/tasks` takes no credential by
  design. A crafted `status_reason` was stored verbatim by the in-memory backend and
  re-served to every reader of the task, and on both backends it reached the webhook and
  Mattermost start notification, whose message format is an operator-supplied template
  over the whole task. A submitted `updated` likewise rendered a fabricated timestamp
  there. Both fields are now cleared when the deployment is accepted, alongside the
  existing server-side overwrite of the rollback fields.

## [1.1.0] - 2026-08-31

### Added

- Application deploy tokens: opaque, revocable credentials scoped to the applications
  they may deploy, issued and revoked from **Workspace Controls → Deploy Tokens** by a
  member of `OIDC_PRIVILEGED_GROUPS`. A token covers either a list of applications or,
  with the wildcard, every application present and future — the revocable, attributable
  equivalent of the shared `ARGO_WATCHER_DEPLOY_TOKEN`. Each token may carry an expiry
  and a description, and revoking one takes effect on its next use rather than after a
  cache interval.

  A token travels in `BEARER_TOKEN` like a JWT; the server tells the two apart by the
  `awt_` prefix every token carries, so nothing else in a pipeline changes. Only the
  SHA-256 of a token is stored, so it is displayed exactly once, in the dialog that
  creates it, and a lost token has to be revoked and replaced.

  The feature requires `OIDC_ENABLED=true` and `STATE_TYPE=postgres`: issuing and
  revoking need a privileged session, and a token has to outlive the process holding it
  and be honoured by every replica. There is no in-memory equivalent, and no new
  environment variable. Where either prerequisite is missing a presented token is
  rejected `401` naming the setting at fault, rather than being ignored — so a pipeline
  holding one is told why instead of watching its write-back get skipped. A new database
  migration adds the `app_tokens` table.

### Changed

- The `allowed_apps` JWT claim is now enforced, closing a gap the documentation has
  described as planned. A token carrying the claim may only deploy the applications it
  names; **a token omitting it still authorizes every application**, so a fleet that
  never set the claim is unaffected. Worth knowing before upgrading: a pipeline that set
  `allowed_apps` while it was documented as unenforced, and relies on that token
  deploying something the claim does not list, will now be rejected `401`. The claim
  remains a self-restriction rather than a boundary — it is written by whoever holds
  `JWT_SECRET` — so an application deploy token is the stronger option where the scope
  must not be self-asserted.

- `POST /api/v1/tasks` now answers `503` instead of `401` when a credential could not be
  judged at all, such as an unreachable OIDC provider or state backend. A blip no longer
  tells a pipeline its credential is bad, and the client can retry.

### Fixed

- The Web UI now names why a read failed instead of implying there is nothing to show. A
  failed task-list load rendered as an endless loading skeleton or "No recent tasks so
  far…", and a task page reported "Task not found" for any read error at all. Both now
  show the actual cause — an unreachable identity provider, a rejected session, an
  unreachable server — together with the remedy. A page that already loaded keeps its
  content when a background refresh fails, rather than blanking.

## [1.0.0] - 2026-08-23

### Added

- Argo Watcher can now run with more than one replica when `STATE_TYPE=postgres`. Each
  in-progress deployment is owned by exactly one replica, recorded as a lease on the task
  row. A replica that stops mid-rollout — crash, eviction, or a rolling update — has its
  deployments claimed and finished by another replica instead of leaving them stuck in
  progress until the hourly stale sweep marked them aborted. Takeover happens within about
  15 seconds of a graceful shutdown, or 45 seconds of a crash.

  A resumed deployment keeps the window it was accepted with, measured from its creation,
  so passing between replicas cannot extend how long it polls; one whose window elapsed
  while unattended is recorded as `aborted` with a reason naming that cause. There are no
  new environment variables and no API changes, and `STATE_TYPE=in-memory` is unaffected —
  it remains single-replica only. The new High Availability page in the documentation
  covers what is shared between replicas and what is not.

  Note for the upgrade itself: deployments already in flight when the first new replica
  starts carry no lease, so for the duration of the rollout one of them may briefly be
  watched by both an old and a new replica and reported twice. No duplicate commit results
  — a write-back whose tag is already committed is skipped.

- A new `gitops_writeback_skipped_unvalidated` counter (labelled by `app`) reports
  deployments of an application annotated `argo-watcher/managed: "true"` whose task
  presented no valid credential, so the image tag was never committed. Any non-zero value
  is a misconfiguration, and it is the only signal that names the cause: the deployment
  that follows fails as `Image "<name>" is not part of application "<app>"` — the image
  really is absent, because the commit that would have added it never happened — or waits
  out `DEPLOYMENT_TIMEOUT` when image validation is off. Under
  `argo-watcher/fire-and-forget` it reports success instead. The matching server log moved
  from debug to warn and now names the application; an application that is simply not
  managed by the watcher still logs at debug, since skipping it is routine.

  The usual cause is a credential dropped in transit by a redirect that leaves the host
  the client was pointed at. A client from this release on also logs one warning naming
  both hosts when that happens, rather than dropping the credential silently.

- Deployment history in PostgreSQL can now be pruned automatically. Setting
  `TASK_RETENTION_ENABLED=true` deletes finished tasks created longer ago than
  `TASK_RETENTION_DAYS` (365 by default, accepted between 1 and 36500); a window outside
  that range fails startup naming the setting rather than erroring once an hour inside
  the sweep. Until now every task was kept forever and trimming the table meant doing it
  by hand, so the feature is off by default and deletion is irreversible — take a dump
  before the first sweep if the history is an audit record.

  The purge runs with the existing hourly obsolete-task sweep and needs no migration, so
  replicas on either version coexist during a rolling upgrade. Rows go in batches of
  1 000, which keeps the first pass over years of history off the table's locks. A task
  still in progress is never removed, nor is one under an unexpired lease whatever its
  status: the same pass marks in-progress tasks older than an hour as aborted, and without
  that second guard a rollout a replica claimed and resumed after an outage would be
  deleted while it was still being finished. Such a task is collected by a later sweep,
  once its lease lapses. The setting applies to `STATE_TYPE=postgres` only; with the
  in-memory backend it is inert and the server says so at startup.
- Deployment outcomes are now measurable. The new `deployments_total` counter is
  incremented once per deployment when it ends, labelled with the application and the
  terminal status it reached — `deployed`, `failed`, `aborted`, `app not found` or
  `cancelled` — so `sum by (result) (increase(deployments_total[1h]))` gives a real
  breakdown and a success rate over any window. Until now nothing answered that question:
  the only counter of finished deployments counted successes, while `failed_deployment` is
  a gauge reset to zero on the next success, so any ratio built from the pair drifted
  toward 100% success the longer the process ran.

  Only deployments whose application Argo CD confirmed are counted, on the same rule as
  the other per-app metrics; the rest stay on `unconfirmed_deployment_failures`. The label
  set is bounded by the task statuses, so there is no cardinality risk. The bundled Grafana
  dashboard gains a **Deployment Outcomes** panel, and `docs/operations/observability.md`
  carries the success-rate query.
- The workspace side panel now shows an account card for the signed-in user: their avatar,
  display name and email, a crown when they belong to one of `OIDC_PRIVILEGED_GROUPS`, and
  a menu holding **Log out** — the first way to end a session from the UI. The avatar comes
  from the provider's `picture` claim; users whose provider serves none get their initial.
  The card only appears when OIDC is enabled.
- `OIDC_GRAVATAR_FALLBACK` (default `false`) lets the account card fall back to Gravatar
  when the provider serves no `picture` claim. It is opt-in because it sends a hash of the
  signed-in user's email address to gravatar.com — hashed, but a hash of a known address
  is trivially reversible. An address with no Gravatar still falls back to the initial.
- A new **Network Exposure** page in the documentation states the boundary the server
  assumes: what answers without a credential — including the task history, the whole
  configuration and every application name on `/metrics` — what enabling OIDC does and
  does not close, and what an operator is expected to put in front. Following the
  installation guide's `ingress` block publishes an unauthenticated deploy trigger, and
  nothing said so; that block now carries the warning and the link.

### Changed

- The HTTP server now routes with `chi` instead of `gin`. Endpoints, status codes,
  response bodies and metric labels are unchanged, verified request by request against
  the previous implementation — including the `/swagger` mount, the trailing-slash
  redirect, the CORS origin rules and the `path="/api/v1/tasks/:id"` label on
  `unauthenticated_reads`. Two deliberate differences: preflight replies now echo the
  requested method and headers rather than the full configured lists, and a cross-origin
  request to a URL that only differs by a trailing slash is now refused by the origin
  check instead of being redirected before it. The set of origins, methods and headers
  actually permitted is the same, and both differences only affect requests that were
  already going to be rejected or are never sent by a browser.

  Twenty transitive dependencies pulled in only by the previous framework are gone with
  it, which takes about 15 MB off the binary.
- Database migrations now connect through the same PostgreSQL driver the server itself
  uses (`pgx`), instead of a second driver linked only for migrations. The `DB_*`
  variables, the migrations and the advisory lock that serializes them are unchanged, as
  is running migrations with the external `migrate` CLI.
- A deployment that fails while the application is still out of sync now leads with what
  Argo CD reports and how long the rollout was waited on — `Deployment failed: ArgoCD
  reports sync status OutOfSync after waiting 3m45s.` — and answers the obvious question
  next. When the revision the last sync applied differs from the one Argo CD now compares
  against, the report names both and says the desired state has changed since that sync;
  when they match, it says applying it did not converge the live state and lists the usual
  causes. Either way it states whether auto-sync is enabled, which decides whether anyone
  has to act. The last sync operation, which routinely reads `Succeeded` / `successfully
  synced (all tasks run)`, now closes the report as context instead of opening it and
  reading as a contradiction. Resources that only reach `Synced` by being deleted are
  flagged `(requires pruning)`, and a report with none of this still names the last sync
  operation rather than being blank.
- Failure reports no longer list resources that applied cleanly. Argo CD reports a
  successful apply with the hook phase `Running` and kubectl's own `configured` message, so
  those resources used to appear as `Deployment(app)  Running with message
  deployment.apps/app configured` in a list of things that had gone wrong — the single most
  misleading line in the report. Only resources that actually failed are listed, the
  section is now headed `Failed resources:` rather than `Failed hooks:` (a failed apply is
  not a hook), and each line names the outcome that describes it instead of always the hook
  phase, so a resource whose live object went unhealthy mid-sync no longer reads `Synced`.
- Deployment metrics are now labelled with an application only once Argo CD has confirmed
  that application exists. A deployment is labelled from the moment its first status check
  succeeds rather than when the task is accepted, and one that fails before that — a
  misspelled or renamed application, Argo CD unreachable, or a task picked up from a lost
  replica after its window elapsed — is counted by the new `unconfirmed_deployment_failures`
  counter instead of `failed_deployment{app}`. Total submissions are counted by the new
  `accepted_deployments`. Both new counters carry no labels: task submission accepts any
  application name without a credential, so nothing from a submission may become a label
  value.

  This is a breaking change for alerts and dashboards. On an instance whose clients deploy
  without a credential, deployment metrics no longer collapse into `app="unknown"` — they
  name the real application — and the `app="unknown"` series for `failed_deployment`, which
  could never be reset because the reset used the real name, is gone. Anything counting
  submissions off `processed_deployments` should move to `accepted_deployments`, and
  anything alerting on failures should add `unconfirmed_deployment_failures` to keep seeing
  the failures that never reached Argo CD. `unauthenticated_reads` is unchanged and still
  uses `app="unknown"` for a read that did not resolve to a task.
- **Breaking:** `GET /api/v1/config` serves `argo_cd_url` as a URL string —
  `"https://argo-cd.example.com"` — instead of the eleven fields of a Go `url.URL` object.
  Anything reading that field must now take the string as it is rather than rebuilding it
  from `Scheme`, `Host` and `Path`; `argo_cd_url_alias` was already a plain string and is
  unchanged. The Web UI and the CLI client ship updated in lockstep, so a matched pair
  needs nothing. Basic-auth userinfo in `ARGO_URL` is stripped from the field, which the
  object form dropped implicitly — this endpoint takes no credential. Mixing versions
  costs only the Argo CD link the CLI prints for an already-failed deployment: an old
  client cannot decode a new server's field, and prints a decode error in its place.
- Authentication and cross-origin rejection logs name the request path in their `url`
  field, where they used to render a Go `url.URL` as an object of eleven mostly-empty
  fields. The query string is no longer part of that field.

### Removed

- The `processed_deployments` counter is gone, replaced by `deployments_total`. It counted
  the same deployments, so `sum without (result) (deployments_total)` is the direct
  substitute — with one difference worth knowing before swapping it into a dashboard: the
  new counter is incremented when a deployment ends rather than when Argo CD confirms the
  application, so a deployment in flight is not counted until it finishes. Use
  `in_progress_tasks` for the live view. The bundled dashboard is already updated.
- **Breaking:** the `KEYCLOAK_*` environment variables, deprecated since 0.13.0, are gone.
  Rename them before upgrading: `KEYCLOAK_ENABLED` → `OIDC_ENABLED`, `KEYCLOAK_CLIENT_ID`
  → `OIDC_CLIENT_ID`, `KEYCLOAK_TOKEN_VALIDATION_INTERVAL` →
  `OIDC_TOKEN_VALIDATION_INTERVAL`, `KEYCLOAK_PRIVILEGED_GROUPS` →
  `OIDC_PRIVILEGED_GROUPS`, and `KEYCLOAK_URL` + `KEYCLOAK_REALM` → a single
  `OIDC_ISSUER_URL` spelled `<KEYCLOAK_URL>/realms/<KEYCLOAK_REALM>`.

  The server refuses to start while any of the old names is set, listing each one with its
  replacement. A missed rename is therefore a failed startup, not a server that comes up
  with authentication switched off and every read open.
- **Breaking:** `GET /api/v1/config` no longer mirrors the auth block under a legacy
  `keycloak` key alongside `oidc`, and the `Keycloak-Authorization` header is no longer
  accepted — send `Oidc-Authorization` instead. Both date from the Keycloak-only releases.

### Fixed

- The Argo CD link the client prints for a failed deployment keeps a sub-path in
  `ARGO_URL`. With `ARGO_URL=https://platform.example.com/argocd` it pointed at
  `https://platform.example.com/applications/<app>`, dropping the `/argocd` prefix and
  landing nowhere; the Web UI always kept it. A trailing slash on `ARGO_URL_ALIAS` no
  longer doubles either.
- `OIDC_PRIVILEGED_GROUPS` now tolerates spaces around its entries. A value written
  `"admins, operators"` kept the leading space on every entry after the first, and group
  names are matched exactly against the provider's claim, so those groups silently got no
  privileged access at all: no rollback button, no deploy-lock switch, no crown — with
  nothing in the log to say why. Blank entries from a trailing or doubled comma are
  dropped too.
- The example Grafana dashboard now imports into any Grafana. It picks its Prometheus
  through a **Data source** selector at the top instead of referencing a datasource by a
  hardcoded `prometheus` uid, which only ever resolved on the bundled dev stack — anywhere
  else every panel came up empty until each query was repointed by hand. The provisioned
  dev datasource no longer pins that uid either. A new **Deployment Success Rate** stat
  reports the share of deployments that reached `deployed` over the selected range,
  counting a deployment superseded by a newer one as neither success nor failure. Both
  failure panels aggregate `failed_deployment` with `max by (app)`, matching the suggested
  alert rules — a fleet running several replicas listed one row per replica, or summed
  them into a count no single application had.
- A sign-in that cannot be completed — a provider error, a callback that cannot be
  exchanged, a redirect that never starts, or a server reporting OIDC as enabled without an
  issuer or client id — now stops on the Web UI's loading screen and states why, instead of
  rendering a signed-out UI whose only explanation was a line in the browser console. The
  screen shows the provider's own error code and description, or the discovery URL the
  browser could not read — most often an `OIDC_ISSUER_URL` that resolves only inside the
  cluster — and offers a retry rather than heading back to the provider that just failed.
  Deployments without OIDC are untouched, as is a configuration request that merely fails
  while the server restarts.
- The `/swagger/` page renders the API specification again. Its stylesheet and both Swagger
  UI bundles were copied one directory deeper than the page loads them from, so since
  v0.11.0 every release image answered those three requests with the Web UI shell and the
  page stayed blank.
- A deployment the hourly sweep had given up on kept polling Argo CD until the pod
  restarted. The poll loop stopped on a task cancelled by a newer deployment but never on
  one the sweep marked `aborted`, and there is no endpoint to cancel a task. It now stops
  on both, leaving the status the sweep wrote in place. The sweep in turn no longer gives
  up on a rollout that is still being watched: with Postgres it skips tasks under a live
  lease, and with the in-memory backend a task is stale only once its own rollout window
  plus an hour has passed, rather than an hour flat.
- The GitOps updater guide no longer says `ARGO_WATCHER_DEPLOY_TOKEN` is planned for
  deprecation in 1.0.0. It is not going anywhere, and nothing outside that sentence ever
  backed the promise — unlike `KEYCLOAK_*` and `GIT_TIMEOUT`, both of which logged a real
  deprecation warning. Keep using the token if a JWT does not suit your pipeline.

### Security

- The client now refuses a redirect that moves it from `https` to plain `http`, instead of
  following it with the deploy token or CI JWT attached. Go's HTTP client compares only
  hostnames when deciding whether a credential may cross a redirect, so a `Location` header
  pointing at `http://` on the same host would have put the credential on the wire in the
  clear. Such a deployment now fails immediately naming both endpoints, rather than being
  retried as a network blip. Only stepping down from TLS is refused: a client pointed at an
  `http://` URL keeps working, and so does any redirect that stays on `https`.
- Bumped the Go toolchain to `1.26.7`, resolving six standard library vulnerabilities
  reachable from this code base in `go1.26.5`: `GO-2026-6218` (`net/url`), `GO-2026-6090`
  (`crypto/tls`), `GO-2026-6089` and `GO-2026-5026` (`net/http`), `GO-2026-6088`
  (`encoding/xml`) and `GO-2026-5972` (`encoding/asn1`). The `go` directive stays at
  `1.26.5`, so the minimum language version required to build is unchanged.
- Release images no longer ship the frontend source maps. The production build emitted an
  `index-*.js.map` with the full source of the web UI inlined, and the server served it to
  anyone who asked, so the application's own sources were readable from a deployed
  instance. The bundle itself is unchanged; only the map is gone, and `web/dist` drops from
  8.2 MB to 3.2 MB.
- Task submission is bounded. `POST /api/v1/tasks` takes no credential by design, and
  nothing capped what one request could ask for: a `timeout` of two billion seconds was
  accepted and scheduled decades of polling, and an oversized body was stored once and then
  re-served in full to every reader of the task list. A request body over 1 MiB is now
  refused with `413`, a task carries at most 50 images, no application, author, project,
  image name or tag exceeds 255 characters, and a `timeout` above 86400 seconds — including
  one inherited from `DEPLOYMENT_TIMEOUT` — is clamped to it. The server also sets read,
  write and idle timeouts, so a slow body or a slow reader can no longer hold a connection
  open indefinitely; established WebSocket connections are unaffected.
- Every response now carries `Content-Security-Policy`, `X-Frame-Options`,
  `X-Content-Type-Options` and `Referrer-Policy`. The server sent none of them, while the Web
  UI holds an OIDC access token in JavaScript memory and puts the deploy lock and rollback
  one click away: nothing stopped another site from framing the UI, and any script that
  reached the page would have run with that token. The policy is strict where the UI allows
  it — `script-src 'self'`, `object-src 'none'`, `base-uri 'self'`, `form-action 'self'` — and
  deliberately looser in five places the application cannot design away, each listed with its
  reason in the API reference: inline styles, Google's font hosts, `https:` images, `https:`
  API calls, and framing this origin, which a silent token renewal with no refresh token needs.
  The Swagger page's init script moved into a file of its own so that page needs no
  inline-script exemption either. A proxy that adds a policy of its own does not replace this
  one — the browser enforces both.
- Cross-origin requests are refused again. `POST /api/v1/tasks` accepted them from any origin,
  so a page on an unrelated site — opened by anyone whose browser can reach the instance, over a
  VPN, an internal ingress or a `port-forward` — could start a real deployment with a `text/plain`
  body. That is a CORS *simple* request: the browser sends it and the server acts on it before
  deciding whether the calling script may read the reply, which the attacker never wanted. Neither
  tightening `Access-Control-Allow-Origin` nor a reverse proxy addresses this, because the request
  arrives through the ingress from a legitimate browser on an allowed network. Any request whose
  `Origin` names a host other than the one it was sent to is now refused with `403` before it
  reaches a handler. Nothing legitimate changes: the Web UI is served by the same binary on the
  same origin, and the CLI client, the MCP server and `curl` send no `Origin` at all. There is no
  new setting — `DEV_ENVIRONMENT=true` still admits the local frontend dev server, which the
  contributing guide now spells out.
- An OIDC access token must now have been issued to Argo Watcher's own client. Validation was
  "the provider's userinfo endpoint returned 200", which one realm serving a whole organisation
  answers for every client it hosts — so a token another application obtained from the same
  provider authenticated here. Each accepted token is now also checked against
  `OIDC_CLIENT_ID`, which was already mandatory: it passes when `azp`, `client_id`, `cid` or
  `appid` names that client id — providers disagree on which claim carries it — or when `aud`
  contains it, and is refused with `401` otherwise. Nothing to configure,
  and browser sessions are unaffected — the Web UI signs in with that very client id. A token
  that names no client at all, including an opaque one that is not a JWT, is still accepted:
  binding it would need introspection, which a public client cannot perform. That case logs a
  warning the first time it is seen.
- Client JWTs can now be bound to this deployment with the new `JWT_ISSUER` and `JWT_AUDIENCE`
  settings. The JWT strategy checked the signature and that `exp` was present, so where one
  `JWT_SECRET` is reused across a CI estate, that other system's tokens were valid deploy
  credentials here. Both settings are unset by default and unchecked while unset, so an
  existing fleet keeps working untouched. Once set they are strict — a token that omits the
  claim is rejected, not passed — so update every pipeline to mint the claim before
  configuring the variable, or tokens already in flight are refused.
- The deploy token is compared in constant time. The previous comparison returned as soon as
  two bytes differed, so how long a rejection took leaked how much of the token was right.
  Remote exploitation was impractical through network jitter; the comparison is now immune to
  it regardless.

## [0.15.0] - 2026-08-11

### Added

- With OIDC authentication enabled, the read endpoints the Web UI consumes —
  `GET /api/v1/tasks`, `/version`, `/reachability` and `GET /deploy-lock` — now
  require a credential. Being signed in is enough; membership of
  `OIDC_PRIVILEGED_GROUPS` remains necessary only for managing the deployment lock.
  A deploy token or a CI JWT is accepted as well, so pipelines can read too.
  Deployments are unaffected: `POST /api/v1/tasks` keeps its optional-credential
  behaviour, and `GET /api/v1/tasks/{id}` — the lookup the client polls — stays open
  by default, guarded by the unguessable task id. With OIDC disabled nothing changes.

  The `/ws` WebSocket, which broadcasts the same deployment-lock and Argo CD
  reachability transitions, requires a credential too. A browser cannot attach a header
  to a WebSocket handshake, so the Web UI passes its token as the
  `argo-watcher.token.<token>` subprotocol; other clients send the usual headers. A
  handshake with no credential is refused with `401` before the connection is upgraded.
- A new `unauthenticated_reads` counter (labelled by `path` and `app`) reports how many
  reads still arrive without a credential on the endpoints left open on purpose, and
  which application's pipeline they belong to. Reads for a task submitted without a
  credential are counted under `app="unknown"`, since an uncredentialed caller must not
  be able to choose a label value. It reaching zero is the evidence needed before those
  can be closed too.
- `OIDC_REQUIRE_TASK_READ_AUTH` closes that last open read: with it set,
  `GET /api/v1/tasks/{id}` requires a credential like every other read. It is opt-in
  because it fails every deployment driven by a client that polls without one — flip
  it once `unauthenticated_reads` has stayed at zero for a full deployment cycle. It
  requires `OIDC_ENABLED=true`; the server refuses to start otherwise, rather than
  accept a setting that could not take effect.

### Changed

- `GET /healthz` is replaced by two endpoints with distinct meanings: `GET /livez`,
  which reports only that the process is still serving and checks no dependency, and
  `GET /readyz`, which reports whether this instance should receive traffic — down
  while shutting down, and down when the state backend is unreachable. Both answer
  `{"status":"up"}` or `503 {"status":"down","reason":"..."}`. The Helm chart points
  each probe at the right endpoint, so upgrading needs no action. The practical gain is
  that a database outage no longer fails the liveness probe: a restart cannot bring the
  database back, so what used to end in a fleet-wide `CrashLoopBackoff` now just marks
  the pods unready while they keep serving task history and the unreachable banner.
  Argo CD reachability stays absent from both probes — `GET /api/v1/reachability` and
  the `argocd_unavailable` metric report it instead.
- Graceful shutdown now fails readiness and keeps serving for five seconds before
  closing its listener, so an orchestrator can stop routing requests to the pod while
  it is still able to answer them. Rolling updates previously ended with a tail of
  connection resets, because endpoint removal is asynchronous and the listener closed
  the instant `SIGTERM` arrived. The wait is charged to the existing 25-second shutdown
  budget, so the whole sequence still fits the default 30-second grace period.
- The client now presents its credential — `ARGO_WATCHER_DEPLOY_TOKEN` or
  `BEARER_TOKEN` — on the status polls as well as on the task submission, so it keeps
  working against a server that requires one on reads. A server that does not require
  one ignores the header, and a client with no token configured is unchanged. The
  deploy token is dropped from a redirect that leaves the configured host, matching how
  Go already treats the `Authorization` header the JWT rides on.
- Read authorization is no longer sent to the OIDC provider on every request: a
  decision is reused for `OIDC_TOKEN_VALIDATION_INTERVAL`, capped by the token's own
  expiry, so an open browser tab costs one userinfo call per token per interval
  instead of one per refresh. Privileged actions (managing the deployment lock) still
  re-verify against the provider every time, so removing a user from a privileged
  group takes effect immediately.

  `OIDC_TOKEN_VALIDATION_INTERVAL` is now honoured — previous releases parsed it and
  never used it — and its default is `300000` ms (5 minutes). A deployment that set
  the variable explicitly will see its value take effect for the first time; one
  relying on the default gets 5-minute reuse for reads.
- A request whose credential could not be checked because the OIDC provider was
  unreachable now returns `503 Service Unavailable` instead of `401 Unauthorized`.
  The Web UI treats a 401 as a dead session and signs the user out, so a brief
  provider outage no longer logs everyone out.

### Fixed

- The Web UI no longer leaks a WebSocket connection when a page remount closes and
  immediately reopens its deployment-lock or Argo CD reachability subscription. A socket
  reports closed asynchronously, so the closing one used to report back after its
  replacement had already been opened, which discarded the replacement — leaving it
  connected with nothing tracking it — and opened a third connection. Each remount could
  do it again.
- With OIDC enabled, opening a task detail page from a shared link and pressing Back no
  longer bounces through a fresh sign-in that lands back on the same page; it returns to
  the task list. The provider's authorize URL is also no longer left in browser history,
  so the browser's own Back button behaves the same way.
- The Duration column of the tasks table now counts up while a deployment is in
  progress, instead of showing `0s` until the task reaches a final status.
- A deployment that fails with `Rollout status is not synced` now names what is
  actually out of sync. The report previously showed only the last sync *operation*,
  which routinely reads `Succeeded` / `successfully synced (all tasks run)` even
  though the application is still out of sync — leaving no culprit and reading as a
  contradiction. It now lists the drifted resources under `Out-of-sync resources:`
  and, when Argo CD could not complete the comparison at all, the reason under
  `Sync errors:`. An application that is degraded *and* out of sync is reported here
  too — a pending sync may still recover it — so the failing pod behind it now appears
  under `Unhealthy resources:` rather than only in the Argo CD UI. A failure with none
  of the three keeps its previous output.

### Security

- An application name from a task submitted without a credential is no longer used as a
  Prometheus label: `POST /api/v1/tasks` is open and the name is free text, so a caller
  could create a permanent series per request and exhaust the monitoring backend. Such
  deployments are now reported under `app="unknown"` in `processed_deployments`,
  `unauthenticated_reads`, and in `failed_deployment` when the failure precedes Argo CD
  confirming the application exists. Deployments carrying a deploy token, JWT or OIDC
  session keep their real application label; monitoring-only setups that submit without
  a credential lose the per-app breakdown in those three metrics.
- `GET /api/v1/config` no longer discloses how to reach a notification receiver: the
  `webhook` and `mattermost` blocks are reduced to their `enabled` flag. That endpoint
  cannot be authenticated — the Web UI reads the OIDC issuer and client id from it
  before it can hold a token — and a webhook URL is itself a credential. Every other
  field, including the `enabled` flags, is unchanged.
- Bumped `github.com/go-git/go-git/v5` to 5.19.2 for CVE-2026-71556, where worktree
  operations may follow symlinks outside the repository.

## [0.14.0] - 2026-08-04

### Added

- A deployment that requests an image the Argo CD application does not define now
  fails immediately instead of staying active until the task timeout expires. The
  usual cause is a misspelled image name or a registry prefix that does not match the
  manifests; the failure reason lists the images the application does define, so the
  correct value is visible without opening the Argo CD UI.

  The check compares the request against the application's *desired state* (Argo CD's
  managed resources), not its running pods, and runs once the application is synced
  and healthy but the expected image is still missing. Using the desired state is what
  makes it safe: `status.summary.images` reports only the images of live pods, so a
  workload that has no pod yet — an untriggered `CronJob`, a `Deployment` scaled to
  zero — still counts as defining its image and keeps waiting as before. Anything the
  check cannot resolve keeps waiting too, including a failed lookup or an application
  whose manifests declare no images at all.

  It is skipped entirely when `ARGO_REFRESH_APP` is `false` or a task sets
  `refresh: false`, because without a refresh the desired state may be older than the
  deployment.

  Two kinds of image are part of an application but never appear in the desired state
  Argo CD reports: images used only by a sync hook (Argo CD omits hook resources), and
  images named by a custom resource whose workload an operator creates out-of-band.
  Deploying those would hit the new failure despite being correct, so applications that
  do should carry the new annotation `argo-watcher/skip-image-validation: "true"`,
  which turns the check off for that application and restores the previous
  wait-for-the-timeout behaviour.

### Changed

- The client no longer tells you to check the logs for every failed deployment. The
  message now defers to the server's reason, which may point at the application or at
  the deployment request itself.
- A deployment that carries no `timeout` no longer logs that the task timeout is
  "non-positive", which read as a rejected value even though omitting the field is the
  normal case for clients that leave `TASK_TIMEOUT` unset. Debug logs now say the
  instance default is in use. A genuinely negative `timeout` is a malformed request and
  is logged as a warning, naming the value that was ignored.

### Fixed

- The status pills above the recent-tasks list now report the same numbers on every
  tab and reload together with the list. Selecting "In progress" or "Failed" used to
  drop the "All" count to the number of tasks matching the selected status — 0 on a
  tab whose status had none — and the per-status counts were fetched once and never
  refreshed, so a pill could keep claiming a task was in progress after it finished.
  While the counts are still loading, the pills show `—` rather than `0`.
- An image tag in the recent-tasks list no longer spills out of its badge. A tag
  containing a hyphen, such as `895-public`, could break after the hyphen and draw its
  second half below the badge; tags now stay on one line. A tag too long to fit is
  trimmed with an ellipsis instead of squeezing the image name out of the column, and
  the untrimmed value is available as a tooltip.
- On the task details page, a project that is a URL now starts on its own line below
  the `PROJECT` label instead of running on from it, and a long URL wraps rather than
  overflowing the card.
- Opening the Web UI now shows a loading screen — the logo and an animated indicator —
  while the session is resolved with the identity provider, instead of a blank white
  page that gave no sign the app was working. The status line starts as "Loading…" and
  becomes "Signing in…" only once the server configuration confirms OIDC is enabled, so
  an auth-less deployment is never told it is signing in; those deployments wait for a
  single configuration request and then render. The screen is always dark, regardless of
  the selected theme. A cold load still shows a brief blank page while the browser
  downloads the JavaScript bundle, before any of this can run.
- A deployment that fails because the application went `Degraded` after the new images
  landed is no longer reported as `ArgoCD API Error: application has degraded`. Argo CD's
  API had answered correctly — the application itself became unhealthy — and the message
  carried nothing else, so the cause had to be looked up in the Argo CD UI. Such a task
  now carries the same report as every other failed rollout: the application's sync and
  health status, any failed sync hooks, and the unhealthy resources enriched from Argo
  CD's live resource tree, which is where the actual culprit appears — the failed
  migration `Job` or the crashlooping pod behind the degradation.
- A failure reason no longer ends in an empty `Resources:` heading. Argo CD reports no
  health for resource kinds it cannot assess, and an application made up only of those
  produced a heading with nothing under it, which read as though the diagnostics had
  failed to collect. The heading is now printed only when there is something to list.
- A deployment that runs out its timeout while the application is still `Progressing`
  now names the resources that never became ready, under `Resources still progressing:`.
  Such a rollout has nothing degraded — every resource is mid-rollout — so the previous
  report identified no resource at all and gave no clue which workload was stuck. When
  something *is* degraded the report is unchanged: the degraded resource is the culprit,
  and its still-progressing siblings are left out rather than diluting it.

## [0.13.0] - 2026-07-30

### Added

- Optional batch write-back mode for the GitOps updater (`GIT_BATCH_WRITEBACK`,
  off by default). When enabled, concurrent write-backs to the same repository are
  coalesced into a single clone and a single push — one commit per application —
  instead of each taking the per-repository lock in turn, cutting the tail latency
  seen when many applications deploy to one GitOps repo at once. Batching is
  contention-driven, so it adds no latency when a repository is idle.
  `GIT_BATCH_MAX_SIZE` (default `20`) bounds how many applications are committed
  per flush, and the new `gitops_batch_size` metric reports how many were coalesced.
  On a graceful shutdown, queued write-backs stop retrying at the next retry
  boundary instead of spending the remaining budget, so their commits get a chance
  to land; keep `GIT_OP_TIMEOUT` under the shutdown budget so an attempt already in
  progress can finish too. This protects the commit, not the task's final status —
  a task interrupted by a restart can still be left `in progress` for the
  obsolete-task sweep to abort.
- `state_unavailable` metric: `1` when argo-watcher cannot reach its state backend
  (database), `0` otherwise. It tracks the state backend independently of ArgoCD.
- The manual deploy lock is now shared across replicas when `STATE_TYPE=postgres`.
  It is stored in a new `deploy_lock` table (migration `000006`), so a lock set
  through any replica rejects deployments on all of them and survives a restart —
  previously it lived in the process that served the request. With
  `STATE_TYPE=in-memory` the lock stays process-local, which remains correct for
  the single replica that backend supports.
- Support for any OpenID Connect provider (e.g. Authentik) for Web UI login and
  privileged-group authorization, not just Keycloak. Configure it with
  `OIDC_ISSUER_URL`, `OIDC_CLIENT_ID`, and `OIDC_PRIVILEGED_GROUPS`; the backend
  discovers the userinfo endpoint automatically from the issuer's
  `.well-known/openid-configuration`. See the new OIDC / SSO Integration guide.

### Changed

- Graceful shutdown now completes within a single 25-second budget shared by all of
  its phases (draining HTTP requests, then WebSocket connections, then queued git
  write-backs), so it fits inside the Kubernetes default
  `terminationGracePeriodSeconds` of 30. Each phase previously carried its own
  independent timeout, letting the sequence run long enough for the kubelet to
  `SIGKILL` the process partway through — which cut off exactly the work the
  shutdown sequence exists to finish. Lower the grace period below 30 seconds and
  the drain can still be cut short; see the troubleshooting guide.
- Releasing the deploy lock during a scheduled lockdown window now records a
  15-minute override deadline in shared state instead of an in-process timer, so
  the suppression ends at the same instant on every replica and survives a
  restart. Setting the lock again clears a pending suppression.
- If the deploy lock state cannot be read (database unreachable, or migrations not
  applied), the server now rejects deployments as if a lock were active rather
  than letting them through. The Web UI lockdown banner also reacts within a few
  seconds instead of up to a minute.
- The `POST` and `DELETE /api/v1/deploy-lock` endpoints now return `500` when the
  lock state cannot be persisted, instead of reporting success.
- The Web UI "unreachable" banner now names exactly which dependency is down —
  ArgoCD, the state backend (database), or both — instead of always hedging with
  "ArgoCD or its state backend". It is also anchored to the bottom of the page for
  consistency with every other error; the deploy-lock banner yields to it when
  both conditions apply.
- The `argocd_unavailable` metric is now raised **only** for ArgoCD outages. A
  state-backend (database) outage is reported by the new `state_unavailable`
  metric instead — previously either outage raised `argocd_unavailable`.
- **Breaking (frontend / polling API):** the read-only reachability endpoint moved
  from `GET /api/v1/argocd-status` to `GET /api/v1/reachability` and now returns
  `{"available":bool,"reason":"argocd"|"database"|"both"}` (`reason` omitted when
  available) instead of a bare boolean. The WebSocket outage broadcast now carries
  the cause as `argocd_down:<reason>`; recovery is still `argocd_up`.
- `LOG_LEVEL=debug` no longer logs a line for every request to the `/ws` WebSocket
  endpoint, which previously drowned out the rest of the debug output. Requests
  that fail to upgrade are still logged, together with the `Upgrade` and
  `Connection` headers that actually arrived, so a reverse proxy stripping them
  stays diagnosable — see the new troubleshooting entry for a Web UI that does not
  update without a refresh.
- `GET /api/v1/config` now exposes the authentication settings under an `oidc` key.
  The legacy `keycloak` key is still emitted with identical content for backward
  compatibility. Privileged requests (rollback, deploy-lock) may use the
  `Oidc-Authorization` header; the legacy `Keycloak-Authorization` header is still
  accepted.

### Deprecated

- The `KEYCLOAK_*` environment variables are deprecated in favour of their `OIDC_*`
  equivalents (`OIDC_ENABLED`, `OIDC_ISSUER_URL`, `OIDC_CLIENT_ID`,
  `OIDC_TOKEN_VALIDATION_INTERVAL`, `OIDC_PRIVILEGED_GROUPS`). They remain fully
  honored, so existing Keycloak deployments need no changes — the issuer is
  synthesized from `KEYCLOAK_URL` + `KEYCLOAK_REALM`.

### Fixed

- Argo CD connectivity failures during a deployment check — request timeouts, DNS
  and TLS errors, and `5xx` responses from Argo CD or a proxy in front of it — are
  now consistently reported with the `aborted` status and a descriptive reason,
  matching the existing behaviour for a refused TCP connection. Previously only a
  refused connection was recognised and the other outages surfaced as a generic
  `failed` status that blamed the application. Aborted deployments continue to
  count toward `failed_deployment` (a deployment that could not be confirmed is
  still a failure); the `argocd_unavailable` metric indicates when Argo CD itself
  was the cause.
- The CLI client now reports the `aborted` status with a clear message and the
  task's status reason, instead of the misleading "unexpected deployment status …
  the client may be out of date". The non-zero exit code is unchanged.
- Stale in-progress tasks aborted by the obsolete-task sweep now record a status
  reason ("did not complete within the staleness window"), distinguishing them
  from deployments aborted because Argo CD was unreachable.
- The Web UI now re-reads the deploy lock state over REST every time its WebSocket
  (re)connects, matching what the "unreachable" banner already did. The server only
  pushes lock changes as transitions, so a lock set while a browser's socket was
  down — or before its initial read failed — previously stayed invisible until a
  manual page refresh, hiding an active deployment freeze. This matters more now
  that the lock is shared, because the transition can come from another replica.
- The lockdown watcher is now the only thing that broadcasts deploy-lock changes to
  Web UI clients; the `POST`/`DELETE /api/v1/deploy-lock` handlers no longer push
  directly. Two independent notifiers could leave the watcher's idea of the last
  broadcast state stale, so a lock re-acquired through another replica within one
  poll interval was never announced — leaving the serving replica's clients showing
  unlocked while deployments were in fact frozen. Clients on the replica that serves
  a lock change now see the banner within one poll interval (a few seconds) instead
  of instantly, which is the delay every other replica already had; the operator who
  made the change still sees their own result immediately.
- The Web UI no longer replays a stale banner state after every listener has
  detached and a new one subscribes. A reachability or deploy-lock request already
  in flight at that moment repopulated the cache the detach had just cleared, so the
  next subscriber was handed a value read before the gap instead of a fresh one —
  which could show ArgoCD as reachable during a real outage. In production the
  providers mount once, but React's development double-mount hit this on every
  reload.

### Security

- A deployment can no longer cancel one that was submitted with more authority than
  itself. Task submission without a credential is accepted by design (the rollout is
  tracked, but not written back to git), but superseding let such a task cancel any
  in-flight deployment for the same application and image name — and a cancelled
  task aborts its pending git write-back, so a credentialed deployment's image tag
  never landed. Superseding now also requires that the in-flight task presented no
  more authority than the new one, which needs no configuration and leaves
  token-less setups behaving exactly as before. Whether a task was credentialed is
  persisted (migration `000007`); tasks already in flight during the upgrade read as
  uncredentialed until they finish. Task creation fails with `503` until that
  migration has been applied, so it must run before or alongside the new server image
  — which is what the Helm chart's pre-upgrade migration Job already guarantees. The
  flag is now neither accepted from nor emitted in API payloads — with the in-memory
  state backend, task listings previously echoed a `validated` key.
- Update frontend dependencies to clear the actionable Dependabot advisories: bump
  `postcss` to 8.5.23 (path traversal via the `sourceMappingURL` previous-source-map
  auto-loader; build-time only) and the `dompurify` pin to 3.4.12 (elements allowed
  through `CUSTOM_ELEMENT_HANDLING` bypassed the `afterSanitizeElements` hook).
  `react-router` deliberately stays on 7.18.1: the advisory affects only the
  unstable RSC APIs, which the Web UI does not use, and the fix ships in 8.3.0 —
  outside the range React Admin supports.

## [0.12.2] - 2026-07-21

### Added

- The Web UI now shows a prominent "ArgoCD unreachable" banner whenever Argo
  Watcher cannot reach Argo CD (or its state backend), so operators can tell an
  outage apart from "no recent deployments" without reading server logs or
  scraping Prometheus. The banner appears and clears live via the existing
  WebSocket. A read-only `GET /api/v1/argocd-status` endpoint exposes the same
  cached reachability as a plain boolean for external polling.

### Changed

- Submitting a deployment (`POST /api/v1/tasks`) while Argo CD is unreachable now
  fails fast with `503 {"status":"down"}` using the cached reachability state,
  instead of blocking on the full Argo CD API retry budget until the client's own
  HTTP timeout fired and masked the cause as an opaque `context deadline
  exceeded`.
- The server and `--migrate` now bound the initial PostgreSQL connection with a
  `connect_timeout` (new `DB_CONNECT_TIMEOUT` env var, default `10` seconds) and
  log a `Connecting to PostgreSQL database...` line before dialing, so an
  unreachable database fails fast with a diagnostic signal instead of blocking on
  the OS TCP timeout with no logs. The timeout is enforced even when `DB_DSN` is
  supplied explicitly. Deployments with high-latency links to Postgres may need to
  raise `DB_CONNECT_TIMEOUT`; a non-positive value is rejected at config-load time
  on both paths.
- The `--migrate` command now emits structured JSON logs honoring `LOG_LEVEL`,
  consistent with the server, instead of the previous plain-text output.

## [0.12.1] - 2026-07-20

### Changed

- Required configuration variables are now rejected when set to an empty
  string, not only when unset — previously the server and client accepted an
  empty required value and only failed later (e.g. at connect or request time).
  `go-playground/validator` was dropped in favour of the env loader's native
  `required,notEmpty` checks; the server config's allowed-value and numeric-range
  rules are now explicit checks that keep the same grouped, one-pass error output.
- Server and deployment-watcher logs now use structured `slog` key/value
  attributes (e.g. `error`, `app`, `id`, `status`) instead of interpolating
  values into the message string, and some message texts were tightened. Log
  consumers that match on the old message strings may need updating. One
  deployment-failure event that was logged at info is now logged at warning,
  matching the sibling failure path. The client CLI and migration tool keep
  their plain-text log output.

### Added

- New `deployment_duration_seconds` Prometheus histogram (label `app`) recording
  the end-to-end wall-clock time of a successful deployment, from the start of
  rollout monitoring until the app reached the deployed state. Surfaced as a
  per-application percentile panel on the example Grafana dashboard.
- Example Grafana dashboard (`monitoring/grafana/dashboards/argo-watcher.json`)
  visualizing every exposed Prometheus metric, with a per-application drill-down
  driven by an `Application` variable. A `monitoring` docker-compose profile runs
  Prometheus and Grafana with the datasource and dashboard pre-provisioned
  (`docker compose --profile monitoring up`).

## [0.12.0] - 2026-07-15

### Added

- New `gitops_writeback_duration_seconds` and `gitops_lock_wait_duration_seconds`
  Prometheus histograms (label `app`) to surface slow or contended git write-backs
  to GitOps repositories — the first measures how long a write-back holds the
  per-repository lock (clone/commit/push plus retries), the second how long a
  deployment waits to acquire it.

### Changed

- Enrich deployment-failure reasons with the actual root cause from ArgoCD's live
  resource tree. When a rollout fails — both "not available" and "not healthy" —
  the task status reason now surfaces the failing pod's condition (e.g. an
  `ImagePullBackOff`/`ErrImagePull` or crash-loop message), which the previous
  top-level resource summary never carried, alongside the existing failed-hook and
  terminal sync-operation diagnostics. No new stored data — the existing
  `status_reason` is simply more actionable, so no database migration is required.
- Speed up GitOps write-backs by detecting whether the override file changed with a
  targeted single-file comparison instead of scanning the entire working tree. On
  large GitOps repositories this markedly reduces per-deployment commit latency,
  most noticeably when several deployments to the same repository run concurrently
  and each must wait its turn under the per-repository lock.
- Clone and fetch GitOps repositories shallowly (depth 1, no tags) instead of pulling
  full history. On a repository with a deep history (100k+ commits) a full clone could
  take minutes while holding the per-repository write-back lock, blocking every other
  deployment to that repository; the shallow clone caps this to seconds. Commit, push,
  retry/self-heal, and the persistent on-disk cache behave exactly as before.

### Fixed

- Return `500 Internal Server Error` instead of `404 Not Found` when looking up a
  task by id fails for a backend reason (e.g. the database is unreachable).
  Previously every error from the task lookup was reported as `404`, so a database
  outage masqueraded as a missing task — hiding the failure from metrics and
  alerting and leaking the raw backend error to the client. Genuine "no such task"
  (including a malformed task id) still returns `404`; the `500` response body no
  longer exposes internal error detail.
- Wait for in-flight WebSocket upgrades during graceful shutdown. The shutdown
  routine only tracked established connections, not handshakes still being
  negotiated, which left a data race between an in-progress upgrade and shutdown
  (surfaced by the race detector). Handshakes are now accounted for, so shutdown
  drains them cleanly. Shutdown also stops accepting new connections before
  draining the WebSocket goroutines, avoiding a rare shutdown-time panic when a
  new connection arrived mid-drain.
- Stop sending a stale "locked" WebSocket notification after a manual lock
  release. Releasing a manual lock during an active scheduled window suppresses
  that window for 15 minutes; when the timer expired the server always told
  clients the system was "locked" again, even if the scheduled window had ended
  in the meantime — leaving the Web UI showing a lockdown that was no longer in
  effect. It now re-notifies only when the system is genuinely still locked.
- Never show React-admin's built-in username/password login form. The Web UI
  authenticates only through a top-level Keycloak redirect, but the stock login
  form could still surface as a misleading fallback when Keycloak was
  misconfigured; it is now disabled outright.
- Keep the History page filters visible when there are no matching deployments.
  Previously, with no deployments in the default time window the empty-state
  message replaced the whole view, hiding the date-range and application
  filters so users had no way to widen the range.
- Report the correct final status in failure notifications. When a deployment
  failed (Argo CD unreachable, application not found), the stored task status
  was correct but the outgoing result notification still carried "in progress",
  so webhook consumers never saw the failure and Mattermost posted it as a new
  "started" message instead of a threaded result.
- Fail a deployment when a watcher-managed image is missing its image-tag
  annotation, instead of silently skipping the git write-back and reporting
  success. Previously an application whose `argo-watcher/managed-images` listed
  an image without a matching `*.helm.image-tag` annotation logged an error,
  wrote nothing to git, and still marked the deployment successful.
- Keep the task list responsive and populated when Argo CD is unreachable.
  Listing tasks performed a live Argo CD login check on every read, so a DNS or
  network outage made the list hang for the full API retry budget and then
  render empty — hiding task history that was sitting untouched in the state
  store. Listing now reads straight from the state backend; the Argo CD check is
  retained only on the deployment-creation path, which genuinely requires it.
- Show an explicit, retryable error in the Web UI when the task list fails to
  load, instead of leaving it stuck in the loading skeleton or rendering a
  misleading "no tasks" placeholder. Web UI requests are now bounded by a
  30-second client-side timeout, so a hung backend can no longer pin the table
  in its skeleton state indefinitely.

### Security

- Only expose the manual deploy-lock endpoints (`POST`/`DELETE
  /api/v1/deploy-lock`) when Keycloak is enabled. Without an authentication
  backend these state-changing endpoints were reachable unauthenticated,
  letting anyone able to reach the server freeze or release all deployments;
  they are now registered only when Keycloak is enabled, and the Web UI hides
  the manual lock toggle to match. The read-only lock status and scheduled
  lockdown are unaffected.
- Redact the authorization credential from the client's debug output. With debug
  mode enabled the client logged an equivalent cURL command that included the
  `Authorization` (JWT) and `ARGO_WATCHER_DEPLOY_TOKEN` header values in clear
  text, leaking the deploy credential into CI job logs and log aggregators. Those
  header values are now replaced with `<redacted>` while the header names remain
  visible for troubleshooting.

## [0.11.0] - 2026-07-13

### Added

- Detect and flag rollback deployments: when a task redeploys an image set that
  ran earlier for the same application (returning to a previous version), it is
  marked as a rollback. The task tables show a marker next to the status, and
  the task detail page links to the earlier task the deployment rolls back to.
- Expose `IsRollback` and `RollbackTargetId` as webhook notification template
  variables so alerts can highlight rollbacks.
- Cancel superseded deployments: when a new deployment is triggered while a
  previous in-progress one for the same application targets one of the same
  images, the older deployment is cancelled and marked with the new `cancelled`
  status instead of continuing to poll Argo CD until it times out. Matching on
  image name (not just the application) lets independent per-image deployments of
  the same application run concurrently without cancelling each other. The CLI
  client reports the cancellation and the status is filterable in the Web UI
  (#353).
- Per-task Argo CD refresh override: set `TASK_REFRESH=true`/`false` on the CLI
  client (or `refresh` in the task JSON) to override the server's instance-wide
  `ARGO_REFRESH_APP` default for a single deployment. Setting it to `false` for
  applications that never settle a refresh (e.g. one with a constantly
  reconciling CronJob) avoids the status check timing out (#334).
- New `argocd_refresh_duration_seconds` Prometheus histogram (label `app`) to
  surface slow or stuck Argo CD refreshes.
- Mattermost notification strategy (`MATTERMOST_ENABLED`, `MATTERMOST_URL`,
  `MATTERMOST_TOKEN`, `MATTERMOST_CHANNEL_ID`, `MATTERMOST_FORMAT`,
  `MATTERMOST_MENTION_AUTHOR`) alongside the generic webhook. Instead of one
  independent message per event, it posts the deployment start as a root channel
  post and the result as a thread reply, optionally prefixing `@<Author>` to
  notify the deploy author. Requires a Mattermost bot account with access to the
  target channel. The start-to-thread mapping is kept in memory, so a restart
  mid-deployment or a multi-replica setup degrades gracefully to a regular
  channel post for the result (#460).

### Changed

- The CLI client now treats any unrecognized deployment status as terminal and
  exits with an error instead of polling in a tight loop. **Upgrade CLI clients
  to this version**: older clients do not understand the new `cancelled` status
  and will busy-loop against the server if one of their deployments is superseded
  (#353).
- Group and humanize server startup misconfiguration errors: missing required
  and invalid environment variables are now reported together in a single
  message listing every offending variable, so you can fix them all in one pass
  instead of one restart at a time.
- The CLI client now surfaces the server's response body on HTTP failures and,
  on `401`/`403`, hints which token variables govern authentication
  (`ARGO_WATCHER_DEPLOY_TOKEN` / `BEARER_TOKEN`), replacing the previous
  status-code-only message.
- `BEARER_TOKEN` can now be set to the raw JWT with no `Bearer ` prefix, so the
  value is maskable as a GitLab CI variable (the space in `Bearer ` blocked
  masking). The `Bearer <jwt>` form is still accepted for backward
  compatibility — the client strips the prefix before sending.
- Update backend and frontend dependencies to their latest releases. The bundled
  web UI now runs on React 19 and Material UI 9, and building from source
  requires Go 1.26.
- Notify the Web UI when a scheduled lockdown window automatically begins or
  ends. Previously only manual lock/unlock pushed live updates, so a UI opened
  before a scheduled window started never showed the lockdown banner without a
  page refresh; connected clients are now notified within about a minute (#302).
- Release images now publish a single multi-arch manifest tag
  (`ghcr.io/shini4i/argo-watcher:<tag>` and the `-client` image) instead of
  separate per-architecture `-amd64`/`-arm64` tags; pull the plain tag going
  forward. Each published image now also ships an attached SBOM.
- Harden the GitOps write-back against concurrent writers on a shared repo: the
  retry now uses a jittered capped-exponential backoff (fast early retries win a
  push race) instead of a fixed 2s delay, and the default `GIT_MAX_ATTEMPTS` is
  raised from 3 to 5. A task superseded by a newer deployment for the same
  application now aborts its write-back (re-checked before every attempt) rather
  than committing a stale image tag, so the larger retry budget cannot let an
  older deployment overwrite a newer one.
- Switch server and mock logging from zerolog to Go's standard library
  `log/slog`. Log output is still JSON on stderr, but level names are now
  uppercase (e.g. `INFO`), the message field key is `msg` (previously
  `message`), timestamps carry nanosecond precision, and durations are reported
  in nanoseconds — update any log processing that keys on the old field names or
  values. `LOG_LEVEL` still accepts `debug`/`info`/`warn`/`error` (default
  `info`); the previously-accepted, undocumented `disabled` value is no longer
  recognized and now falls back to `info`.

### Fixed

- Retry transient failures (network errors or `5xx` responses) up to 3 times
  with a 2-second backoff while the CLI client polls the server for deployment
  status, instead of aborting the pipeline on the first blip. Terminal failures
  (`4xx`, invalid tokens, malformed responses) still fail fast, and task
  submission is not retried (#217).
- Enforce the deployment timeout (`DEPLOYMENT_TIMEOUT` / per-task timeout) as a
  real wall-clock deadline instead of a fixed number of status-check attempts.
  When the Argo CD API responded slowly, a rollout could previously run well
  past its configured timeout; the deadline now also cancels in-flight Argo CD
  API calls, so a deployment can no longer overrun the configured duration
  (#304).
- Reject invalid or unauthorized tokens with `401 Unauthorized` and an
  actionable reason instead of `500 Internal Server Error`, and distinguish a
  missing token from an invalid one in the `401` response.

## [0.10.7] - 2026-06-30

### Fixed

- Fix a Keycloak redirect loop that appeared *after* a successful login, where
  the browser bounced between the app and the Keycloak login page without ever
  settling. The login callback is now processed during app startup, before the
  router runs its initial redirect, so the authorization code is no longer
  discarded. Keycloak-less deployments are unaffected and continue to render
  immediately.

## [0.10.6] - 2026-06-30

### Added

- Publish `llms.txt` and `llms-full.txt` on the documentation site, following
  the [llmstxt.org](https://llmstxt.org/) standard, so AI agents can discover
  and consume the docs.

### Fixed

- Fix an infinite redirect loop on Keycloak-protected instances where users who
  already had a valid session were bounced between the app and the Keycloak
  login/logout pages, and were sometimes silently logged out. The login flow now
  authenticates through a top-level redirect (`login-required`) instead of a
  cross-site silent iframe, whose third-party cookies modern browsers strip.

### Security

- Update dependencies to clear all open Dependabot advisories. Backend: bump
  `go-git` to 5.19.1 (malformed-object DoS, crafted-repo `.git` write, SSH
  argument escaping) and `quic-go` to 0.60.0 (HTTP/3 QPACK memory exhaustion).
  Frontend: bump `react-router` to 6.30.4 (protocol-relative open redirect),
  pin `dompurify` to 3.4.11 (sanitization-bypass advisories), and bump `vite`
  to 7.3.6 along with the transitive `esbuild`, `form-data`, `@babel/core`,
  `js-yaml`, and `ws` packages.

## [0.10.5] - 2026-06-12

### Added

- `GIT_OP_TIMEOUT` (default `90s`): per-attempt wall-clock budget for one
  clone + update cycle in the GitOps updater.
- `GIT_MAX_ATTEMPTS` (default `3`): total git update attempts (initial +
  retries) before giving up. The final attempt invalidates the on-disk cache
  and performs a fresh clone, so a poisoned cache self-heals without operator
  intervention.
- Dedicated `Security` CI workflow running gosec, govulncheck, Trivy (backend +
  frontend dependency vulnerabilities), and TruffleHog (secret scan).
- Nuclei DAST job that builds the shipped artifact, runs it, and scans the live
  HTTP surface (API and served frontend) with a passive template sweep and
  active OpenAPI-seeded fuzzing; fails the build on medium-or-higher findings
  and uploads results to the code-scanning dashboard.
- `Workflow Audit` CI workflow running zizmor against the GitHub Actions
  definitions.
- Local TruffleHog pre-commit hook so secrets never reach a commit.
- Keycloak-based end-to-end auth tests: a real Keycloak (docker-compose
  `integration` profile, imported from a test realm) verifies that only
  privileged-group users can set or release the deploy lock.
- A Keycloak-enabled nuclei DAST pass that fuzzes the authenticated API surface
  with a privileged token.

### Changed

- **Breaking:** Replaced the GitOps updater's single total wall-clock timeout
  with a retry-based model. A git update is now bounded per attempt
  (`GIT_OP_TIMEOUT`) and retried up to `GIT_MAX_ATTEMPTS` times, instead of
  sharing one total budget across clone + commit + push + race recovery. The
  worst-case wall clock is `GIT_OP_TIMEOUT × GIT_MAX_ATTEMPTS` plus inter-attempt
  backoff.
- Hardened all GitHub Actions workflows: job-scoped least-privilege
  permissions, `persist-credentials: false` on checkouts, and every third-party
  action pinned to a commit SHA.
- Renamed the test workflow from `run-tests-and-sonar-scan.yml` to
  `run-tests.yml` (it no longer references Sonar).
- Added `govulncheck`, `trivy`, `trufflehog`, and `zizmor` to the Nix devshell.

### Deprecated

- `GIT_TIMEOUT`: superseded by `GIT_OP_TIMEOUT`. When `GIT_TIMEOUT` is set and
  `GIT_OP_TIMEOUT` is not, the legacy value is used directly as `GIT_OP_TIMEOUT`
  (1:1 mapping, preserving the original per-call budget) and a deprecation
  warning is logged. Set `GIT_OP_TIMEOUT` explicitly to silence it.

### Removed

- **Breaking:** `EXTRA_PUSH_RACE_MARKERS` and the substring-based push-race
  error detection it extended. Push-race recovery is now handled by the retry
  loop and cache self-heal rather than error-message matching.

### Security

- Bumped `golang.org/x/crypto` to `v0.53.0`, resolving 7 vulnerabilities
  (GO-2026-5013, GO-2026-5015 and others) reachable through the SSH push path
  and surfaced by the new govulncheck gate.
- Bumped the Go toolchain to `1.25.11`, resolving a `net/textproto` standard
  library vulnerability present in `go1.25.9`.

[Unreleased]: https://github.com/shini4i/argo-watcher/compare/v1.9.1...HEAD
[1.9.1]: https://github.com/shini4i/argo-watcher/compare/v1.9.0...v1.9.1
[1.9.0]: https://github.com/shini4i/argo-watcher/compare/v1.8.1...v1.9.0
[1.8.1]: https://github.com/shini4i/argo-watcher/compare/v1.8.0...v1.8.1
[1.8.0]: https://github.com/shini4i/argo-watcher/compare/v1.7.0...v1.8.0
[1.7.0]: https://github.com/shini4i/argo-watcher/compare/v1.6.0...v1.7.0
[1.6.0]: https://github.com/shini4i/argo-watcher/compare/v1.5.2...v1.6.0
[1.5.2]: https://github.com/shini4i/argo-watcher/compare/v1.5.1...v1.5.2
[1.5.1]: https://github.com/shini4i/argo-watcher/compare/v1.5.0...v1.5.1
[1.5.0]: https://github.com/shini4i/argo-watcher/compare/v1.4.3...v1.5.0
[1.4.3]: https://github.com/shini4i/argo-watcher/compare/v1.4.2...v1.4.3
[1.4.2]: https://github.com/shini4i/argo-watcher/compare/v1.4.1...v1.4.2
[1.4.1]: https://github.com/shini4i/argo-watcher/compare/v1.4.0...v1.4.1
[1.4.0]: https://github.com/shini4i/argo-watcher/compare/v1.3.0...v1.4.0
[1.3.0]: https://github.com/shini4i/argo-watcher/compare/v1.2.0...v1.3.0
[1.2.0]: https://github.com/shini4i/argo-watcher/compare/v1.1.1...v1.2.0
[1.1.1]: https://github.com/shini4i/argo-watcher/compare/v1.1.0...v1.1.1
[1.1.0]: https://github.com/shini4i/argo-watcher/compare/v1.0.0...v1.1.0
[1.0.0]: https://github.com/shini4i/argo-watcher/compare/v0.15.0...v1.0.0
[0.15.0]: https://github.com/shini4i/argo-watcher/compare/v0.14.0...v0.15.0
[0.14.0]: https://github.com/shini4i/argo-watcher/compare/v0.13.0...v0.14.0
[0.13.0]: https://github.com/shini4i/argo-watcher/compare/v0.12.2...v0.13.0
[0.12.2]: https://github.com/shini4i/argo-watcher/compare/v0.12.1...v0.12.2
[0.12.1]: https://github.com/shini4i/argo-watcher/compare/v0.12.0...v0.12.1
[0.12.0]: https://github.com/shini4i/argo-watcher/compare/v0.11.0...v0.12.0
[0.11.0]: https://github.com/shini4i/argo-watcher/compare/v0.10.7...v0.11.0
[0.10.7]: https://github.com/shini4i/argo-watcher/compare/v0.10.6...v0.10.7
[0.10.6]: https://github.com/shini4i/argo-watcher/compare/v0.10.5...v0.10.6
[0.10.5]: https://github.com/shini4i/argo-watcher/compare/v0.10.4...v0.10.5
