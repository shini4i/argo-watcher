# GitOps Updater

Argo Watcher can commit image-tag changes to your GitOps repository itself, replacing Argo CD Image Updater. The commit happens as part of the deployment, so there is no scan interval to wait through — which is what makes it faster when many images are in play.

Already on Argo CD Image Updater? See [Migrating from Argo CD Image Updater](#migrating-from-argo-cd-image-updater).

## Prerequisites

A working [installation](install.md), plus:

1. **A credential the client can present.** An **application deploy token** (recommended, see [Application deploy tokens](#application-deploy-tokens)), a **JWT** (see [JWT configuration](#jwt-configuration)) stored under the `JWT_SECRET` key of the Argo Watcher secret, or an arbitrary string under `ARGO_WATCHER_DEPLOY_TOKEN`. Without a valid credential the write-back is skipped, and the deployment fails blaming the image instead ([why](../operations/troubleshooting.md#image-tag-is-never-committed-write-back-skipped)).
2. **An SSH key with write access** to the GitOps repository, stored in a Kubernetes secret (the chart reads the `sshPrivateKey` key by default).
3. **Chart values pointing at that key:**

    ```yaml
    updater:
      sshSecretName: "argo-watcher-ssh"
      commitAuthor: "Argo Watcher"
      commitEmail: "argo-watcher@example.com"
    ```

    The chart also mounts a `ssh_known_hosts` file and points `SSH_KNOWN_HOSTS` at it. Host key verification is on, so a host missing from it fails the push — add yours via `updater.extraKnownHosts` or `updater.knownHostsConfigMap`.

## Application configuration

Argo Watcher reads annotations on the Argo CD `Application` resource. The minimum is:

```yaml
metadata:
  annotations:
    argo-watcher/managed: "true"
    argo-watcher/managed-images: "app=registry.example.com/group-name/project-name"
    argo-watcher/app.helm.image-tag: "app.image.tag"
```

- `managed` enables write-back for this application.
- `managed-images` maps an alias (`app`) to a full image name; comma-separate several.
- `<alias>.helm.image-tag` is the Helm value path the new tag is written to.

Every annotation is listed in the [annotations reference](../reference/annotations.md).

!!! warning
    An image is associated with **every** alias sharing its name, so two aliases pointing at the same image cannot use different release strategies.

### Multi-source applications

For an application built from `spec.sources` (plural), name the write-back target explicitly:

```yaml
metadata:
  annotations:
    argo-watcher/managed: "true"
    argo-watcher/managed-images: "app=registry.example.com/group-name/project-name"
    argo-watcher/app.helm.image-tag: "app.image.tag"
    argo-watcher/write-back-repo: "git@github.com:example/gitops.git"
    argo-watcher/write-back-branch: "main"
    argo-watcher/write-back-path: "sandbox/charts/demo"
```

!!! warning
    `write-back-repo`, `write-back-branch` and `write-back-path` are honored **only** for multi-source applications. On a single-`spec.source` application they are silently ignored — the repo, branch and path come from the application's own source, and only `write-back-filename` is still read.

The override file name is derived from the application name, so application `Demo` gets:

```text
sandbox/charts/demo/.argocd-source-demo.yaml
```

Argo Watcher rewrites only the `helm.parameters` entries it manages, leaving the rest of the file alone. That matters when `argo-watcher/write-back-filename` points at a file you also maintain.

The write-back fails when:

- the branch is `HEAD`: Argo Watcher needs a branch name to push to, in `spec.source.targetRevision` or, for a multi-source application, in `write-back-branch`;
- the tag is not a valid image tag (`[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}`, optionally followed by `@sha256:<digest>`), or the task gives one image two different tags;
- the file resolves through a symlink to a path outside the repository, or is a symlink to a missing file.

### Inline write-back

Instead of an override file, Argo Watcher can write the tag straight into the `Application` manifest's `spec.source.helm.valuesObject`. Opt in per application:

```yaml
metadata:
  annotations:
    argo-watcher/managed: "true"
    argo-watcher/managed-images: "app=registry.example.com/group-name/project-name"
    argo-watcher/write-back-mode: "inline"
    argo-watcher/write-back-repo: "git@github.com:example/apps.git"
    argo-watcher/write-back-branch: "main"
    argo-watcher/write-back-path: "apps"
    argo-watcher/write-back-filename: "demo.yaml"
```

The four location annotations are required and name the file that holds this `Application` manifest — normally in your app-of-apps repository. Use `.` as the path for the repository root. `<alias>.helm.image-tag` is not used.

Argo Watcher refreshes only the deployed application, so the parent that syncs this manifest must notice the commit on its own. Point a Git webhook at Argo CD for that repository; otherwise the rollout waits for the parent's next poll (`timeout.reconciliation` in `argocd-cm`), which can outlast the client's `TASK_TIMEOUT`.

Then mark each field to update with a line comment. `<app>` is the Application's `metadata.name` and `<alias>` an alias from `managed-images`:

```yaml
spec:
  source:
    helm:
      valuesObject:
        image:
          tag: 1.4.2 # {"$argo-watcher": "demo:app"}
```

On deploy, Argo Watcher replaces only the marked value. Every other byte of the file, comments and formatting included, stays as it is, and the result is re-parsed to prove nothing else changed. Several `Application` documents may share one file: each application only touches the fields marked with its own name.

The write-back fails, naming the cause, when:

- `write-back-branch` is `HEAD` instead of a branch name;
- the file is missing, or resolves through a symlink to a path outside the repository;
- no field in the file is marked for the application and alias;
- a marker for the application sits on a key or a collection;
- the application has no valid marker and another marker in the file is not valid JSON (such a marker names no application, so with a valid marker present it is only logged as a warning);
- the tag is not a valid image tag (`[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}`), or the task gives one image two different tags;
- the marked value carries an anchor or explicit tag, sits inside an anchored collection, is an alias, a block or multi-line scalar, or a quoted string with escape sequences.

A tag that YAML would read as a number or boolean (`1.10`, `on`) is written quoted, so it stays a string.

!!! warning "Switching an existing application"
    Argo CD gives Helm parameters precedence over `valuesObject`, and that includes the ones in the `.argocd-source-<app>.yaml` override file. An application that used override mode still has its tag there, so it would keep rendering the old tag. Delete the application's managed entries from the override file (or the whole file, if Argo Watcher was its only writer) when you switch.

### Fire-and-forget mode

When the new image will not run on its own — an application containing only `CronJob` resources, for instance — annotate it:

```yaml
metadata:
  annotations:
    argo-watcher/fire-and-forget: "true"
```

Argo Watcher then commits the tag and marks the task `deployed` immediately, without monitoring the rollout.

### Custom commit messages

The default message is `argo-watcher(appName): update image tag`. Override it with a Go template in `COMMIT_MESSAGE_FORMAT`:

```yaml
extraEnvs:
  - name: COMMIT_MESSAGE_FORMAT
    value: >-
      argo-watcher({{.App}}): update image tag
      ID: {{.Id}}
      Author: {{.Author}}
      Images:
      {{range .Images}}{{.Image}}:{{.Tag}}
      {{end}}
```

The available fields are the same ones the [notification templates](notifications.md#template-variables) use.

## Application deploy tokens

An application deploy token is an opaque credential scoped to the applications it may deploy, issued and revoked from the Web UI. It is the recommended credential: unlike the shared deploy token it can be withdrawn individually, and unlike a JWT its scope is decided by the server rather than asserted by whoever mints it.

### Requirements

| Requirement | Why |
|---|---|
| `OIDC_ENABLED=true` | Issuing and revoking a token needs a privileged session, and honouring tokens an operator cannot enumerate or withdraw is the wrong default. Turning OIDC off stops the tokens working. |
| `STATE_TYPE=postgres` | A token outlives the process holding it and must be honoured by every replica. There is no in-memory equivalent. |
| Membership of `OIDC_PRIVILEGED_GROUPS` | Issuing, listing and revoking all require it. The list names who holds a credential for which applications, so reading it is as restricted as writing it. |

Where either of the first two is missing, a presented token is rejected `401` naming the setting at fault, rather than being ignored — a pipeline holding one is told why instead of watching its write-back get skipped.

### Issuing one

Open **Workspace controls → Deploy tokens → Manage**, then **Issue token**. A token is scoped to either:

- **a list of applications** — the usual choice, one token per pipeline;
- **application prefixes** — every application whose name starts with one, including those created later. This fits review environments with a random segment: `whatever-review-` covers `whatever-review-x7k2`. A prefix must end with `-`, so `whatever-` never covers `whateverprod`. Names and prefixes can be combined on one token; or
- **all applications** — the wildcard, covering every application present and future. This is the revocable, attributable equivalent of `ARGO_WATCHER_DEPLOY_TOKEN`.

!!! warning "A prefix covers names that do not exist yet"
    Anyone who can create an Argo CD Application whose name matches the prefix brings it into the token's scope. Do not give production applications a name that a review prefix also matches.

An optional expiry and a description round it out. The description is what the list shows, so name the pipeline that holds the token.

!!! warning
    The token is displayed **once**, in the dialog that creates it. Only its SHA-256 is stored, so a lost token cannot be recovered — revoke it and issue a new one.

### Using one

The token rides the same variable as a JWT, so nothing else in a pipeline changes:

```bash
export BEARER_TOKEN="awt_..."
```

The server routes on the `awt_` prefix every token carries, and hands anything else to the JWT parser. `Authorization` is deliberately the header it travels in: Go's HTTP client strips that header when a redirect crosses to another host, which it does not do for a custom one.

### Revoking one

**Revoke** in the same table. It takes effect on the token's next use — there is no cache to wait out. The row stays, so the record of who issued the token and when it was withdrawn survives.

### Choosing between the three credentials

| | Application deploy token | JWT | Shared deploy token |
|---|---|---|---|
| Scope | set by the server at issue time | asserted by the minter via `allowed_apps` and `allowed_app_prefixes` | every application |
| Revocable individually | yes, immediately | no, not before `exp` | no |
| Attributed to an issuer | yes | no | no |
| Needs OIDC + Postgres | yes | no | no |
| Survives a leak of the signing secret | n/a — there is none | no, rotate `JWT_SECRET` | no, rotate the token |

## JWT configuration

JWT is the recommended credential: unlike the shared deploy token, each pipeline can hold its own, with an expiry.

### The signing secret

`JWT_SECRET` is a symmetric HMAC key you generate once and store in the Argo Watcher secret:

```bash
openssl rand -base64 32
```

!!! warning
    Anyone holding this value can mint deployment tokens. Keep it in the Kubernetes secret only, never in Git, and rotate it if it leaks.

### Claims

```json
{
  "sub": "argo-watcher-client",
  "cluster": "prod",
  "allowed_apps": ["app1", "app2"],
  "allowed_app_prefixes": ["app1-review-"],
  "iat": 1773352800,
  "exp": 1804888800
}
```

| Claim | Validated | Notes |
|---|---|---|
| `exp` | Yes | **Required.** A token without it is rejected. A 30-second tolerance for clock skew applies here too, so a token stays usable that long past its expiry. |
| `iat` | Yes | An `iat` more than 30 seconds in the future is rejected. `date +%s` gives you the current value. |
| `nbf` | Yes | Optional; when present, the same 30-second tolerance applies. |
| `iss` | Only if `JWT_ISSUER` is set | Must equal it exactly. |
| `aud` | Only if `JWT_AUDIENCE` is set | A list matches when it contains the configured value. |
| `sub` | No | Informational — service or team name. |
| `cluster` | No | Informational. |
| `allowed_apps` | When present | A list of application names the token may deploy. **A token omitting the claim still authorizes every application**, so an existing fleet is unaffected; one that carries it is confined to what it names. An entry of `"*"` authorizes every application; it is matched whole, so `"app*"` is a literal name, not a pattern — use `allowed_app_prefixes` for that. See the caveat below. |
| `allowed_app_prefixes` | When present | A list of name prefixes. The token also covers every application whose name starts with one. It confines the token just as `allowed_apps` does, and the two combine: either matching is enough. Each prefix must end with `-` after at least one segment; a token carrying `""`, `"-"` or `"app"` is rejected rather than read as covering everything. |


!!! warning "`allowed_apps` and `allowed_app_prefixes` are a self-restriction, not a boundary"
    The claim is written by whoever mints the token, so anyone holding `JWT_SECRET` can name any application. It limits the blast radius of a **minted token** leaking out of one pipeline; it is no defence against the secret itself leaking, for which only rotation helps. Where you need a scope the holder cannot assert, use an [application deploy token](#application-deploy-tokens) — its scope is a server-side column.

    Setting the claim on a token that previously relied on it being ignored will now confine that token. Check your pipelines before rolling it out.

### Binding a token to this server

`JWT_SECRET` alone says nothing about *who* minted a token. Where the same secret is reused across a CI estate, another system's tokens are valid deploy credentials here. Set `JWT_ISSUER`, `JWT_AUDIENCE`, or both on the server to require that a token names this deployment.

Both are unchecked while unset, so an existing fleet is unaffected. Once set they are strict — a token that omits the claim is rejected, not passed — which fixes the rollout order:

1. Update every pipeline to mint tokens carrying the claim.
2. Wait until no token minted without it is still in use (they last until their `exp`).
3. Set the variable on the server.

Doing it the other way round rejects every token in flight at once.

### Minting a token

With [jwt-cli](https://github.com/mike-engel/jwt-cli):

```bash
jwt encode \
  --secret="YOUR_JWT_SECRET" \
  '{"sub":"argo-watcher-client","cluster":"prod","allowed_apps":["app1"],"iat":1773352800,"exp":1804888800}'
```

Add `"iss"` and `"aud"` to the payload when the server is configured to require them.

## Pipeline configuration

Pass the credential to the client:

```bash
# An application deploy token (recommended) or a JWT. The raw token, with no
# "Bearer " prefix, so CI can mask it.
export BEARER_TOKEN="awt_your_application_deploy_token"

# Or the deploy token
export ARGO_WATCHER_DEPLOY_TOKEN=your_deploy_token
```

The [installation guide](install.md#run-the-client-in-ci) has complete pipeline examples.

!!! warning
    Only the tag's format is checked, not that it exists. A tag that does not exist in the registry is committed anyway, and the deployment then fails on the pull.

## Batch write-back

By default each application's write-back takes a per-repository lock and clones, commits, and pushes on its own. When many applications deploy to the **same** repository at once, that serialized tail can reach minutes.

Batch mode coalesces write-backs to one repository into a single clone and push:

```yaml
extraEnvs:
  - name: GIT_BATCH_WRITEBACK
    value: "true"
  - name: GIT_BATCH_MAX_SIZE   # optional, default 20
    value: "20"
```

Batching is contention-driven, so it costs nothing when there is no contention: a write-back for an idle repository flushes immediately, while ones arriving during an in-flight flush are queued and flushed together as soon as it completes. Each flush makes **one commit per application** — preserving per-app history and `COMMIT_MESSAGE_FORMAT` — followed by a single push. `GIT_BATCH_MAX_SIZE` bounds one flush; the rest carries into the next.

Correctness is unchanged. By default each application writes its own `.argocd-source-<app>.yaml`, and in inline mode only the fields marked with its own name. Applications that share an override file through `write-back-filename` must use different Helm parameter names, with or without batching, or they overwrite each other's values. A misconfigured application fails alone; a superseded deployment is dropped from the batch rather than committing a stale tag; and a push that loses a race re-clones onto the new tip and re-applies, exactly as the serialized path does. `GIT_OP_TIMEOUT` and `GIT_MAX_ATTEMPTS` apply to the batch as a whole. With multiple replicas each coalesces its own write-backs, and the Postgres advisory lock still serializes pushes between them.

Watch `gitops_batch_size` to see whether batching is doing anything: a distribution clustered at `1` means there is no contention to collapse.

!!! warning
    A graceful shutdown stops retries at the next boundary but never interrupts the attempt in flight, and that attempt is bounded by `GIT_OP_TIMEOUT` (90s default) rather than the 25s shutdown budget. Keep `GIT_OP_TIMEOUT` under 25s if queued commits should land instead of being abandoned on restart. A clean drain still says nothing about the task's final **status** — see [Tasks stay "in progress" after a server restart](../operations/troubleshooting.md#tasks-stay-in-progress-after-a-server-restart).

## Migrating from Argo CD Image Updater

**1. Remove the Image Updater annotations:**

```yaml
argocd-image-updater.argoproj.io/image-list: app=registry.example.com/group-name/project-name
argocd-image-updater.argoproj.io/app.update-strategy: latest
argocd-image-updater.argoproj.io/app.helm.image-name: app.image.repository
argocd-image-updater.argoproj.io/app.helm.image-tag: app.image.tag
argocd-image-updater.argoproj.io/app.allow-tags: regexp:^\d{7}-stage
```

**2. Add the Argo Watcher ones:**

```yaml
argo-watcher/managed: "true"
argo-watcher/managed-images: "app=registry.example.com/group-name/project-name"
argo-watcher/app.helm.image-tag: "app.image.tag"
```

**3. Add the client step** and its credential to the pipeline (see [Pipeline configuration](#pipeline-configuration)).

**4. Test on a non-production application** before rolling out to the rest.
