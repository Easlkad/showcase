# Build: standard library only, so no module downloads are needed.
FROM golang:1.24-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-trimpath
COPY . .
ARG SOURCE_COMMIT=dev
RUN go vet ./... && go test ./... \
 && go build -ldflags="-s -w -X main.version=${SOURCE_COMMIT}" -o /out/showcase .

# Run: no shell, no package manager, non-root.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/showcase /showcase
USER nonroot:nonroot
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 CMD ["/showcase", "-healthcheck"]
ENTRYPOINT ["/showcase"]
