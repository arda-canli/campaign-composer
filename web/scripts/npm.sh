#!/bin/sh
# Runs npm for the web app (D-019): with the local npm when there is a usable
# one, otherwise in a Node container, so `make test` needs no local Node.
#
#   scripts/npm.sh            only make sure the dependencies are installed
#   scripts/npm.sh test       install if needed, then `npm test`
#   scripts/npm.sh run lint   install if needed, then `npm run lint`
set -eu

web="$(cd "$(dirname "$0")/.." && pwd)"

# "Usable" means Node 22 or newer: the toolchain (Vite 8, Vitest 5) needs it.
if command -v npm >/dev/null 2>&1 && node -e 'process.exit(Number(process.versions.node.split(".")[0]) >= 22 ? 0 : 1)' 2>/dev/null; then
  cd "$web"
  # Install only when the lockfile is newer than what is installed, so a warm
  # tree does not pay for `npm ci` (which deletes node_modules) on every run.
  # A task worktree links node_modules to the main checkout's: `npm ci` there
  # would delete the main checkout's install, so a linked tree is used as is.
  if [ -L node_modules ]; then
    :
  elif [ ! -f node_modules/.package-lock.json ] || [ package-lock.json -nt node_modules/.package-lock.json ]; then
    npm ci --no-audit --no-fund
  fi
  if [ "$#" -gt 0 ]; then
    exec npm "$@"
  fi
  exit 0
fi

# Container mode. node_modules and the npm cache live in named volumes: the
# alpine (musl) binaries must not land in the host's web/node_modules, where a
# later local run would trip over them.
exec docker run --rm \
  -v "$web:/app" \
  -v composer-web-node-modules:/app/node_modules \
  -v composer-web-npm-cache:/root/.npm \
  -w /app \
  "${NODE_IMAGE:-node:22-alpine}" \
  sh -c 'npm ci --no-audit --no-fund && if [ "$#" -gt 0 ]; then exec npm "$@"; fi' sh "$@"
