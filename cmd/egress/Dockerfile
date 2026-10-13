# Build from the repository root:
#   docker build --build-context conveyor=../conveyor -f cmd/egress/Dockerfile .
FROM golang:1.27.2-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-trimpath
COPY --from=conveyor . /conveyor
COPY . .
RUN go vet ./internal/egress ./cmd/egress && go test ./internal/egress \
 && go build -ldflags="-s -w" -o /out/egress ./cmd/egress

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/egress /egress
USER nonroot:nonroot
EXPOSE 3128
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 CMD ["/egress", "-healthcheck"]
ENTRYPOINT ["/egress"]
