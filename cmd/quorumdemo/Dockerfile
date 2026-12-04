# quorum's demo (cmd/quorum and cmd/quorumdemo), built from the quorum
# repository. Build from the showcase repository root (compose.yaml points
# the context at a tagged GitHub release instead):
#   docker build --build-context quorum=../quorum -f cmd/quorumdemo/Dockerfile .
#
# One image for both roles: the three cluster members run
# "/quorum supervise ..." and the web page runs /quorumdemo (the default).
# Only quorum's go.mod and its Go packages are copied: notes and scripts
# never reach the build. quorum needs nothing but the standard library.
FROM golang:1.27.2-alpine AS build
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-trimpath
WORKDIR /quorum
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
# -short: the simulations run a tenth of their seeds; the full runs are
# part of the quorum repository's own tests.
RUN go vet ./... && go test -short ./... \
 && go build -ldflags="-s -w" -o /out/quorum ./cmd/quorum \
 && go build -ldflags="-s -w" -o /out/quorumdemo ./cmd/quorumdemo \
 && mkdir /out/data

# labcheck: -healthcheck and -netcheck, from this repository.
WORKDIR /src
COPY . .
RUN go vet ./cmd/labcheck ./internal/health ./internal/netcheck && go test ./internal/netcheck \
 && go build -ldflags="-s -w" -o /out/labcheck ./cmd/labcheck

# Run: no shell, no package manager, non-root. A node writes only to /data,
# its own volume; the image's empty /data is owned by nonroot so a new named
# volume starts out writable.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/quorum /quorum
COPY --from=build /out/quorumdemo /quorumdemo
COPY --from=build /out/labcheck /labcheck
COPY --from=build --chown=65532:65532 /out/data /data
USER nonroot:nonroot
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 CMD ["/labcheck", "-healthcheck"]
ENTRYPOINT ["/quorumdemo", "-addr", ":8080"]
