# settle, the sandbox payment platform, built from the settle repository and
# the engines it runs on. Build from the showcase repository root:
#   docker build --build-context settle=../settle --build-context conveyor=../conveyor \
#     --build-context relay=../relay --build-context quorum=../quorum \
#     --build-context throttle=../throttle -f cmd/settledemo/Dockerfile .
#
# One image for both roles: settle (the default) and its three ledger nodes,
# which run "/quorum supervise ... -service ledger". settle uses conveyor,
# relay, quorum and throttle through local replaces, so all five are built
# side by side. Only go.mod files and the Go packages that are used are
# copied: notes, scripts and compose files never reach the build.
FROM golang:1.27.2-alpine AS build
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-trimpath
COPY --from=conveyor . /src/conveyor
WORKDIR /src/relay
COPY --from=relay go.mod go.sum ./
COPY --from=relay delivery ./delivery
COPY --from=relay signing ./signing
COPY --from=relay store ./store
COPY --from=relay verify ./verify
WORKDIR /src/throttle
COPY --from=throttle go.mod go.sum *.go ./
COPY --from=throttle throttlehttp ./throttlehttp

# The ledger node. -short: the simulations run a tenth of their seeds; the
# full runs are part of the quorum repository's own tests.
WORKDIR /src/quorum
COPY --from=quorum go.mod ./
COPY --from=quorum raft ./raft
COPY --from=quorum rsm ./rsm
COPY --from=quorum kv ./kv
COPY --from=quorum ledger ./ledger
COPY --from=quorum storage ./storage
COPY --from=quorum cluster ./cluster
COPY --from=quorum sim ./sim
COPY --from=quorum simtest ./simtest
COPY --from=quorum lincheck ./lincheck
COPY --from=quorum internal ./internal
COPY --from=quorum cmd ./cmd
RUN go vet ./ledger ./rsm ./cluster ./cmd/quorum && go test -short ./ledger ./rsm \
 && go build -ldflags="-s -w" -o /out/quorum ./cmd/quorum \
 && mkdir /out/data

WORKDIR /src/settle
COPY --from=settle go.mod go.sum ./
# go.sum checks every download; go mod verify cannot check the replaced modules.
RUN go mod download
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
