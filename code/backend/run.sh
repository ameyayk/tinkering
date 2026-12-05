#!/usr/bin/env bash
# Loads .env (if present) and runs the server. Variables already set in the
# environment take precedence over .env, so one-off overrides work:
#   STORE=mariadb ./run.sh
set -euo pipefail
cd "$(dirname "$0")"

if [[ ! -f .env ]]; then
  echo "run.sh: no .env here. Create it with: cp .env.example .env (then fill it in)" >&2
  exit 1
fi

# Remember explicit overrides, load .env, then put the overrides back.
overrides=$(export -p)
set -a
# shellcheck disable=SC1091
. ./.env
set +a
eval "$overrides"

exec go run ./cmd/server "$@"
