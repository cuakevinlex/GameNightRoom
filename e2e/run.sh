#!/usr/bin/env sh
# Runs the browser end-to-end tests with nothing installed but Docker:
# builds the app image, starts it, and runs Playwright (in its own image) against it.
#
#   ./e2e/run.sh                 # all tests
#   ./e2e/run.sh -g "hard quiz"  # extra args go to `playwright test`
set -eu
cd "$(dirname "$0")/.."

# The Playwright image must match the @playwright/test version in package.json,
# so read it from there. Dependabot then only has to bump package.json.
PW_VERSION=$(sed -n 's/.*"@playwright\/test": *"\([^"]*\)".*/\1/p' e2e/package.json)
[ -n "$PW_VERSION" ] || { echo "can't read @playwright/test version from e2e/package.json" >&2; exit 1; }
PW_IMAGE=mcr.microsoft.com/playwright:v${PW_VERSION}-noble
NET=gamenight-e2e
APP=gamenight-e2e-app

docker build -q -t "$APP" . >/dev/null
docker network create "$NET" >/dev/null 2>&1 || true
docker rm -f "$APP" >/dev/null 2>&1 || true
docker run -d --name "$APP" --network "$NET" "$APP" >/dev/null
cleanup() {
  docker rm -f "$APP" >/dev/null 2>&1 || true
  docker network rm "$NET" >/dev/null 2>&1 || true
}
trap cleanup EXIT

docker run --rm --init --ipc=host --network "$NET" \
  -u "$(id -u):$(id -g)" -e HOME=/tmp -e CI="${CI:-}" \
  -e BASE_URL="http://$APP:8000" \
  -v "$PWD/e2e:/e2e" -w /e2e \
  "$PW_IMAGE" \
  sh -c 'npm ci --no-audit --no-fund --loglevel=error && npx playwright test "$@"' -- "$@"
