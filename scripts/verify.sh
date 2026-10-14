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
docker compose -f compose.yaml -f compose.local.yaml exec -T jobradar /labcheck -netcheck
# jobradar demo: read-only through the edge, and no personal data in the image.
curl -fsS http://localhost:8083/ | grep -q 'Read-only demo'
for path in /jobs/1/status /jobs/1/notes /jobs/1/tailor /refresh; do
  code=$(curl -s -o /dev/null -w '%{http_code}' -X POST -d status=rejected "http://localhost:8083$path")
  [ "$code" -ge 400 ] || { echo "POST $path answered $code"; exit 1; }
done
bash scripts/scan-jobradar-image.sh
# relay demo: isolated, no way to add or change endpoints, its own database role.
docker compose -f compose.yaml -f compose.local.yaml exec -T relay /labcheck -netcheck
# The demo receivers listen on the relay container's loopback only: from the lab
# network the dashboard port answers and the receivers' port refuses.
docker compose -f compose.yaml -f compose.local.yaml exec -T edge wget -q -T 3 -O /dev/null http://relay:8080/healthz
if docker compose -f compose.yaml -f compose.local.yaml exec -T edge wget -q -T 3 -O /dev/null --post-data= http://relay:9100/healthy; then
  echo "relay: demo receivers reachable from the lab network"; exit 1
fi
page=$(curl -fsS http://localhost:8084/)
[[ $page == *"Webhook delivery you can watch fail"* && $page != *whsec_* ]] || { echo "relay: unexpected home page"; exit 1; }
[ "$(curl -fsS http://localhost:8084/healthz)" = ok ]
for path in /endpoints /endpoints/1/active /endpoints/1/rotate /api/endpoints /api/events; do
  code=$(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'Sec-Fetch-Site: same-origin' \
    -d 'url=http://192.168.1.1/&types=*&active=false' "http://localhost:8084$path")
  [ "$code" -ge 400 ] || { echo "relay: POST $path answered $code"; exit 1; }
done
relay_sql() {
  docker compose -f compose.yaml -f compose.local.yaml exec -T postgres psql -tA \
    "postgresql://relay:${RELAY_DB_PASSWORD:-local-relay-only}@127.0.0.1/showcase" -c "$1" 2>&1
}
[ "$(relay_sql "SELECT rolsuper OR rolcreaterole OR rolcreatedb FROM pg_roles WHERE rolname = current_user")" = f ]
[ "$(relay_sql "SELECT current_schema() || ' ' || count(*) FROM pg_tables WHERE schemaname = 'relay' AND tableowner = 'relay'")" != "relay 0" ]
denied=$(relay_sql "SELECT count(*) FROM public.conveyor_jobs" || true)
[[ $denied == *"permission denied"* ]] || { echo "relay: the relay role can read showcase tables: $denied"; exit 1; }
echo "relay checks passed"
# throttle demo: isolated, in-memory only, and limited by its own middleware.
docker compose -f compose.yaml -f compose.local.yaml exec -T throttle /labcheck -netcheck
cid=$(docker compose -f compose.yaml -f compose.local.yaml ps -q throttle)
[ "$(docker inspect -f '{{.HostConfig.ReadonlyRootfs}} {{.HostConfig.Memory}} {{.Config.User}} {{len .Mounts}}' "$cid")" = "true 50331648 nonroot:nonroot 0" ] \
  || { echo "throttle: unexpected container settings"; exit 1; }
page=$(curl -fsS http://localhost:8085/)
[[ $page == *"Five rate limiters, the same traffic"* ]] || { echo "throttle: unexpected home page"; exit 1; }
[ "$(curl -fsS http://localhost:8085/healthz)" = ok ]
code=$(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'Origin: https://evil.example' -d n=one http://localhost:8085/send)
[ "$code" = 403 ] || { echo "throttle: cross-origin POST answered $code"; exit 1; }
# Ten posts per visitor at once, then two a second. The edge overwrites
# X-Real-IP, so a client that sets it does not get a new budget.
jar=$(mktemp); hdr=$(mktemp); codes=""
for i in $(seq 13); do
  code=$(curl -s -b "$jar" -c "$jar" -D "$hdr" -o /dev/null -w '%{http_code}' -X POST -H "X-Real-IP: 203.0.113.$i" -d n=one http://localhost:8085/send)
  codes+="$code "
  [ "$code" = 429 ] && break
done
headers=$(tr A-Z a-z < "$hdr"); rm -f "$jar" "$hdr"
[[ $codes == "303 303 303 303 303 303 303 303 303 303 "*"429 " ]] || { echo "throttle: posts not limited: $codes"; exit 1; }
[[ $headers == *"retry-after: 1"* && $headers == *"ratelimit-remaining: 0"* ]] || { echo "throttle: no 429 headers: $headers"; exit 1; }
echo "throttle checks passed"
