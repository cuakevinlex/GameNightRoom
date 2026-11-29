#!/usr/bin/env sh
# Runs the browser end-to-end tests with nothing installed but Docker:
# builds the app image, starts it, and runs Playwright (in its own image) against it.
#
#   ./e2e/run.sh                 # all tests
#   ./e2e/run.sh -g "hard quiz"  # extra args go to `playwright test`
set -eu
cd "$(dirname "$0")/.."

PW_IMAGE=mcr.microsoft.com/playwright:v1.49.1-noble # keep in step with e2e/package.json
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
