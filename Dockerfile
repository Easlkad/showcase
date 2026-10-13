# Build: docker build --build-context conveyor=../conveyor .
FROM golang:1.27.2-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-trimpath
COPY --from=conveyor . /conveyor
COPY . .
ARG SOURCE_COMMIT=dev
RUN go vet . ./internal/site/... && go test ./internal/site/... \
 && go build -ldflags="-s -w -X main.version=${SOURCE_COMMIT}" -o /out/showcase .

# Run: no shell, no package manager, non-root.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/showcase /showcase
USER nonroot:nonroot
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 CMD ["/showcase", "-healthcheck"]
ENTRYPOINT ["/showcase"]
