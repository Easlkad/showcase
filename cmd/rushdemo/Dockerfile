# rush, the sandbox flash sale that pays through settle, built from the rush
# repository and the engines it runs on. Build from the showcase repository
# root:
#   docker build --build-context rush=../rush --build-context conveyor=../conveyor \
#     --build-context relay=../relay --build-context quorum=../quorum \
#     --build-context throttle=../throttle -f cmd/rushdemo/Dockerfile .
#
# One image for both roles: rush (the default) and rush-load, the virtual
# buyers ("/rush-load -serve ..."). rush keeps its seats in settle's ledger
# cluster and pays through settle's API, so neither settle nor a ledger node
# is built here. rush uses conveyor, relay, quorum and throttle through
# local replaces, so all five are built side by side. Only go.mod files and
# the Go packages that are used are copied: notes, scripts and compose files
# never reach the build.
FROM golang:1.27.2-alpine AS build
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-trimpath
COPY --from=conveyor . /src/conveyor
WORKDIR /src/relay
COPY --from=relay go.mod go.sum ./
COPY --from=relay signing ./signing
COPY --from=relay verify ./verify
WORKDIR /src/throttle
COPY --from=throttle go.mod go.sum *.go ./
COPY --from=throttle internal/codec ./internal/codec
COPY --from=throttle pgstore ./pgstore
COPY --from=throttle throttlehttp ./throttlehttp
# The ledger's packages, and the simulator rush's inventory is tested in.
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

WORKDIR /src/rush
COPY --from=rush go.mod go.sum ./
# go.sum checks every download; go mod verify cannot check the replaced modules.
RUN go mod download
COPY --from=rush api ./api
COPY --from=rush cmd ./cmd
COPY --from=rush fault ./fault
COPY --from=rush internal ./internal
COPY --from=rush inventory ./inventory
COPY --from=rush ledger ./ledger
COPY --from=rush load ./load
COPY --from=rush order ./order
COPY --from=rush queue ./queue
COPY --from=rush settleclient ./settleclient
COPY --from=rush ticket ./ticket
COPY --from=rush web ./web
# Postgres and settle tests skip here (no DATABASE_URL, no settle source);
# scripts/verify.sh in the rush repository runs them against Postgres and
# a real settle with the race detector. The inventory's simulation and its
# tests on real three-node clusters run here; -short skips the longest.
RUN go vet ./... && go test -short ./... \
 && go build -ldflags="-s -w" -o /out/rush ./cmd/rush \
 && go build -ldflags="-s -w" -o /out/rush-load ./cmd/rush-load

# labcheck: -healthcheck and -netcheck, from this repository.
WORKDIR /src/showcase
COPY . .
RUN go vet ./cmd/labcheck ./internal/health ./internal/netcheck && go test ./internal/netcheck \
 && go build -ldflags="-s -w" -o /out/labcheck ./cmd/labcheck

# Run: no shell, no package manager, non-root. Neither process writes to disk.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/rush /rush
COPY --from=build /out/rush-load /rush-load
COPY --from=build /out/labcheck /labcheck
USER nonroot:nonroot
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=20s --retries=3 CMD ["/labcheck", "-healthcheck"]
ENTRYPOINT ["/rush", "-addr", ":8080"]
