# showcase

Source of [lab.easlkad.live](https://lab.easlkad.live): live, try-it-yourself
demos of my Go backend projects, served from my home server.

- Go standard library only; templates and CSS are embedded in the binary.
- Distroless, non-root image (~19 MB). Uses about 5 MB of memory.
- Runs on an **internal Docker network**: Traefik can reach the container, but
  the container cannot open a connection to the home network, the Docker host
  or the internet.

## Run locally

```sh
go test ./...
go run .                 # http://localhost:8080
```

## Isolation self-test

The image has no shell or curl, so the check is built into the binary. It tries
typical routers, Docker gateways and the internet, plus any `host:port` you
pass, and exits non-zero if anything answers:

```sh
docker exec <container> /showcase -netcheck 192.168.1.10:5432 192.168.1.10:22
```

```
blocked    192.168.1.1:80           network unreachable
blocked    1.1.1.1:443              network unreachable
blocked    github.com:443           no DNS
...
isolated: no target was reachable
```

A refused connection counts as reachable: it means a host answered.

## Deploy

Coolify builds the `Dockerfile` and runs it on a pre-created internal network
(`docker network create --internal --attachable showcase-lab`) with CPU and
memory limits, a read-only root filesystem and all capabilities dropped.
Traffic arrives through a Cloudflare Tunnel and Traefik.
