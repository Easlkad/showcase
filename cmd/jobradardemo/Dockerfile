# jobradar's read-only demo ("jobradar demo"), built from the jobradar
# repository next to this one. Build from the showcase repository root:
#   docker build --build-context conveyor=../conveyor --build-context jobradar=../jobradar \
#     -f cmd/jobradardemo/Dockerfile .
#
# Only jobradar's go.mod, go.sum, cmd/ and internal/ are copied: its data/
# (real CV, database, generated documents), config files, binaries and notes
# never reach the build. The demo dataset is fictional and embedded in the
# binary (internal/demo). scripts/scan-jobradar-image.sh checks the result.
FROM golang:1.27.2-alpine AS build
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-trimpath
WORKDIR /jobradar
COPY --from=jobradar go.mod go.sum ./
RUN go mod download && go mod verify
COPY --from=jobradar cmd ./cmd
COPY --from=jobradar internal ./internal
RUN go vet ./... && go test ./... \
 && go build -ldflags="-s -w" -o /out/jobradar ./cmd/jobradar

# labcheck: -healthcheck and -netcheck, from this repository.
WORKDIR /src
COPY --from=conveyor . /conveyor
COPY . .
RUN go vet ./cmd/labcheck ./internal/health ./internal/netcheck && go test ./internal/netcheck \
 && go build -ldflags="-s -w" -o /out/labcheck ./cmd/labcheck

# Run: no shell, no package manager, non-root, nothing written to disk.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/jobradar /jobradar
COPY --from=build /out/labcheck /labcheck
USER nonroot:nonroot
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 CMD ["/labcheck", "-healthcheck"]
ENTRYPOINT ["/jobradar", "demo", "-addr", ":8080"]
