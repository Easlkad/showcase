# showcase

Source of [lab.easlkad.live](https://lab.easlkad.live): live, try-it-yourself
demos of my Go backend projects, served from my home server.

| Service | What | Image |
|---------|------|-------|
| `cmd/gateway` | [gateway](#gateway): the reverse proxy every request goes through | distroless, ~29 MB, ~15 MB RAM |
| `cmd/pulsedemo` | [pulse](#pulse): the status page, checks on conveyor, incidents through relay | distroless, nonroot |
| `cmd/settledemo` | [settle](#settle): the sandbox payment API and its three ledger nodes | distroless, nonroot, ~51 MB |
| `cmd/rushdemo` | [rush](#rush): the sandbox flash sale and its virtual buyers | distroless, nonroot, ~49 MB, ~13 MB RAM idle |
| `site` (repo root) | the project index, lab.easlkad.live | distroless, ~19 MB, ~5 MB RAM |
| `cmd/impactdemo` | [impact](https://github.com/Easlkad/impact) live demo: paste a PR, get the report | alpine + git, ~51 MB, ~20 MB RAM idle |
| `cmd/egress` | allowlist CONNECT proxy, the demos' only way out | distroless, ~15 MB, ~5 MB RAM |
| `cmd/conveyordemo` | public queue dashboard and a supervised crash-demo worker | distroless, nonroot |
| `postgres` | dedicated durable queue storage, no published port | Postgres 18, 384 MB limit |

The site and egress proxy use the Go standard library. The demos also use
conveyor and pgx. Templates, CSS and htmx are embedded; no CDN requests.

## Run locally

```sh
go test ./...            # Go 1.27.2 (same toolchain as conveyor)
go run .                 # site on http://localhost:8080
```

The whole stack, with the same networks and limits as in production, plus an
nginx standing in for Traefik. Like Traefik, it sends everything to the
gateway, which routes by port locally and by Host in production:

```sh
docker network create --internal showcase-lab   # once; lives outside compose
docker compose -f compose.yaml -f compose.local.yaml up --build
# site :8080, impact :8081, conveyor dashboard :8082, jobradar demo :8083,
# relay demo :8084, throttle demo :8085, quorum demo :8086, gateway panel :8087,
# pulse status page :8088, settle :8089, rush :8090
```

## Network isolation

Everything runs on an **internal Docker network** (`showcase-lab`): Traefik
joins it to route requests in, but no container on it can open a connection
to the home network, the Docker host or the internet.

The impact demo has to download from GitHub, so it gets exactly one way out:
`egress`, which sits on the internal network and on a normal one. It only
serves `CONNECT` to `github.com:443` and `api.github.com:443`, resolves the
name itself, refuses any address that is not public (so a DNS answer pointing
at `192.168.x.x` goes nowhere) and dials the address it checked. Tunnels have
time and byte limits.

The images have no curl, so the isolation check is built into the binaries.
It tries typical routers, Docker gateways and the internet, plus any
`host:port` you pass, and exits non-zero if anything answers:

```sh
docker exec <site>   /showcase   -netcheck 192.168.1.10:5432 192.168.1.10:22
docker exec <impact> impactdemo  -netcheck 192.168.1.10:5432
```

```
blocked    192.168.1.1:80           network unreachable
blocked    1.1.1.1:443              network unreachable
blocked    github.com:443           no DNS
...
isolated: no target was reachable
```

A refused connection counts as reachable: it means a host answered.

## impact demo

1. The visitor pastes a pull request, a compare link or a repository with two
   refs. The GitHub API pins it to two full commit hashes: the merge base and
   the head. Only those hashes ever reach git's command line.
2. `git fetch --depth=1` downloads just those two commits into a tmpfs. No
   checkout, no submodules, no LFS, https only; a watchdog stops the download
   past 150 MB.
3. The trees are counted first (files, Go files, Go bytes), then
   [`impact analyze --format json`](https://github.com/Easlkad/impact) runs as
   a child process with a timeout, a `GOMEMLIMIT` and its own process group.
   Code is parsed, never built or run, and the image has no Go toolchain.
4. The report is stored under a hash of `(repo, base, head)`: a permanent link,
   and the cache. Refusals caused by the input (too large, no Go code) are
   stored too.

One analysis runs at a time with a short durable queue; each visitor can start a few
new analyses every ten minutes (keyed by a hash of the IP, kept only in
memory, never logged). The examples on the start page are pinned commits,
analyzed at startup.

impact is used through its CLI and its versioned JSON schema, pinned in
`cmd/impactdemo/Dockerfile` (`IMPACT_VERSION`).

| Variable | Default | |
|----------|---------|-|
| `HTTPS_PROXY` | | the egress proxy, `http://egress:3128` |
| `GITHUB_TOKEN` | | optional; a token with no permissions raises the API limit from 60 to 5000 calls an hour |
| `CLIENT_IP_HEADER` | | header with the visitor IP, e.g. `CF-Connecting-IP`; only behind a proxy that sets it |
| `DATA_DIR` / `WORK_DIR` | `/data` / `/tmp/work` | reports (a volume) / fetched repositories (a tmpfs) |
| `DATABASE_URL` | | dedicated Postgres; compose sets it, without it impact uses its local memory queue |

## conveyor integration

The library is [conveyor](https://github.com/Easlkad/conveyor), required in
`go.mod` at a tagged version (`github.com/Easlkad/conveyor v0.1.0`) and
downloaded like any other module, so the site, impact, conveyor and egress
images build from this repository alone.

Impact submissions are durable conveyor jobs in the `impact` queue. Admission
and deduplication share a Postgres transaction lock: at most nine unfinished
analyses (one worker plus eight waiting). Transient failures retry up to three
attempts with backoff. An attempt has a 65-second deadline, with the existing
30-second fetch and analysis limits. Input refusals become cached results and
complete without retry. Cached reports survive process/container restarts in
the report volume; a retry after report persistence reuses that result.
Each attempt uses its own temporary directory. At-least-once execution can
repeat computation after a crash; it does not imply exactly-once execution.

The `conveyor` service serves a custom public, read-only dashboard using
conveyor's monitoring API. It shows both queues, job attempts, lease timing
and error history (internal analysis errors are redacted). Shared style.css,
demo.css and htmx provide the same theme as impact. Queue totals are five
coloured cards; worker panels show process/heartbeat state and current or
interrupted jobs. The last crash has a six-step UTC timeline: the original
start, actual crash, recorded lease deadline, durable rescue, retry and completion.
The dashboard polls a fragment every two seconds; without JavaScript it uses
meta refresh. Recent jobs are limited to 15 rows, with state badges, current/last
attempt duration and attempt budget. It never mounts
conveyor's admin handler. Its only POST endpoint, `/kill`, terminates exactly
the child demo worker it spawned, then restarts it. No Docker socket, host PID
namespace or user-supplied command/PID is involved. Impact workers are in a
different container. Form tokens, Go cross-origin protection and a global
30-second cooldown protect the crash control. Idle-worker crashes are refused.

The tiny `demo` workload adds at most one job every five seconds, with at most
eight unfinished jobs. Each takes four seconds; every fifth intentionally
fails its first attempt. Six-second leases allow crash recovery to be visible.
History is pruned in bounded batches, retaining at least ten minutes and the
latest 500 jobs. Demo retries are limited to five attempts. This is a recovery
demonstration, not a throughput benchmark or a promise of unlimited retries.

Postgres uses its own internal-network container and volume, with a 384 MB
memory limit (a rush sale takes it to about 250 MB with 72 of its 80
connections) and no published port. Total service memory limits are 2624 MB
(plus the local nginx edge). `SHOWCASE_DB_PASSWORD` defaults to a local-only
password; set it before initializing a deployment volume. Changing it later
does not change an existing Postgres user's password.

Full local verification (WSL, Docker and Python 3):

```powershell
wsl -e bash /mnt/d/Personal/showcase/scripts/verify.sh
```

This builds/starts only the showcase stack, runs vet and race tests against
temporary schemas in its Postgres, kills an actual child worker through the
public form, verifies that the same job is completed after lease recovery,
checks the cooldown and disabled admin routes, and runs network-isolation
probes. Database integration tests use `TEST_DATABASE_URL`; without it they
explicitly skip. The test image includes tools; production images do not.

Optional browser verification (Node 24 and Chrome; Windows default path, or
set `CHROME_BIN` for another installation):

```powershell
node scripts/check-dashboard.mjs
```

This uses a separate headless browser profile, verifies 400 px layout, htmx,
real worker crash/recovery, the job-detail fragment and JavaScript-disabled
refresh. Screenshots are written to ignored `.artifacts/`.

## jobradar demo

jobradar (a private repository) has a `demo` command: its own UI, read-only,
on a fictional dataset embedded in the binary. Postings, candidate and
results are frozen; eligibility, fit scores and two tailored CVs were
produced once by its real pipeline. The container makes no LLM calls,
fetches nothing, has no volume and writes nothing; it sits on the internal
`lab` network only (64 MB, 0.25 CPU).

Because the repository is private, the demo is built and deployed from it on
its own: `demo.Dockerfile` and `compose.demo.yaml` there. The Dockerfile
copies only jobradar's `go.mod`, `go.sum`, `cmd/` and `internal/` (never its
`data/`, configs, binaries or notes; a `.dockerignore` keeps them out of the
context too), runs its tests, and installs `labcheck` from this module's
tagged release for `-healthcheck` and `-netcheck`. Its compose file joins
the `showcase-lab` network this stack creates, where the gateway reaches it
as `jobradar:8080`. Locally, `compose.local.yaml` builds it from
`../jobradar` into this stack.

```sh
bash scripts/scan-jobradar-image.sh # in WSL, after a build
node scripts/check-jobradar.mjs     # browser check, stack running
```

The scan requires the image to be the distroless base plus exactly the two
binaries, finds no local paths or real e-mail addresses in them, and, when
`../jobradar/data/cv.tex` exists, checks that its name, e-mail addresses
and first bullets appear nowhere in the image (without printing them).
`verify.sh` runs it together with the jobradar isolation probe and checks
that write requests are refused.

## relay demo

relay ([relay](https://github.com/Easlkad/relay), webhook delivery on conveyor) has a `demo` command: the
delivery worker, its dashboard in demo mode and five demo receivers in one
process. The receivers (healthy, flaky, slow, outage, wrong secret) listen
on `127.0.0.1:9100` inside the container. Every event goes to all five, and
the event page shows the five timelines live. Visitors pick an event type
only: endpoints are fixed, secrets are never shown, payloads are generated,
there is no JSON API, posts are rate limited per client IP
(`CLIENT_IP_HEADER`), and history is kept for an hour (last 100 events).

Its tables, conveyor's included, live in the `relay` schema of the showcase
Postgres, owned by a `relay` role without superuser, role or database
rights and limited to ten connections. The one-shot `relay-db` service
creates or updates that role and schema on every start and exits; the
`relay` service waits for it. The relay role cannot read the showcase's own
tables. The container is on the `lab` network only (64 MB, 0.5 CPU).

`cmd/relaydemo/Dockerfile` copies only relay's `go.mod`, `go.sum` and Go
package directories, runs its vet and unit tests (the Postgres integration
tests run in the relay repository with `scripts/verify.sh`) and adds
`labcheck`.

```sh
node scripts/check-relay.mjs        # browser check, stack running
```

`verify.sh` checks isolation (`-netcheck`), that the receivers' port refuses
connections from the lab network, that endpoint and API routes are refused,
and the relay role's rights.

## throttle demo

throttle ([throttle](https://github.com/Easlkad/throttle), a rate limiting library) has a visualizer,
`cmd/throttledemo`: every visitor gets a private in-memory session in which
the five algorithms receive exactly the same requests (one, a burst, a
steady stream, or a burst just before and just after a window boundary),
and the page draws each one's state and decisions on a shared timeline.
There is no database and no volume; sessions are forgotten after ten idle
minutes and at most 500 are kept. The demo limits itself with throttle's
own middleware: every request and, more tightly, posts and new sessions
per client IP. The client IP header (`CLIENT_IP_HEADER`) is read only from
peers in `TRUSTED_PROXIES` (private ranges: on the internal lab network that
is the edge proxy). The container is on the `lab` network only (48 MB,
0.25 CPU).

`cmd/throttledemo/Dockerfile` copies only throttle's `go.mod`, `go.sum`
and the packages the demo uses, runs their vet and tests (the Postgres and
Redis stores are tested in the throttle repository with `scripts/verify.sh`)
and adds `labcheck`.

```sh
node scripts/check-throttle.mjs     # browser check, stack running
```

`verify.sh` checks isolation (`-netcheck`), the container settings, that a
cross-origin post is refused, and that posts are limited per visitor even
when the client sends its own `X-Real-IP`.

## quorum demo

quorum ([quorum](https://github.com/Easlkad/quorum), a Raft key-value store) runs as a real three-node
cluster: `quorum-node1..3` each run `quorum supervise`, which starts the node
as its own child process, kills it with SIGKILL when the page asks and
restarts it a few seconds later from the container's own volume (`/data`:
the node's write-ahead log and snapshot). Killing needs the shared
`QUORUM_TOKEN`, never the Docker socket. The `quorum` service is the page:
it polls every node and supervisor four times a second and lets visitors
read and write six fixed keys, kill a node or cut one off from its peers for
15 s; kill and cut share one 30 s cooldown for everyone. Node and supervisor
ports are on the `lab` network only, behind the token; the edge routes to
the page alone. Nodes get 64 MB and 0.25 CPU each (supervisor and node
together), the page 48 MB and 0.25 CPU.

`cmd/quorumdemo/Dockerfile` builds both binaries into one image from
quorum's `go.mod` and Go packages (no dependencies), runs its vet and
short tests and adds `labcheck`; the nodes override the entrypoint.

```sh
node scripts/check-quorum.mjs       # browser check, stack running
```

`verify.sh` checks isolation (`-netcheck`) and the container settings, that
no node or supervisor route is reachable through the edge and none answers
on the lab network without the token, that a cross-origin kill is refused,
and that a write survives killing the leader (a new one is elected, the
killed node comes back holding it) and restarting a node's container.

## gateway

gateway ([gateway](https://github.com/Easlkad/gateway), a reverse proxy, rate limited with [throttle](https://github.com/Easlkad/throttle))
stands in front of the site and every demo: Traefik (locally the nginx edge)
routes all lab domains to it and nothing else. It routes by Host, limits
each visitor to 20 requests a second (burst 200) over all demos together,
keeps a circuit breaker per demo (connection failures, timeouts and
`/healthz` probes every 5 s; a demo answering 5xx on purpose does not trip
it), logs every request as JSON without client addresses and serves its own
live traffic page on `gateway.easlkad.live` (locally :8087) with an echo
route to hit a 429 and an in-process canary to break. The demos keep their
own limits and read the client address from the `X-Real-IP` the gateway
sets; it removes every client IP header a visitor sends.

Two configs are baked into the image and checked at build time:
`deploy/gateway.json` (production, by Host, client IP from
`CF-Connecting-IP`) and `deploy/gateway.local.json` (by port, from the
edge's `X-Real-IP`); the local compose file picks the second. The admin port
(:9087, `/metrics` in Prometheus format and `/healthz`) is reachable on the
lab network only. 64 MB, 0.5 CPU.

`cmd/gateway/Dockerfile` copies gateway's `go.mod`, `go.sum` and Go
packages (throttle comes from the version gateway's `go.mod` requires), runs
gateway's vet and tests and adds `labcheck`.

```sh
node scripts/check-gateway.mjs      # browser check, stack running; breaks the canary
```

`verify.sh` checks isolation and the container settings, that both configs
share every policy, that every port is served through the gateway, that the
admin port is not published but answers on the lab network, that a method a
route does not allow stops at the gateway, the echo's 429 with its headers
(a spoofed `X-Real-IP` gets no new budget), and that stopping jobradar opens
its breaker (themed 503 with `Retry-After`) and starting it closes it again.

## pulse

pulse ([pulse](https://github.com/Easlkad/pulse), on [conveyor](https://github.com/Easlkad/conveyor), notifying through [relay](https://github.com/Easlkad/relay)) is the
status page on `status.easlkad.live` (locally :8088). It checks every demo
every 30 s twice: through the gateway by Host, the way visitors reach it,
and directly at the demo's `/healthz` (the gateway's at its admin port). The
direct checks keep a status but open no incidents; the page shows them
inside the public row and says when only the gateway path fails. The
gateway's canary is checked every 5 s, and the page's button asks the
gateway to break it (the cooldown is the gateway's, shared with its panel).

Incidents are published to relay's publish-only API (`-api-addr :8090`,
`RELAY_API_KEY`, lab network only); relay delivers them as signed webhooks
to pulse's receiver on `:9088` (lab network only, `PULSE_WEBHOOK_SECRET`),
and the page shows each delivery. The gateway routes to `:8080` alone.
pulse's tables, conveyor's included, live in the `pulse` schema of the
showcase Postgres, owned by the `pulse` role that the one-shot `pulse-db`
creates (like `relay-db`). 64 MB, 0.25 CPU.

Like the gateway, two configs are baked into the image and checked at build
time: `deploy/pulse.json` (through the gateway by Host) and
`deploy/pulse.local.json` (by port). `cmd/pulsedemo/Dockerfile` copies
pulse's `go.mod` and packages next to conveyor and relay's `signing` and
`verify` packages, runs pulse's vet and tests and adds `labcheck`.

```sh
node scripts/check-pulse.mjs        # browser check, stack running; breaks the canary
```

`verify.sh` checks isolation and the container settings, that the webhook
route is not reachable through the edge and its port not published, that an
unsigned webhook gets 401 and relay's publish API 401 without the key, that
the pulse role can read neither the showcase's nor relay's tables, and that
all 22 targets are up. The browser check plays the canary cycle: incident
opened, delivered by relay with a valid signature, resolved, delivered.
Run it a minute apart from `check-gateway.mjs`, which breaks the same canary.

## settle

settle ([settle](https://github.com/Easlkad/settle), on [conveyor](https://github.com/Easlkad/conveyor), [relay](https://github.com/Easlkad/relay), [quorum](https://github.com/Easlkad/quorum) and
[throttle](https://github.com/Easlkad/throttle)) is the sandbox payment API on `settle.easlkad.live` (locally
:8089): play money, no card data, no real payments. One process serves the
panel and the JSON API, runs every payment and refund as a conveyor saga,
delivers payment events through relay, reconciles the books every minute
and deletes the sagas of closed sessions every ten. The sandbox bank and
the webhook receiver listen on the container's loopback only, so nothing
leaves it. Its tables, conveyor's and relay's live in the `settle` schema,
owned by the `settle` role that the one-shot `settle-db` creates (pool of
six, twelve connections at most). 128 MB, 0.5 CPU.

Balances live only in the ledger: three quorum nodes running the ledger
state machine (`-service ledger`), `settle-ledger1..3`, each under its own
supervisor with its own volume, like the quorum demo's but a cluster of its
own. The panel's "kill the leader" button goes through the supervisors with
`SETTLE_LEDGER_TOKEN`; the nodes get no domain. A node keeps the whole
ledger in memory, about 4 KB a payment, so the sandbox holds 100 sessions of
50 payments at most. 96 MB, 0.5 CPU each.

The gateway limits every API key (`key_limit` on the `Authorization`
header: 10 a second, burst 40; the panel makes 2 to 3); settle limits
opening sessions to five per visitor in ten minutes, by the `X-Real-IP`
the gateway sets. `cmd/settledemo/Dockerfile` builds one image for both
roles from the five repositories, runs the vet and tests of settle and of
quorum's ledger packages, and adds `labcheck`.

```sh
node scripts/check-settle.mjs       # browser check, stack running; opens a session, runs every fault
```

`verify.sh` checks isolation and the container settings, that only the
panel and the API are routed, that the nodes and supervisors want the
token and the bank and receiver ports refuse lab connections, that the
settle role reads no other schema and no other role reads settle's. Then,
through the gateway: a payment whose bank never answers, an idempotent
replay and a 422 for a reused key, the ledger leader killed through its
supervisor mid-payment, a node container restarted (balances unchanged,
books sum to zero), a clean reconciliation, the key limit and the session
limit. The browser check plays every fault of the panel, so run it at most
a few times in ten minutes: the local edge is one visitor.

## rush

rush ([rush](https://github.com/Easlkad/rush), on [conveyor](https://github.com/Easlkad/conveyor), [relay](https://github.com/Easlkad/relay), [quorum](https://github.com/Easlkad/quorum) and
[throttle](https://github.com/Easlkad/throttle)) is the sandbox flash sale on `rush.easlkad.live` (locally
:8090): made-up events, play money, no real tickets. A visitor starts a sale
of 400 seats and 2000 virtual buyers race them for it: one sale at a time,
closed when sold out, after 90 s with nobody new, or after 10 minutes, and
the next may start a minute later. One process serves the panel and the
JSON API, keeps the waiting room, runs every checkout as a conveyor saga and
reconciles the open sales every minute. Its tables and conveyor's live in
the `rush` schema, owned by the `rush` role that the one-shot `rush-db`
creates (pool of twenty, twenty-four connections at most). 128 MB, 0.5 CPU.

rush is a customer of settle's: it pays through settle's API with a
platform key (`RUSH_SETTLE_KEY`, which settle reads as
`SETTLE_PLATFORM_KEY_RUSH`), a settle session per sale, and settle delivers
its webhooks to rush directly on the lab network. Its seats are accounts in
settle's ledger cluster (`rush_` prefixed, removed when a sale closes), so
the panel's "kill the leader" stalls settle's payments too; it goes through
the same supervisors with `SETTLE_LEDGER_TOKEN`. `rush-load`, the virtual
buyers, runs from the same image (`/rush-load -serve`) when rush asks with
`RUSH_LOAD_TOKEN`, and uses rush's public API directly; nothing routes to
it. 128 MB, 0.5 CPU.

The gateway's IP limit applies as everywhere; rush limits each buyer's
requests and making buyers to twenty per visitor in ten minutes, by the
`X-Real-IP` the gateway sets (rush-load's buyers carry its token and are
spared). `cmd/rushdemo/Dockerfile` builds one image for both roles from the
five repositories, runs rush's vet and tests (`-short`; the inventory's
simulation and its tests on real three-node clusters run, Postgres and
settle tests skip) and adds `labcheck`.

```sh
node scripts/check-rush.mjs         # browser check, stack running; a whole sale with its faults, 5 to 15 minutes
```

`verify.sh` checks isolation and the container settings of rush and
rush-load, that only the panel and the API are routed and rush-load wants
its token, that rush sees the three ledger nodes through their supervisors,
that the rush role reads no other schema and the settle role not rush's,
and the limit on making buyers. A whole sale is the browser check's: it
starts one (waiting out one under way and the cooldown), kills the ledger's
leader while the buyers arrive, breaks the webhook receiver, queues, holds
two seats with the same checkout sent twice, pays (the outcome learned by
asking settle), takes the ticket to the door twice, lets a hold go, and once
the sale closes checks the final reconciliation: seats sold = payments kept
= tickets, nothing sold or charged twice, no hold left.

## Deploy

`compose.yaml` describes the services with their limits (CPU, memory,
pids), read-only root filesystems, dropped capabilities and networks.
Traffic arrives through a Cloudflare Tunnel and Traefik, which routes every
lab domain to `gateway:8080`: `lab`, `impact`, `conveyor`, `jobradar`,
`relay`, `throttle`, `quorum`, `gateway`, `status`, `settle` and `rush` `.easlkad.live`. No demo has a
domain of its own any more; the gateway picks the demo by Host.

The routing is in the gateway's own Traefik labels, and Coolify deploys the
file raw (as-is), with no domains set there. In its normal mode Coolify
attaches a network of its own, which is not internal, to every service: the
first deploy did, and every demo could reach the internet, the host's
database ports and Coolify's panel. Raw mode leaves the networks as
written. `showcase-lab` is created once outside compose with
`docker network create --internal showcase-lab`, and the proxy is attached
to it in Coolify's proxy configuration, so Traefik reaches the gateway over
the lab network only. Set
`RELAY_DB_PASSWORD` (the relay role's password) next to `SHOWCASE_DB_PASSWORD`,
and `QUORUM_TOKEN` (shared by the quorum nodes, supervisors and page). For
pulse: `PULSE_DB_PASSWORD`, `RELAY_API_KEY` (pulse publishes to relay with it)
and `PULSE_WEBHOOK_SECRET` (`whsec_` and 32 random bytes in base64; relay signs
pulse's webhooks with it). For settle: `SETTLE_DB_PASSWORD` and
`SETTLE_LEDGER_TOKEN` (shared by its ledger nodes, their supervisors, settle
and rush). For rush: `RUSH_DB_PASSWORD`, `RUSH_SETTLE_KEY` (`settle_platform_`
and 32 letters and digits; settle and rush read the same variable),
`RUSH_TICKET_SECRET` (at least 32 bytes) and `RUSH_LOAD_TOKEN`.

The engines are built from tagged releases of their own repositories:
`additional_contexts` in `compose.yaml` names a git URL and tag for each
(`https://github.com/Easlkad/relay.git#v0.1.0`), and every engine requires
the others at tagged versions in its `go.mod`, so the showcase checkout
builds on its own. To ship a change in an engine, tag a new release there
and bump the tag here (and in the `go.mod` of engines that use it).
`compose.local.yaml` builds from the folders next to this repository
instead, so local changes can be tried before a release.

jobradar runs as a second stack from its private repository
(`compose.demo.yaml`, see [jobradar demo](#jobradar-demo)), deployed after
this one so the `showcase-lab` network exists.
