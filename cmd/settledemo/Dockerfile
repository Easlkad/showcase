# settle, the sandbox payment platform, built from the settle repository.
# Build from the showcase repository root:
#   docker build --build-context settle=../settle -f cmd/settledemo/Dockerfile .
# compose.yaml points the context at a tagged GitHub release instead.
#
# One image for both roles: settle (the default) and its three ledger nodes,
# which run "/quorum supervise ... -service ledger". conveyor, relay, quorum
# and throttle come from the module versions in settle's go.mod, so the
# ledger node is always the quorum release settle's ledger client was built
# against. Only go.mod files and the Go packages that are used are copied:
# notes, scripts and compose files never reach the build.
FROM golang:1.27.2-alpine AS build
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-trimpath
WORKDIR /src/settle
COPY --from=settle go.mod go.sum ./
RUN go mod download && go mod verify

# The ledger node, from the quorum module settle requires. -short: the
# simulations run a tenth of their seeds; the full runs are part of the quorum
# repository's own tests.
RUN go vet github.com/Easlkad/quorum/ledger github.com/Easlkad/quorum/rsm \
      github.com/Easlkad/quorum/cluster github.com/Easlkad/quorum/cmd/quorum \
 && go test -short github.com/Easlkad/quorum/ledger github.com/Easlkad/quorum/rsm \
 && go build -ldflags="-s -w" -o /out/quorum github.com/Easlkad/quorum/cmd/quorum \
 && mkdir /out/data

COPY --from=settle api ./api
COPY --from=settle bank ./bank
COPY --from=settle cmd ./cmd
COPY --from=settle fault ./fault
COPY --from=settle internal ./internal
COPY --from=settle ledger ./ledger
COPY --from=settle payment ./payment
COPY --from=settle reconcile ./reconcile
COPY --from=settle saga ./saga
COPY --from=settle sandbox ./sandbox
COPY --from=settle store ./store
COPY --from=settle web ./web
COPY --from=settle webhook ./webhook
# Postgres tests skip here (no DATABASE_URL); scripts/verify.sh in the settle
# repository runs them against Postgres with the race detector. The ledger
# and fault tests run here, on real three-node clusters.
RUN go vet ./... && go test ./... \
 && go build -ldflags="-s -w" -o /out/settle ./cmd/settle

# labcheck: -healthcheck and -netcheck, from this repository.
WORKDIR /src/showcase
COPY . .
RUN go vet ./cmd/labcheck ./internal/health ./internal/netcheck && go test ./internal/netcheck \
 && go build -ldflags="-s -w" -o /out/labcheck ./cmd/labcheck

# Run: no shell, no package manager, non-root. settle writes nothing to disk;
# a ledger node writes only to /data, its own volume. The image's empty /data
# is owned by nonroot so a new named volume starts out writable.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/settle /settle
COPY --from=build /out/quorum /quorum
COPY --from=build /out/labcheck /labcheck
COPY --from=build --chown=65532:65532 /out/data /data
USER nonroot:nonroot
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=20s --retries=3 CMD ["/labcheck", "-healthcheck"]
ENTRYPOINT ["/settle", "-addr", ":8080"]
