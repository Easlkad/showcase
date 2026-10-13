#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
docker compose -f compose.yaml -f compose.local.yaml up -d --build --wait
# Ensure nginx loads edits to its bind-mounted configuration as well.
docker compose -f compose.yaml -f compose.local.yaml restart edge
docker build --build-context conveyor=../conveyor -f deploy/test.Dockerfile -t showcase-tests .
# Separate temporary schemas; this never connects to an existing host database.
docker run --rm --network showcase-lab \
  -e "TEST_DATABASE_URL=postgres://showcase:${SHOWCASE_DB_PASSWORD:-local-showcase-only}@showcase-postgres-1:5432/showcase?sslmode=disable" \
  showcase-tests
python3 scripts/check-crash.py
docker compose -f compose.yaml -f compose.local.yaml exec -T conveyor /conveyordemo -netcheck
docker compose -f compose.yaml -f compose.local.yaml exec -T impact impactdemo -netcheck
