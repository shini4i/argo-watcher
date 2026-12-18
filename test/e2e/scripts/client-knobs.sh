#!/usr/bin/env bash
# One real deploy through cmd/client with knobs no other phase covers.
# TASK_REFRESH=false (issue #334) must still reach "deployed" (exit 0).
# DEBUG=true must never print the deploy token: this output lands in CI job logs.
# Usage: client-knobs.sh [app] [tag]
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=./lib.sh
. "${here}/lib.sh"

APP="${1:-app1}"
# Any tag the fixture image actually has works — the assertions are the client's
# exit code and its debug output, not a specific tag transition. v1.10.2 matches
# the smoke tag so this phase is a no-op write-back if it runs after smoke.
TAG="${2:-v1.10.2}"

bin_dir="$(mktemp -d)"
trap 'rm -rf "$bin_dir"' EXIT
build_client "$bin_dir" || die "client build failed"

require_app_synced "$APP"
wait_service || die "argo-watcher never answered on ${AW_URL}"

echo "deploying ${APP} -> ${IMAGE}:${TAG} with TASK_REFRESH=false DEBUG=true"

# Capture combined output AND exit code: the exit code is the TASK_REFRESH
# assertion, the output is the DEBUG no-leak assertion.
set +e
out=$(run_client "$APP" "$TAG" \
  ARGO_WATCHER_DEPLOY_TOKEN="$DEPLOY_TOKEN" \
  TASK_REFRESH="false" \
  DEBUG="true")
rc=$?
set -e
echo "$out"

if [[ "$rc" -eq 0 ]]; then
  ok "TASK_REFRESH=false deploy reached 'deployed' (exit 0)"
else
  bad "client exited ${rc} with TASK_REFRESH=false (did not reach 'deployed')"
fi

if grep -qF "Got the following configuration:" <<<"$out"; then
  ok "DEBUG=true printed the client configuration"
else
  bad "DEBUG=true did not print the client configuration"
fi
if grep -qF "$DEPLOY_TOKEN" <<<"$out"; then
  bad "deploy token leaked verbatim into client output"
else
  ok "deploy token value never appears in client output"
fi

phase_end CLIENT-KNOBS
