# pulse, the status page, built from the pulse repository. Build from the
# showcase repository root:
#   docker build --build-context pulse=../pulse -f cmd/pulsedemo/Dockerfile .
# compose.yaml points the context at a tagged GitHub release instead.
#
# conveyor and relay come from the module versions in pulse's go.mod. Only
# go.mod files and Go packages are copied: notes, scripts and compose files
# never reach the build.
FROM golang:1.27.2-alpine AS build
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-trimpath
WORKDIR /src/pulse
COPY --from=pulse go.mod go.sum ./
RUN go mod download && go mod verify
COPY --from=pulse cmd ./cmd
COPY --from=pulse internal ./internal
# Postgres tests skip here (no DATABASE_URL); scripts/verify.sh in the pulse
# repository runs them against Postgres with the race detector.
RUN go vet ./... && go test ./... \
 && go build -ldflags="-s -w" -o /out/pulse ./cmd/pulse

# Both configs are part of the image and must be valid to build it:
# pulse.json reaches the demos through the gateway by Host (production),
# pulse.local.json by port (the local gateway listens on one port per demo).
COPY deploy/pulse.json deploy/pulse.local.json /out/etc/
RUN /out/pulse check -config /out/etc/pulse.json \
 && /out/pulse check -config /out/etc/pulse.local.json

# labcheck: -healthcheck and -netcheck, from this repository.
WORKDIR /src/showcase
COPY . .
RUN go vet ./cmd/labcheck ./internal/health ./internal/netcheck && go test ./internal/netcheck \
 && go build -ldflags="-s -w" -o /out/labcheck ./cmd/labcheck

# Run: no shell, no package manager, non-root, nothing written to disk.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/pulse /pulse
COPY --from=build /out/labcheck /labcheck
COPY --from=build /out/etc /etc/pulse
USER nonroot:nonroot
EXPOSE 8080 9088
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 CMD ["/labcheck", "-healthcheck"]
ENTRYPOINT ["/pulse", "run", "-addr", ":8080", "-hooks-addr", ":9088"]
CMD ["-config", "/etc/pulse/pulse.json"]
