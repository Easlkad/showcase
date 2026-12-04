#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
# The lab network lives outside compose (internal, created once; see compose.yaml).
docker network inspect showcase-lab >/dev/null 2>&1 || docker network create --internal showcase-lab
[ "$(docker network inspect -f "{{.Internal}}" showcase-lab)" = true ] || { echo "showcase-lab is not internal"; exit 1; }
docker compose -f compose.yaml -f compose.local.yaml up -d --build --wait
# Ensure nginx loads edits to its bind-mounted configuration as well.
docker compose -f compose.yaml -f compose.local.yaml restart edge
docker build -f deploy/test.Dockerfile -t showcase-tests .
# Separate temporary schemas; this never connects to an existing host database.
docker run --rm --network showcase-lab \
  -e "TEST_DATABASE_URL=postgres://showcase:${SHOWCASE_DB_PASSWORD:-local-showcase-only}@showcase-postgres-1:5432/showcase?sslmode=disable" \
  showcase-tests
python3 scripts/check-crash.py
docker compose -f compose.yaml -f compose.local.yaml exec -T conveyor /conveyordemo -netcheck
docker compose -f compose.yaml -f compose.local.yaml exec -T impact impactdemo -netcheck
docker compose -f compose.yaml -f compose.local.yaml exec -T jobradar /labcheck -netcheck
# jobradar demo: read-only through the edge, and no personal data in the image.
page=$(curl -fsS http://localhost:8083/)
[[ $page == *'Read-only demo'* ]] || { echo "jobradar: unexpected home page"; exit 1; }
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
# quorum demo: three Raft nodes, each under its own supervisor in its own
# container, and the page. Only the page is routed; nodes and supervisors
# answer on the lab network with the token alone.
dc() { docker compose -f compose.yaml -f compose.local.yaml "$@"; }
qtoken=${QUORUM_TOKEN:-local-quorum-only}
dc exec -T quorum /labcheck -netcheck
dc exec -T quorum-node1 /labcheck -netcheck
[ "$(docker inspect -f '{{.HostConfig.ReadonlyRootfs}} {{.HostConfig.Memory}} {{.Config.User}} {{len .Mounts}}' "$(dc ps -q quorum)")" = "true 50331648 nonroot:nonroot 0" ] \
  || { echo "quorum: unexpected page container settings"; exit 1; }
for n in 1 2 3; do
  got=$(docker inspect -f '{{.HostConfig.ReadonlyRootfs}} {{.HostConfig.Memory}} {{.Config.User}} {{range .Mounts}}{{.Type}}:{{.Destination}} {{end}}{{range $k, $v := .NetworkSettings.Networks}}{{$k}}{{end}}' "$(dc ps -q quorum-node$n)")
  [ "$got" = "true 67108864 nonroot:nonroot volume:/data showcase-lab" ] || { echo "quorum: node $n settings: $got"; exit 1; }
done
page=$(curl -fsS http://localhost:8086/)
[[ $page == *"Three Raft nodes. Kill the leader."* ]] || { echo "quorum: unexpected home page"; exit 1; }
[ "$(curl -fsS http://localhost:8086/healthz)" = ok ]
# The edge reaches no node or supervisor route, even with the token.
for path in /status /process /kv /raft /admin/isolate; do
  for method in GET POST; do
    code=$(curl -s -o /dev/null -w '%{http_code}' -X $method -H "Authorization: Bearer $qtoken" "http://localhost:8086$path")
    [ "$code" -ge 400 ] || { echo "quorum: $method $path through the edge answered $code"; exit 1; }
  done
done
for url in http://quorum-node1:8081/process http://quorum-node1:8080/status; do
  if dc exec -T edge wget -q -T 3 -O /dev/null "$url"; then echo "quorum: $url answers without the token"; exit 1; fi
  dc exec -T edge wget -q -T 3 -O /dev/null --header "Authorization: Bearer $qtoken" "$url"
done
code=$(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'Origin: https://evil.example' -d node=1 http://localhost:8086/kill)
[ "$code" = 403 ] || { echo "quorum: cross-origin kill answered $code"; exit 1; }
quorum_wait() { # jq condition on the page's state, timeout in seconds
  local end=$((SECONDS + $2))
  until [ "$(curl -fsS http://localhost:8086/api/state | jq -r "$1")" = true ]; do
    if [ $SECONDS -ge $end ]; then
      echo "quorum: timed out waiting for $1"
      curl -fsS http://localhost:8086/api/state | jq -c '[.nodes[] | {id, up, status: .status.state, term: .status.term, data: .status.data, process: .process}]'
      exit 1
    fi
    sleep 0.5
  done
}
quorum_wait '.leader > 0' 20
value="verify-$RANDOM"
[ "$(curl -fsS -H 'Accept: application/json' -d key=apple -d "value=$value" http://localhost:8086/write | jq -r .ok)" = true ]
quorum_wait "all(.nodes[]; .status.data.apple == \"$value\")" 10
# Kill the leader through its supervisor (not the page, whose shared cooldown
# the browser check needs): another leader is elected, the killed node comes
# back from its volume and still holds the value.
lead=$(curl -fsS http://localhost:8086/api/state | jq .leader)
dc exec -T edge wget -q -T 3 -O /dev/null --header "Authorization: Bearer $qtoken" --post-data= "http://quorum-node$lead:8081/kill"
quorum_wait ".leader > 0 and .leader != $lead" 20
quorum_wait "any(.nodes[]; .id == $lead and .up and .process.state == \"running\" and .process.restarts >= 1 and .status.data.apple == \"$value\")" 40
# Restart a whole node container: the data comes back from the volume.
other=$(( lead % 3 + 1 ))
started=$(curl -fsS http://localhost:8086/api/state | jq ".nodes[] | select(.id == $other) | .status.started")
dc restart quorum-node$other >/dev/null
quorum_wait "any(.nodes[]; .id == $other and .up and .status.started != $started and .status.data.apple == \"$value\")" 40
[ "$(curl -fsS -H 'Accept: application/json' -d key=apple http://localhost:8086/read | jq -r .value)" = "$value" ]
echo "quorum checks passed"
# gateway: every demo above was reached through it. Isolated, read-only, on
# the lab network only; its admin port answers there and nowhere else, and
# the production config (by Host) and the local one (by port) share every
# policy.
dc exec -T gateway /labcheck -netcheck
got=$(docker inspect -f '{{.HostConfig.ReadonlyRootfs}} {{.HostConfig.Memory}} {{.Config.User}} {{len .Mounts}} {{range $k, $v := .NetworkSettings.Networks}}{{$k}}{{end}}' "$(dc ps -q gateway)")
[ "$got" = "true 67108864 nonroot:nonroot 0 showcase-lab" ] || { echo "gateway: container settings: $got"; exit 1; }
policies() { jq -S 'del(.listen, .home, .client_ip_header) | .routes |= map(del(.listen, .hosts)) | .panel |= del(.listen, .hosts)' "$1"; }
diff <(policies deploy/gateway.json) <(policies deploy/gateway.local.json) || { echo "gateway: the two configs' policies differ"; exit 1; }
for port in 8080 8081 8082 8083 8084 8085 8086 8087 8088; do
  head=$(curl -fsS -D - -o /dev/null "http://localhost:$port/")
  grep -qi '^x-request-id: [0-9a-f]' <<<"$head" || { echo "gateway: :$port is not served through it"; exit 1; }
done
if curl -s -o /dev/null --max-time 3 http://localhost:9087/metrics; then echo "gateway: admin port published"; exit 1; fi
[ "$(curl -s -o /dev/null -w '%{http_code}' http://localhost:8087/metrics)" = 404 ] || { echo "gateway: /metrics on the panel"; exit 1; }
metrics=$(dc exec -T edge wget -q -T 3 -O - http://gateway:9087/metrics)
[[ $metrics == *'gateway_requests_total{route="quorum"'* && $metrics == *'gateway_breaker_state{'* ]] || { echo "gateway: no metrics"; exit 1; }
# Methods a route does not allow stop at the gateway.
[ "$(curl -s -o /dev/null -w '%{http_code}' -X PATCH http://localhost:8084/api/endpoints/1)" = 405 ] || { echo "gateway: PATCH reached relay"; exit 1; }
# The panel's echo: its own tight limit, 429 with the headers, and a client
# that sends its own X-Real-IP does not get a new budget.
hdr=$(mktemp); codes=""
for i in $(seq 8); do codes+="$(curl -s -D "$hdr" -o /dev/null -w '%{http_code}' -H "X-Real-IP: 203.0.113.$i" http://localhost:8087/demo/echo) "; done
headers=$(tr A-Z a-z < "$hdr"); rm -f "$hdr"
[[ $codes == *"200 "* && $codes == *"429 " ]] || { echo "gateway: echo not limited: $codes"; exit 1; }
[[ $headers == *"retry-after: "* && $headers == *"ratelimit-remaining: 0"* ]] || { echo "gateway: no 429 headers: $headers"; exit 1; }
# A demo that goes down: health checks open its breaker and visitors get the
# themed 503 at once; once it is back, the breaker closes again. jobradar
# keeps no state, so stopping it costs nothing.
gw_breaker() { # route, state, timeout in seconds
  local end=$((SECONDS + $3))
  until [ "$(curl -fsS http://localhost:8087/api/stats | jq -r ".routes[] | select(.name == \"$1\") | .breaker")" = "$2" ]; do
    [ $SECONDS -lt $end ] || { echo "gateway: $1 breaker not $2"; exit 1; }
    sleep 1
  done
}
dc stop jobradar >/dev/null
gw_breaker jobradar open 40
page=$(curl -s -D - -H 'Accept: text/html' http://localhost:8083/)
[[ $page == "HTTP/1.1 503"* && $page == *"giving it a moment to recover"* ]] || { echo "gateway: open breaker answered: ${page:0:200}"; exit 1; }
tr A-Z a-z <<<"$page" | grep -q '^retry-after: [1-9]' || { echo "gateway: 503 without Retry-After"; exit 1; }
dc start jobradar >/dev/null
gw_breaker jobradar closed 120
[ "$(curl -s -o /dev/null -w '%{http_code}' http://localhost:8083/)" = 200 ] || { echo "gateway: jobradar not back"; exit 1; }
echo "gateway checks passed"
# settle: isolated, read-only, its own database role. Only the panel and the
# API are routed; the ledger nodes and their supervisors answer on the lab
# network with the token alone, and the sandbox bank and webhook receiver on
# settle's loopback only. Then, through the gateway: a payment whose bank
# never answers, an idempotent replay, the ledger's leader killed through its
# supervisor in the middle of a payment (not through the panel, whose shared
# cooldown the browser check needs), a node container restarted, and a clean
# reconciliation. Last, the gateway's limit per API key and settle's limit
# per visitor on opening sessions.
stoken=${SETTLE_LEDGER_TOKEN:-local-settle-ledger-only}
dc exec -T settle /labcheck -netcheck
dc exec -T settle-ledger1 /labcheck -netcheck
got=$(docker inspect -f '{{.HostConfig.ReadonlyRootfs}} {{.HostConfig.Memory}} {{.Config.User}} {{len .Mounts}} {{range $k, $v := .NetworkSettings.Networks}}{{$k}}{{end}}' "$(dc ps -q settle)")
[ "$got" = "true 134217728 nonroot:nonroot 0 showcase-lab" ] || { echo "settle: container settings: $got"; exit 1; }
for n in 1 2 3; do
  got=$(docker inspect -f '{{.HostConfig.ReadonlyRootfs}} {{.HostConfig.Memory}} {{.Config.User}} {{range .Mounts}}{{.Type}}:{{.Destination}} {{end}}{{range $k, $v := .NetworkSettings.Networks}}{{$k}}{{end}}' "$(dc ps -q settle-ledger$n)")
  [ "$got" = "true 100663296 nonroot:nonroot volume:/data showcase-lab" ] || { echo "settle: ledger node $n settings: $got"; exit 1; }
done
page=$(curl -fsS http://localhost:8089/)
[[ $page == *"Sandbox: play money only"* && $page != *settle_test_* ]] || { echo "settle: unexpected page"; exit 1; }
[ "$(curl -fsS http://localhost:8089/healthz)" = ok ]
for path in /status /process /kill /rsm /charges /refunds /hooks/ses_x; do
  for method in GET POST; do
    code=$(curl -s -o /dev/null -w '%{http_code}' -X $method -H "Authorization: Bearer $stoken" "http://localhost:8089$path")
    [ "$code" -ge 400 ] || { echo "settle: $method $path through the edge answered $code"; exit 1; }
  done
done
for url in http://settle-ledger1:8081/process http://settle-ledger1:8080/status; do
  if dc exec -T edge wget -q -T 3 -O /dev/null "$url"; then echo "settle: $url answers without the token"; exit 1; fi
  dc exec -T edge wget -q -T 3 -O /dev/null --header "Authorization: Bearer $stoken" "$url"
done
for port in 8090 8091; do
  out=$(dc exec -T edge wget -q -T 3 -O /dev/null "http://settle:$port/" 2>&1 || true)
  [[ $out == *"Connection refused"* ]] || { echo "settle: :$port reachable from the lab network: $out"; exit 1; }
done
settle_sql() {
  dc exec -T postgres psql -tA "postgresql://settle:${SETTLE_DB_PASSWORD:-local-settle-only}@127.0.0.1/showcase" -c "$1" 2>&1
}
[ "$(settle_sql "SELECT rolsuper OR rolcreaterole OR rolcreatedb FROM pg_roles WHERE rolname = current_user")" = f ]
[ "$(settle_sql "SELECT current_schema() || ' ' || count(*) FROM pg_tables WHERE schemaname = 'settle' AND tableowner = 'settle'
  AND tablename IN ('settle_payments', 'conveyor_jobs', 'relay_deliveries')")" = "settle 3" ]
for table in public.conveyor_jobs relay.relay_endpoints pulse.conveyor_jobs; do
  denied=$(settle_sql "SELECT count(*) FROM $table" || true)
  [[ $denied == *"permission denied"* ]] || { echo "settle: the settle role can read $table: $denied"; exit 1; }
done
denied=$(dc exec -T postgres psql -tA "postgresql://relay:${RELAY_DB_PASSWORD:-local-relay-only}@127.0.0.1/showcase" -c "SELECT count(*) FROM settle.settle_payments" 2>&1 || true)
[[ $denied == *"permission denied"* ]] || { echo "settle: the relay role can read settle's payments: $denied"; exit 1; }

sapi() { # method path [body [idempotency key]]; prints the body, then the status on its own line
  curl -sS -w '\n%{http_code}' -X "$1" -H "Authorization: Bearer $skey" -H 'Content-Type: application/json' \
    ${4:+-H "Idempotency-Key: $4"} ${3:+-d "$3"} "http://localhost:8089$2"
}
settle_wait() { # path, jq condition on its body, timeout in seconds
  local end=$((SECONDS + $3))
  until [ "$(sapi GET "$1" | sed '$d' | jq -r "$2")" = true ]; do
    [ $SECONDS -lt $end ] || { echo "settle: timed out waiting for $2 on $1"; sapi GET "$1" | sed '$d' | jq -c .; exit 1; }
    sleep 0.5
  done
}
# Sessions are opened from inside the lab network as a visitor of their own:
# the edge's address has five an hour and the browser check needs them.
lab_session() {
  dc exec -T edge wget -q -T 5 -O - --header "X-Real-IP: 2001:db8:1:$1::1" --post-data= http://settle:8080/v1/sessions
}
run=$((RANDOM % 10000)) # an IPv6 group: at most four digits
ses=$(lab_session $run)
skey=$(jq -r .api_key <<<"$ses")
[[ $skey == settle_test_* ]] || { echo "settle: session: $ses"; exit 1; }
idem="verify-$RANDOM$RANDOM"
first=$(sapi POST /v1/payments '{"amount":1250,"scenario":"bank_timeout","confirm":true}' "$idem")
[ "$(tail -1 <<<"$first")" = 201 ] || { echo "settle: payment: $first"; exit 1; }
pay=$(sed '$d' <<<"$first" | jq -r .id)
replay=$(curl -sS -D - -o /dev/null -X POST -H "Authorization: Bearer $skey" -H "Idempotency-Key: $idem" -H 'Content-Type: application/json' \
  -d '{"amount":1250,"scenario":"bank_timeout","confirm":true}' http://localhost:8089/v1/payments | tr -d '\r')
[[ $replay == *"Idempotent-Replayed: true"* ]] || { echo "settle: replay: $replay"; exit 1; }
[ "$(sapi POST /v1/payments '{"amount":1251,"confirm":true}' "$idem" | tail -1)" = 422 ]
settle_wait "/v1/payments/$pay" '.status == "succeeded" and any(.timeline[]; .step == "bank_no_answer")' 30
settle_wait /v1/ledger '.leader > 0 and all(.nodes[]; .reachable and .process.state == "running")' 30
lead=$(sapi GET /v1/ledger | sed '$d' | jq .leader)
term=$(sapi GET /v1/ledger | sed '$d' | jq .term)
slow=$(sapi POST /v1/payments '{"amount":700,"scenario":"bank_slow","confirm":true}' | sed '$d' | jq -r .id)
dc exec -T edge wget -q -T 3 -O /dev/null --header "Authorization: Bearer $stoken" --post-data= "http://settle-ledger$lead:8081/kill"
settle_wait "/v1/payments/$slow" '.status == "succeeded"' 40
settle_wait /v1/ledger ".leader > 0 and .leader != $lead and .term > $term" 30
settle_wait /v1/ledger 'all(.nodes[]; .reachable and .process.state == "running")' 40
balance=$(sapi GET /v1/balance | sed '$d' | jq -c '[.customer.balance, .merchant.balance]')
want=$(jq -c '[.starting_funds - 1950, .merchant_starting_funds + 1950 - (1250 * .fee_percent / 100 | floor) - (700 * .fee_percent / 100 | floor)]' <<<"$ses")
[ "$balance" = "$want" ] || { echo "settle: balances $balance, want $want"; exit 1; }
other=$(( lead % 3 + 1 ))
dc restart settle-ledger$other >/dev/null
settle_wait /v1/ledger 'all(.nodes[]; .reachable and .process.state == "running")' 60
[ "$(sapi GET /v1/balance | sed '$d' | jq -c '[.customer.balance, .merchant.balance]')" = "$balance" ]
settle_wait /v1/ledger '.totals.sum == 0 and .totals.debits_posted == .totals.credits_posted' 10
end=$((SECONDS + 30))
until rec=$(sapi POST /v1/reconciliation '{}') && [ "$(tail -1 <<<"$rec")" = 200 ]; do
  [ $SECONDS -lt $end ] || { echo "settle: reconciliation: $rec"; exit 1; }
  sleep 2
done
[ "$(sed '$d' <<<"$rec" | jq .clean)" = true ] || { echo "settle: reconciliation not clean: $rec"; exit 1; }
# One key, 60 requests at once: the gateway lets about 40 through (the
# burst, and what refills meanwhile), refuses the rest with Retry-After, and
# another key from the same address is not held up by it. The waits above
# used some of the key's allowance: let it fill up again first.
sleep 4
codes=$(for _ in $(seq 60); do curl -s -o /dev/null -w '%{http_code}\n' -H "Authorization: Bearer $skey" http://localhost:8089/v1/session & done; wait)
ok=$(grep -c '^200$' <<<"$codes" || true)
limited=$(grep -c '^429$' <<<"$codes" || true)
[ "$ok" -ge 40 ] && [ "$ok" -le 50 ] && [ $((ok + limited)) = 60 ] || { echo "settle: key limit: $ok ok, $limited limited"; exit 1; }
for _ in $(seq 20); do # tokens refill at 10/s: the next refusal comes soon
  h=$(curl -sS -D - -o /dev/null -H "Authorization: Bearer $skey" http://localhost:8089/v1/session | tr -d '\r' | tr '[:upper:]' '[:lower:]')
  [[ $h == *" 429 "* ]] && break
done
[[ $h == *" 429 "* && $h == *"retry-after: "* && $h == *"ratelimit-limit: 40"* ]] || { echo "settle: key limit headers: $h"; exit 1; }
skey=$(lab_session $run | jq -r .api_key)
[ "$(sapi GET /v1/session | tail -1)" = 200 ]
# Opening sessions: five per visitor, then 429. The visitor's address is the
# one the gateway sets; from inside the lab network, a fresh one each run.
visitor="2001:db8:2:$run::1"
for i in 1 2 3 4 5 6; do
  want=" 201 "; [ $i = 6 ] && want=" 429 "
  out=$(dc exec -T edge wget -S -q -T 5 -O /dev/null --header "X-Real-IP: $visitor" --post-data= http://settle:8080/v1/sessions 2>&1 || true)
  [[ $out == *"$want"* ]] || { echo "settle: session $i from one visitor: $out"; exit 1; }
done
echo "settle checks passed"
# rush: isolated, read-only, its own database role. Only the panel and the
# API are routed; rush-load, the virtual buyers, answers on the lab network
# to rush's token alone. rush sees settle's ledger nodes and supervisors.
# Making buyers is limited per visitor, by the address the gateway sets, but
# not for rush-load's buyers. A whole sale, with its faults, is the browser
# check's: one sale runs at a time, and a sale takes minutes.
rload=${RUSH_LOAD_TOKEN:-local-rush-load-only}
for svc in rush rush-load; do
  dc exec -T $svc /labcheck -netcheck
  got=$(docker inspect -f '{{.HostConfig.ReadonlyRootfs}} {{.HostConfig.Memory}} {{.Config.User}} {{len .Mounts}} {{range $k, $v := .NetworkSettings.Networks}}{{$k}}{{end}}' "$(dc ps -q $svc)")
  [ "$got" = "true 134217728 nonroot:nonroot 0 showcase-lab" ] || { echo "$svc: container settings: $got"; exit 1; }
done
page=$(curl -fsS http://localhost:8090/)
[[ $page == *"Sandbox: made-up events and play money."* ]] || { echo "rush: unexpected page"; exit 1; }
[ "$(curl -fsS http://localhost:8090/healthz)" = ok ]
[ "$(curl -s -o /dev/null -w '%{http_code}' -X PATCH http://localhost:8090/v1/sales/current)" = 405 ]
for path in /runs /runs/latest /hooks/settle/ses_x; do
  code=$(curl -s -o /dev/null -w '%{http_code}' -X POST -H "Authorization: Bearer $rload" -d '{}' "http://localhost:8090$path")
  [ "$code" -ge 400 ] || { echo "rush: POST $path through the edge answered $code"; exit 1; }
done
out=$(dc exec -T edge wget -S -q -T 3 -O /dev/null --post-data='{"sale":"s1","buyers":1}' http://rush-load:8080/runs 2>&1 || true)
[[ $out == *" 401 "* ]] || { echo "rush-load: a run without the token: $out"; exit 1; }
out=$(dc exec -T edge wget -S -q -T 3 -O /dev/null --header "Authorization: Bearer $rload" http://rush-load:8080/runs/latest 2>&1 || true)
[[ $out == *" 200 "* || $out == *" 404 "* ]] || { echo "rush-load: the latest run with the token: $out"; exit 1; }
end=$((SECONDS + 30))
until [ "$(curl -fsS http://localhost:8090/v1/ledger | jq '[.nodes[] | select(.up and .process == "running")] | length')" = 3 ]; do
  [ $SECONDS -lt $end ] || { echo "rush: ledger nodes: $(curl -sS http://localhost:8090/v1/ledger)"; exit 1; }
  sleep 1
done
[ "$(curl -s -o /dev/null -w '%{http_code}' http://localhost:8090/v1/sales/current)" -lt 500 ]
rush_sql() {
  dc exec -T postgres psql -tA "postgresql://rush:${RUSH_DB_PASSWORD:-local-rush-only}@127.0.0.1/showcase" -c "$1" 2>&1
}
[ "$(rush_sql "SELECT rolsuper OR rolcreaterole OR rolcreatedb FROM pg_roles WHERE rolname = current_user")" = f ]
[ "$(rush_sql "SELECT current_schema() || ' ' || count(*) FROM pg_tables WHERE schemaname = 'rush' AND tableowner = 'rush'
  AND tablename IN ('orders', 'queue_entries', 'conveyor_jobs')")" = "rush 3" ]
for table in public.conveyor_jobs settle.settle_payments relay.relay_endpoints; do
  denied=$(rush_sql "SELECT count(*) FROM $table" || true)
  [[ $denied == *"permission denied"* ]] || { echo "rush: the rush role can read $table: $denied"; exit 1; }
done
denied=$(settle_sql "SELECT count(*) FROM rush.orders" || true)
[[ $denied == *"permission denied"* ]] || { echo "rush: the settle role can read rush's orders: $denied"; exit 1; }
# Making buyers: twenty per visitor, then 429; rush-load's
# token is not held to it. From inside the lab network, a fresh visitor
# each run.
visitor="2001:db8:3:$run::1"
for i in $(seq 21); do
  want=" 201 "; [ $i = 21 ] && want=" 429 "
  out=$(dc exec -T edge wget -S -q -T 5 -O /dev/null --header "X-Real-IP: $visitor" --post-data= http://rush:8080/v1/buyers 2>&1 || true)
  [[ $out == *"$want"* ]] || { echo "rush: buyer $i from one visitor: $out"; exit 1; }
done
out=$(dc exec -T edge wget -S -q -T 5 -O /dev/null --header "X-Real-IP: $visitor" --header "Authorization: Bearer $rload" \
  --post-data= http://rush:8080/v1/buyers 2>&1 || true)
[[ $out == *" 201 "* ]] || { echo "rush: a virtual buyer past the limit: $out"; exit 1; }
h=$(curl -sS -D - -o /dev/null -X POST -H "X-Real-IP: $visitor" http://localhost:8090/v1/buyers | tr -d '\r' | tr '[:upper:]' '[:lower:]')
[[ $h == *" 201 "* ]] || { echo "rush: the edge's own address, not the one a client sent, is the visitor: $h"; exit 1; }
echo "rush checks passed"
# pulse: isolated, read-only, its own database role. Only the page is routed;
# relay's webhooks come in on :9088 on the lab network and must be signed,
# and relay's publish API on :8090 needs the key. Every demo, checked through
# the gateway and directly, is up. The canary is left alone here: the browser
# check breaks it, and the gateway's cooldown allows one break a minute.
dc exec -T pulse /labcheck -netcheck
got=$(docker inspect -f '{{.HostConfig.ReadonlyRootfs}} {{.HostConfig.Memory}} {{.Config.User}} {{len .Mounts}} {{range $k, $v := .NetworkSettings.Networks}}{{$k}}{{end}}' "$(dc ps -q pulse)")
[ "$got" = "true 67108864 nonroot:nonroot 0 showcase-lab" ] || { echo "pulse: container settings: $got"; exit 1; }
page=$(curl -fsS http://localhost:8088/)
[[ $page == *"Is every demo up?"* && $page == *"Break the canary"* && $page != *whsec_* ]] || { echo "pulse: unexpected page"; exit 1; }
[ "$(curl -fsS http://localhost:8088/healthz)" = ok ]
[ "$(curl -s -o /dev/null -w '%{http_code}' -X POST http://localhost:8088/hooks/relay)" = 404 ] || { echo "pulse: webhook route through the edge"; exit 1; }
if curl -s -o /dev/null --max-time 3 http://localhost:9088/; then echo "pulse: hook port published"; exit 1; fi
code=$(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'Origin: https://evil.example' http://localhost:8088/canary/break)
[ "$code" = 403 ] || { echo "pulse: cross-origin break answered $code"; exit 1; }
hook=$(dc exec -T edge wget -S -q -T 3 -O /dev/null --header 'Content-Type: application/json' --post-data='{"type":"pulse.incident.opened"}' http://pulse:9088/hooks/relay 2>&1 || true)
[[ $hook == *" 401 "* ]] || { echo "pulse: unsigned webhook: $hook"; exit 1; }
api=$(dc exec -T edge wget -S -q -T 3 -O /dev/null --header 'Content-Type: application/json' --post-data='{}' http://relay:8090/api/events 2>&1 || true)
[[ $api == *" 401 "* ]] || { echo "relay: publish API without the key: $api"; exit 1; }
pulse_sql() {
  dc exec -T postgres psql -tA "postgresql://pulse:${PULSE_DB_PASSWORD:-local-pulse-only}@127.0.0.1/showcase" -c "$1" 2>&1
}
[ "$(pulse_sql "SELECT rolsuper OR rolcreaterole OR rolcreatedb FROM pg_roles WHERE rolname = current_user")" = f ]
[ "$(pulse_sql "SELECT current_schema() || ' ' || count(*) FROM pg_tables WHERE schemaname = 'pulse' AND tableowner = 'pulse'")" != "pulse 0" ]
for table in public.conveyor_jobs relay.relay_endpoints; do
  denied=$(pulse_sql "SELECT count(*) FROM $table" || true)
  [[ $denied == *"permission denied"* ]] || { echo "pulse: the pulse role can read $table: $denied"; exit 1; }
done
end=$((SECONDS + 150))
until status=$(dc exec -T pulse /pulse status -config /etc/pulse/pulse.local.json) \
  && [ "$(awk 'NR > 1 && NF == 0 { exit } NR > 1 { print $2 }' <<<"$status" | sort -u)" = up ] \
  && [ "$(awk 'NR > 1 && NF == 0 { exit } NR > 1' <<<"$status" | wc -l)" = 25 ]; do
  [ $SECONDS -lt $end ] || { echo "pulse: not every target is up"; echo "$status"; exit 1; }
  sleep 3
done
echo "pulse checks passed"
