# relay's public demo ("relay demo"), built from the relay repository next
# to this one. Build from the showcase repository root:
#   docker build --build-context conveyor=../conveyor --build-context relay=../relay \
#     -f cmd/relaydemo/Dockerfile .
#
# Only relay's go.mod, go.sum and Go package directories are copied: its
# notes, scripts and local compose file never reach the build. relay uses
# conveyor through a local replace (../conveyor), so it is built in /relay
# next to /conveyor, which the labcheck build below uses too.
FROM golang:1.27.2-alpine AS build
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-trimpath
COPY --from=conveyor . /conveyor
WORKDIR /relay
COPY --from=relay go.mod go.sum ./
# go.sum checks every download; go mod verify cannot check the replaced conveyor.
RUN go mod download
COPY --from=relay api ./api
COPY --from=relay cmd ./cmd
COPY --from=relay delivery ./delivery
COPY --from=relay demo ./demo
COPY --from=relay internal ./internal
COPY --from=relay signing ./signing
COPY --from=relay store ./store
COPY --from=relay verify ./verify
COPY --from=relay web ./web
# Integration tests skip here (no DATABASE_URL); scripts/verify.sh in the
# relay repository runs them against Postgres with the race detector.
RUN go vet ./... && go test ./... \
 && go build -ldflags="-s -w" -o /out/relay ./cmd/relay

# labcheck: -healthcheck and -netcheck, from this repository.
WORKDIR /src
COPY . .
RUN go vet ./cmd/labcheck ./internal/health ./internal/netcheck && go test ./internal/netcheck \
 && go build -ldflags="-s -w" -o /out/labcheck ./cmd/labcheck

# Run: no shell, no package manager, non-root, nothing written to disk.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/relay /relay
COPY --from=build /out/labcheck /labcheck
USER nonroot:nonroot
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 CMD ["/labcheck", "-healthcheck"]
ENTRYPOINT ["/relay", "demo", "-addr", ":8080"]
