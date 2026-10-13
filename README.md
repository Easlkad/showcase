# showcase

Source of [lab.easlkad.live](https://lab.easlkad.live): live, try-it-yourself
demos of my Go backend projects, served from my home server.

| Service | What | Image |
|---------|------|-------|
| `site` (repo root) | the project index, lab.easlkad.live | distroless, ~19 MB, ~5 MB RAM |
| `cmd/impactdemo` | [impact](https://github.com/Easlkad/impact) live demo: paste a PR, get the report | alpine + git, ~51 MB, ~20 MB RAM idle |
| `cmd/egress` | allowlist CONNECT proxy, the demos' only way out | distroless, ~15 MB, ~5 MB RAM |

Go standard library only. Templates, CSS and htmx are embedded in the
binaries; nothing is loaded from a CDN.

## Run locally

```sh
go test ./...
go run .                 # site on http://localhost:8080
```

The whole stack, with the same networks and limits as in production, plus an
nginx standing in for Traefik:

```sh
docker compose -f compose.yaml -f compose.local.yaml up --build
# site http://localhost:8080, impact demo http://localhost:8081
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

One analysis runs at a time with a short queue; each visitor can start a few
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

## Deploy

`compose.yaml` describes the three services with their limits (CPU, memory,
pids), read-only root filesystems, dropped capabilities and networks.
Traffic arrives through a Cloudflare Tunnel and Traefik.
