# The gateway in front of every demo, built from the gateway repository.
# Build from the showcase repository root:
#   docker build --build-context gateway=../gateway -f cmd/gateway/Dockerfile .
# compose.yaml points the context at a tagged GitHub release instead.
#
# The throttle library it limits with comes from the module version in
# gateway's go.mod. Only go.mod files, Go packages and the example config (a
# test parses it) are copied: notes and scripts never reach the build.
FROM golang:1.27.2-alpine AS build
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-trimpath
WORKDIR /src/gateway
COPY --from=gateway go.mod go.sum ./
RUN go mod download && go mod verify
COPY --from=gateway gateway.example.json ./
COPY --from=gateway cmd ./cmd
COPY --from=gateway internal ./internal
RUN go vet ./... && go test ./... \
 && go build -ldflags="-s -w" -o /out/gateway ./cmd/gateway

# Both configs are part of the image and must be valid to build it:
# gateway.json routes by Host (production), gateway.local.json by port
# (the local edge publishes one port per demo).
COPY deploy/gateway.json deploy/gateway.local.json /out/etc/
RUN /out/gateway -check -config /out/etc/gateway.json \
 && /out/gateway -check -config /out/etc/gateway.local.json

# labcheck: -healthcheck and -netcheck, from this repository.
WORKDIR /src/showcase
COPY . .
RUN go vet ./cmd/labcheck ./internal/health ./internal/netcheck && go test ./internal/netcheck \
 && go build -ldflags="-s -w" -o /out/labcheck ./cmd/labcheck

# Run: no shell, no package manager, non-root, nothing written to disk.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/gateway /gateway
COPY --from=build /out/labcheck /labcheck
COPY --from=build /out/etc /etc/gateway
USER nonroot:nonroot
EXPOSE 8080 9087
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 CMD ["/labcheck", "-healthcheck", "-addr", ":9087"]
ENTRYPOINT ["/gateway"]
CMD ["-config", "/etc/gateway/gateway.json"]
