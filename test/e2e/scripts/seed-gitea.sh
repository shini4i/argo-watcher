#!/usr/bin/env bash
# Seed Gitea for the e2e lab and wire argo-watcher's SSH write-back:
#   1. create org `e2e` + public repo `gitops`, push the fixture chart (HTTP)
#   2. generate an SSH keypair; register the public key as a write deploy key
#   3. store the private key in Secret argo-watcher/argo-watcher-ssh
#   4. capture Gitea's SSH host keys into ConfigMap argo-watcher/e2e-ssh-known-hosts
#
# Argo reads the repo over HTTP (public, no creds); argo-watcher writes back over
# SSH with the deploy key. Idempotent: safe to re-run.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=./lib.sh
. "${here}/lib.sh"

# known_hosts entry label for Gitea SSH. Bracketed [host]:port form because
# Gitea's rootless SSH binds 2222 (non-standard). Must match the host:port in
# the write-back-repo annotation in fixtures/application.yaml.tmpl.
SSH_HOST="[gitea-ssh.gitea.svc.cluster.local]:2222"

chart_src="${E2E_DIR}/fixtures/chart"
ffcron_src="${E2E_DIR}/fixtures/fire-and-forget-chart"
multiimage_src="${E2E_DIR}/fixtures/multi-image"
rollout_src="${E2E_DIR}/fixtures/rollout-chart"
inline_src="${E2E_DIR}/fixtures/inline"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# --- wait for the Gitea API --------------------------------------------------
gitea_ready() {
  curl -sf -m 3 -u "${GITEA_ADMIN}:${GITEA_PW}" "${GITEA_API}/version" >/dev/null 2>&1
}
retry 30 1 gitea_ready || die "gitea API never became ready on ${GITEA_URL}"

gapi() { curl -sf -m 10 -u "${GITEA_ADMIN}:${GITEA_PW}" -H 'Content-Type: application/json' "$@"; }

# --- org + repo (ignore "already exists") ------------------------------------
gapi -X POST "${GITEA_API}/orgs" -d "{\"username\":\"${GITEA_ORG}\"}" >/dev/null 2>&1 || true
gapi -X POST "${GITEA_API}/orgs/${GITEA_ORG}/repos" \
  -d "{\"name\":\"${GITEA_REPO}\",\"private\":false,\"auto_init\":false}" >/dev/null 2>&1 || true

# --- SSH keypair (RSA PEM: parsed by go-git without surprises) ---------------
ssh-keygen -t rsa -b 4096 -m PEM -N '' -C 'argo-watcher-e2e' -f "${work}/id_rsa" >/dev/null

# register public key as a WRITE deploy key (delete stale one first)
for id in $(gapi "${GITEA_API}/repos/${GITEA_ORG}/${GITEA_REPO}/keys" | jq -r '.[]|select(.title=="argo-watcher")|.id' 2>/dev/null); do
  gapi -X DELETE "${GITEA_API}/repos/${GITEA_ORG}/${GITEA_REPO}/keys/${id}" >/dev/null 2>&1 || true
done
gapi -X POST "${GITEA_API}/repos/${GITEA_ORG}/${GITEA_REPO}/keys" \
  -d "{\"title\":\"argo-watcher\",\"read_only\":false,\"key\":\"$(cat "${work}/id_rsa.pub")\"}" >/dev/null

# --- push the fixture chart over HTTP ----------------------------------------
git -C "$work" init -q -b main
mkdir -p "${work}/chart"
cp -r "${chart_src}/." "${work}/chart/"
# Vendor the `app` dependency into the disposable repo so ArgoCD's repo-server
# renders it without needing network access at sync time. The resolved chart is
# committed only here (ephemeral Gitea), never in the argo-watcher repo.
helm dependency update "${work}/chart" >/dev/null
# CronJob chart for the fire-and-forget fixture (ffapp); no subchart deps, pushed
# as-is (its image tag is a Helm value argo-watcher writes back).
mkdir -p "${work}/fire-and-forget-chart"
cp -r "${ffcron_src}/." "${work}/fire-and-forget-chart/"
# Two-image umbrella for the multi-image fixture (multiapp); vendor its `app`
# dependency the same way as the main chart.
mkdir -p "${work}/multi-image"
cp -r "${multiimage_src}/." "${work}/multi-image/"
helm dependency update "${work}/multi-image" >/dev/null
# Rollout chart for the accept-suspended fixture (suspendapp); no subchart deps,
# so it is pushed as-is (no helm dependency update).
mkdir -p "${work}/rollout-chart"
cp -r "${rollout_src}/." "${work}/rollout-chart/"
# Application manifests for the inline-write-back fixture (inline-apps parent);
# plain YAML, edited in place by argo-watcher.
mkdir -p "${work}/inline"
cp -r "${inline_src}/." "${work}/inline/"
git -C "$work" -c user.name=seed -c user.email=seed@e2e add chart fire-and-forget-chart multi-image rollout-chart inline
git -C "$work" -c user.name=seed -c user.email=seed@e2e commit -qm 'seed fixture chart, fire-and-forget, multi-image and rollout charts, and inline apps'
git -C "$work" push -q --force "$GITOPS_REPO_URL" main

# --- k8s secret (private key) + known-hosts configmap ------------------------
kubectl create namespace "$NS_AW" --dry-run=client -o yaml | kubectl apply -f -
kubectl -n "$NS_AW" create secret generic argo-watcher-ssh \
  --from-file=sshPrivateKey="${work}/id_rsa" \
  --dry-run=client -o yaml | kubectl apply -f -

# Read Gitea's SSH host keys from the pod (its Go SSH server does not answer ssh-keyscan
# cleanly from outside the cluster). Gitea serves one key per type and the client may
# negotiate any of them, so all are pinned under the in-cluster hostname argo-watcher uses.
gitea_pod="$(kubectl -n "$NS_GITEA" get pod -l app.kubernetes.io/name=gitea -o name | head -1)"
hostkeys="$(kubectl -n "$NS_GITEA" exec "$gitea_pod" -- sh -c 'cat /data/ssh/gitea.*.pub')"
[[ -n "$hostkeys" ]] || die "failed to read gitea host keys"
known_hosts="$(printf '%s\n' "$hostkeys" | awk -v host="$SSH_HOST" 'NF { print host, $0 }')"
kubectl -n "$NS_AW" create configmap e2e-ssh-known-hosts \
  --from-literal=ssh_known_hosts="$known_hosts" \
  --dry-run=client -o yaml | kubectl apply -f -

echo "seeded ${GITEA_ORG}/${GITEA_REPO}, deploy key + ssh secret + known-hosts ready"
