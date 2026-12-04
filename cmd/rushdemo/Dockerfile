# rush, the sandbox flash sale that pays through settle, built from the rush
# repository. Build from the showcase repository root:
#   docker build --build-context rush=../rush -f cmd/rushdemo/Dockerfile .
# compose.yaml points the context at a tagged GitHub release instead.
#
# One image for both roles: rush (the default) and rush-load, the virtual
# buyers ("/rush-load -serve ..."). rush keeps its seats in settle's ledger
# cluster and pays through settle's API, so neither settle nor a ledger node
# is built here. conveyor, relay, quorum (with the simulator rush's inventory
# is tested in) and throttle come from the module versions in rush's go.mod.
# Only go.mod files and the Go packages that are used are copied: notes,
# scripts and compose files never reach the build.
FROM golang:1.27.2-alpine AS build
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-trimpath
WORKDIR /src/rush
COPY --from=rush go.mod go.sum ./
RUN go mod download && go mod verify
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
