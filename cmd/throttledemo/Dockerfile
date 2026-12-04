# throttle's public demo (cmd/throttledemo), built from the throttle
# repository. Build from the showcase repository root (compose.yaml points
# the context at a tagged GitHub release instead):
#   docker build --build-context throttle=../throttle -f cmd/throttledemo/Dockerfile .
#
# Only throttle's go.mod, go.sum and the Go packages the demo uses are
# copied: notes, scripts, the Postgres and Redis stores (tested with real
# databases by scripts/verify.sh in the throttle repository) never reach
# the build. The demo itself needs nothing but the standard library.
FROM golang:1.27.2-alpine AS build
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-trimpath
WORKDIR /throttle
COPY --from=throttle go.mod go.sum ./
RUN go mod download && go mod verify
COPY --from=throttle *.go ./
COPY --from=throttle cmd ./cmd
COPY --from=throttle internal ./internal
COPY --from=throttle throttlehttp ./throttlehttp
COPY --from=throttle throttletest ./throttletest
RUN go vet . ./cmd/... ./internal/... ./throttlehttp ./throttletest \
 && go test . ./cmd/... ./internal/... ./throttlehttp ./throttletest \
 && go build -ldflags="-s -w" -o /out/throttledemo ./cmd/throttledemo

# labcheck: -healthcheck and -netcheck, from this repository.
WORKDIR /src
COPY . .
RUN go vet ./cmd/labcheck ./internal/health ./internal/netcheck && go test ./internal/netcheck \
 && go build -ldflags="-s -w" -o /out/labcheck ./cmd/labcheck

# Run: no shell, no package manager, non-root, nothing written to disk.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/throttledemo /throttledemo
COPY --from=build /out/labcheck /labcheck
USER nonroot:nonroot
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 CMD ["/labcheck", "-healthcheck"]
ENTRYPOINT ["/throttledemo", "-addr", ":8080"]
